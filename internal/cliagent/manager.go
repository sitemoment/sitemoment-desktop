// SPDX-License-Identifier: AGPL-3.0-or-later
package cliagent

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

const (
	maxLiveSessions = 12
	maxBufferBytes  = 512 * 1024 // keep last 512 KiB per session for instant replay on tab switch
)

// SessionStatus represents the live state of a CLI agent terminal session.
type SessionStatus string

const (
	StatusWorking SessionStatus = "working"
	StatusWaiting SessionStatus = "waiting"
	StatusExited  SessionStatus = "exited"
)

// SessionInfo is the JSON-serializable summary of a terminal session.
type SessionInfo struct {
	ID        string        `json:"id"`
	SiteID    int64         `json:"siteId"` // 0 means 全部站点 / global
	Agent     string        `json:"agent"`
	AgentName string        `json:"agentName"`
	Title     string        `json:"title"`
	Cwd       string        `json:"cwd"`
	Command   string        `json:"command"`
	Status    SessionStatus `json:"status"`
	ExitCode  int           `json:"exitCode"`
	Error     string        `json:"error,omitempty"`
	CreatedAt int64         `json:"createdAt"`
	UpdatedAt int64         `json:"updatedAt"`
	Cols      int           `json:"cols"`
	Rows      int           `json:"rows"`
}

// DataEvent is pushed over Wails events ("cliagent:data") as raw PTY output arrives.
type DataEvent struct {
	SessionID string `json:"sessionId"`
	DataB64   string `json:"dataB64"`
	Seq       int64  `json:"seq"`
}

// BufferSnapshot returns a session's metadata and buffered scrollback for re-attaching xterm.js.
type BufferSnapshot struct {
	Session SessionInfo `json:"session"`
	DataB64 string      `json:"dataB64"`
	Seq     int64       `json:"seq"`
}

// StartOptions describes how to launch a new CLI agent PTY session.
type StartOptions struct {
	SiteID        int64
	Agent         string
	Cwd           string
	Title         string
	ContextHint   string
	InitialPrompt string
	Cols          int
	Rows          int
	Settings      Settings
	SiteMomentExe string
}

type liveSession struct {
	mu           sync.Mutex
	info         SessionInfo
	ptyFile      *os.File
	cmd          *exec.Cmd
	buf          []byte
	seq          int64
	lastOutputAt time.Time
	statusDetect bool
	done         chan struct{}
}

func (s *liveSession) appendOutput(p []byte) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seq++
	s.lastOutputAt = time.Now()
	s.info.UpdatedAt = s.lastOutputAt.UnixMilli()
	s.buf = append(s.buf, p...)
	if len(s.buf) > maxBufferBytes {
		s.buf = append([]byte(nil), s.buf[len(s.buf)-maxBufferBytes:]...)
	}
	return s.seq
}

func (s *liveSession) snapshot() BufferSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return BufferSnapshot{
		Session: s.info,
		DataB64: base64.StdEncoding.EncodeToString(s.buf),
		Seq:     s.seq,
	}
}

// Manager owns all live and recent PTY sessions for SiteMoment Desktop.
type Manager struct {
	mu       sync.Mutex
	sessions map[string]*liveSession
	emit     func(name string, data any)
}

// NewManager creates a Manager that emits live terminal events through emit.
func NewManager(emit func(name string, data any)) *Manager {
	if emit == nil {
		emit = func(string, any) {}
	}
	return &Manager{
		sessions: map[string]*liveSession{},
		emit:     emit,
	}
}

// Start spawns a CLI agent (or login shell) inside a new PTY session.
func (m *Manager) Start(opts StartOptions) (SessionInfo, error) {
	settings := opts.Settings.Normalize()
	detected, resolved := DetectAll(settings)
	agentID := strings.TrimSpace(opts.Agent)
	if agentID == "" || agentID == "auto" {
		agentID = resolved
	}
	agentName := "终端"
	if agentID == "shell" {
		agentName = "空白终端"
	} else if spec, ok := SpecByID(agentID); ok {
		agentName = spec.Name
	}

	shellCmdLine, followup, err := BuildShellCommandLine(agentID, settings, opts.SiteMomentExe, opts.ContextHint, opts.InitialPrompt)
	if err != nil {
		// Helpful error naming which CLI is missing.
		for _, a := range detected {
			if a.ID == agentID && !a.Installed {
				return SessionInfo{}, fmt.Errorf("未检测到 %s (%s)，请先安装或到 设置 → CLI Agent 配置路径", a.Name, a.DetectCmd)
			}
		}
		return SessionInfo{}, fmt.Errorf("启动 %s 失败: %w", agentName, err)
	}

	cwd := strings.TrimSpace(opts.Cwd)
	if cwd == "" {
		cwd, _ = os.UserHomeDir()
	}
	if info, statErr := os.Stat(cwd); statErr != nil || !info.IsDir() {
		cwd, _ = os.UserHomeDir()
	}

	cols := opts.Cols
	if cols < 20 {
		cols = 90
	}
	rows := opts.Rows
	if rows < 6 {
		rows = 28
	}

	m.mu.Lock()
	liveCount := 0
	for _, s := range m.sessions {
		s.mu.Lock()
		if s.info.Status != StatusExited {
			liveCount++
		}
		s.mu.Unlock()
	}
	if liveCount >= maxLiveSessions {
		m.mu.Unlock()
		return SessionInfo{}, fmt.Errorf("同时运行的终端会话已达上限（%d 个），请先停止不需要的会话", maxLiveSessions)
	}
	m.mu.Unlock()

	// Always spawn the user's real interactive login shell ($SHELL -i -l) in the PTY
	// (matching Terminal.app / iTerm2 / Orca). This ensures ~/.zprofile, ~/.zshrc,
	// nvm, proxy vars, aliases, and CLI auth config load identically to a real terminal
	// with zero synthetic wrapper env vars.
	sh := defaultShell()
	shellArgs := []string{"-i", "-l"}
	if strings.HasSuffix(strings.ToLower(sh), "cmd.exe") {
		shellArgs = nil
	} else if strings.Contains(strings.ToLower(sh), "powershell") || strings.HasSuffix(strings.ToLower(sh), "pwsh") {
		shellArgs = []string{"-NoLogo"}
	}
	cmd := exec.Command(sh, shellArgs...)
	cmd.Dir = cwd
	cmd.Env = buildCleanShellEnv()

	f, err := startPTY(cmd, cols, rows)
	if err != nil {
		return SessionInfo{}, fmt.Errorf("无法创建 PTY 启动 %s: %w", agentName, err)
	}

	now := time.Now()
	title := strings.TrimSpace(opts.Title)
	if title == "" {
		title = fmt.Sprintf("%s · %s", agentName, filepath.Base(cwd))
	}
	preview := filepath.Base(sh)
	if spec, ok := SpecByID(agentID); ok {
		preview = PreviewCommand(spec, settings)
	}

	id := uuid.NewString()
	sess := &liveSession{
		info: SessionInfo{
			ID:        id,
			SiteID:    opts.SiteID,
			Agent:     agentID,
			AgentName: agentName,
			Title:     title,
			Cwd:       cwd,
			Command:   preview,
			Status:    StatusWorking,
			CreatedAt: now.UnixMilli(),
			UpdatedAt: now.UnixMilli(),
			Cols:      cols,
			Rows:      rows,
		},
		ptyFile:      f,
		cmd:          cmd,
		lastOutputAt: now,
		statusDetect: settings.StatusDetection,
		done:         make(chan struct{}),
	}

	m.mu.Lock()
	m.sessions[id] = sess
	m.mu.Unlock()

	m.emit("cliagent:status", sess.info)
	go m.pumpOutput(sess)
	go m.waitExit(sess)
	if settings.StatusDetection {
		go m.watchActivity(sess)
	}
	// Once the real login shell emits its first prompt (or after a short bounded wait),
	// run the exact CLI command inside the shell — identical to typing it in Terminal.app.
	if shellCmdLine != "" || followup != "" {
		go m.deliverStartupSequence(sess, shellCmdLine, followup)
	}

	return sess.info, nil
}

// deliverStartupSequence waits for the interactive login shell to finish sourcing rc files
// (e.g. oh-my-zsh / conda / nvm) before typing the exact CLI command, preventing double-echo.
func (m *Manager) deliverStartupSequence(sess *liveSession, shellCmdLine, followup string) {
	deadline := time.Now().Add(5 * time.Second)
	sawOutput := false
	for time.Now().Before(deadline) {
		select {
		case <-sess.done:
			return
		case <-time.After(100 * time.Millisecond):
		}
		sess.mu.Lock()
		seq := sess.seq
		sinceLast := time.Since(sess.lastOutputAt)
		sess.mu.Unlock()
		if seq > 0 {
			sawOutput = true
			if sinceLast >= 550*time.Millisecond {
				break
			}
		}
	}
	if !sawOutput {
		select {
		case <-sess.done:
			return
		case <-time.After(400 * time.Millisecond):
		}
	}
	if shellCmdLine != "" {
		sess.mu.Lock()
		if sess.info.Status != StatusExited {
			_, _ = sess.ptyFile.Write([]byte(shellCmdLine + "\r"))
		}
		sess.mu.Unlock()
	}
	if followup != "" {
		select {
		case <-sess.done:
			return
		case <-time.After(1100 * time.Millisecond):
		}
		_ = m.SendPrompt(sess.info.ID, followup)
	}
}

// buildCleanShellEnv produces a clean terminal environment matching Terminal.app / Orca:
// no synthetic app-identifying env vars, strips inherited NO_COLOR / FORCE_COLOR=0 / CLICOLOR=0,
// sets standard TERM/COLORTERM/LANG, and lets the login shell build the user's real PATH.
func buildCleanShellEnv() []string {
	var out []string
	hasLang := false
	for _, kv := range os.Environ() {
		switch {
		case strings.HasPrefix(kv, "TERM="),
			strings.HasPrefix(kv, "COLORTERM="),
			strings.HasPrefix(kv, "NO_COLOR="),
			kv == "FORCE_COLOR=0",
			kv == "CLICOLOR=0":
			continue
		case strings.HasPrefix(kv, "LANG="):
			hasLang = true
			out = append(out, kv)
		default:
			out = append(out, kv)
		}
	}
	out = append(out,
		"TERM=xterm-256color",
		"COLORTERM=truecolor",
	)
	if !hasLang {
		out = append(out, "LANG=en_US.UTF-8")
	}
	return out
}

func (m *Manager) pumpOutput(sess *liveSession) {
	buf := make([]byte, 8192)
	for {
		n, err := sess.ptyFile.Read(buf)
		if n > 0 {
			chunk := append([]byte(nil), buf[:n]...)
			seq := sess.appendOutput(chunk)
			m.emit("cliagent:data", DataEvent{
				SessionID: sess.info.ID,
				DataB64:   base64.StdEncoding.EncodeToString(chunk),
				Seq:       seq,
			})
			if sess.statusDetect {
				sess.mu.Lock()
				changed := sess.info.Status == StatusWaiting
				if changed {
					sess.info.Status = StatusWorking
				}
				info := sess.info
				sess.mu.Unlock()
				if changed {
					m.emit("cliagent:status", info)
				}
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, os.ErrClosed) || strings.Contains(err.Error(), "input/output error") {
				return
			}
			return
		}
	}
}

func (m *Manager) watchActivity(sess *liveSession) {
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-sess.done:
			return
		case <-ticker.C:
			sess.mu.Lock()
			if sess.info.Status == StatusWorking && time.Since(sess.lastOutputAt) >= 2500*time.Millisecond {
				sess.info.Status = StatusWaiting
				info := sess.info
				sess.mu.Unlock()
				m.emit("cliagent:status", info)
				continue
			}
			sess.mu.Unlock()
		}
	}
}

func (m *Manager) waitExit(sess *liveSession) {
	err := sess.cmd.Wait()
	_ = sess.ptyFile.Close()
	exitCode := 0
	errMsg := ""
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		exitCode = exitErr.ExitCode()
	} else if err != nil {
		errMsg = err.Error()
	}
	sess.mu.Lock()
	sess.info.Status = StatusExited
	sess.info.ExitCode = exitCode
	sess.info.Error = errMsg
	sess.info.UpdatedAt = time.Now().UnixMilli()
	info := sess.info
	sess.mu.Unlock()
	close(sess.done)
	m.emit("cliagent:status", info)
}

func (m *Manager) get(id string) (*liveSession, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sessions[id]
	if s == nil {
		return nil, errors.New("终端会话不存在")
	}
	return s, nil
}

// Write sends raw terminal bytes (typing, arrows, Ctrl+C, etc.) to a live session.
func (m *Manager) Write(id string, data string) error {
	s, err := m.get(id)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.info.Status == StatusExited {
		return errors.New("该终端会话已结束")
	}
	_, err = s.ptyFile.Write([]byte(data))
	return err
}

// SendPrompt injects a multi-line prompt into a running CLI agent using
// bracketed paste + delayed CR submission (following Orca's agent-prompt-injection.ts).
func (m *Manager) SendPrompt(id string, prompt string) error {
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		return nil
	}
	s, err := m.get(id)
	if err != nil {
		return err
	}
	s.mu.Lock()
	if s.info.Status == StatusExited {
		s.mu.Unlock()
		return errors.New("该终端会话已结束，请先启动新会话")
	}
	payload := BracketedPaste(prompt)
	if s.info.Agent == "shell" {
		payload = prompt
	}
	// Write paste payload in bounded 4 KiB chunks so PTY canonical buffers never stall.
	raw := []byte(payload)
	for off := 0; off < len(raw); off += 4096 {
		end := min(off+4096, len(raw))
		if _, werr := s.ptyFile.Write(raw[off:end]); werr != nil {
			s.mu.Unlock()
			return werr
		}
	}
	s.mu.Unlock()

	// Separate Enter write after a short settle delay (Orca: Claude/Codex swallow
	// Enter if it shares the same PTY write as bracketed paste end).
	lines := strings.Count(prompt, "\n") + 1
	delay := 120*time.Millisecond + time.Duration(min(lines, 40)*10)*time.Millisecond
	go func() {
		select {
		case <-s.done:
			return
		case <-time.After(delay):
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.info.Status != StatusExited {
			_, _ = s.ptyFile.Write([]byte("\r"))
		}
	}()
	return nil
}

// Resize updates the PTY window dimensions.
func (m *Manager) Resize(id string, cols, rows int) error {
	s, err := m.get(id)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.info.Status == StatusExited {
		return nil
	}
	s.info.Cols = cols
	s.info.Rows = rows
	return resizePTY(s.ptyFile, cols, rows)
}

// Stop terminates a running session's process group.
func (m *Manager) Stop(id string) error {
	s, err := m.get(id)
	if err != nil {
		return err
	}
	s.mu.Lock()
	cmd := s.cmd
	s.mu.Unlock()
	killProcessGroup(cmd)
	return nil
}

// Remove deletes an exited (or stopped) session from the in-memory list.
func (m *Manager) Remove(id string) error {
	m.mu.Lock()
	s := m.sessions[id]
	if s != nil {
		delete(m.sessions, id)
	}
	m.mu.Unlock()
	if s != nil {
		s.mu.Lock()
		cmd := s.cmd
		running := s.info.Status != StatusExited
		s.mu.Unlock()
		if running {
			killProcessGroup(cmd)
		}
	}
	return nil
}

// Buffer returns the scrollback snapshot for re-attaching a terminal view.
func (m *Manager) Buffer(id string) (BufferSnapshot, error) {
	s, err := m.get(id)
	if err != nil {
		return BufferSnapshot{}, err
	}
	return s.snapshot(), nil
}

// List returns all sessions ordered newest first.
func (m *Manager) List() []SessionInfo {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]SessionInfo, 0, len(m.sessions))
	for _, s := range m.sessions {
		s.mu.Lock()
		out = append(out, s.info)
		s.mu.Unlock()
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].CreatedAt > out[j].CreatedAt
	})
	return out
}

// Shutdown kills every running PTY session cleanly when the desktop app exits.
func (m *Manager) Shutdown() {
	m.mu.Lock()
	all := make([]*liveSession, 0, len(m.sessions))
	for _, s := range m.sessions {
		all = append(all, s)
	}
	m.mu.Unlock()
	for _, s := range all {
		s.mu.Lock()
		running := s.info.Status != StatusExited
		cmd := s.cmd
		s.mu.Unlock()
		if running {
			killProcessGroup(cmd)
		}
	}
}
