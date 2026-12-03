// SPDX-License-Identifier: AGPL-3.0-or-later

package khp

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"time"
)

// ProtocolVersion is the Kit Host Protocol version this package speaks (section 12).
const ProtocolVersion = 2

// Limits of section 11.
const (
	ReadyTimeout      = 10 * time.Second
	InitializeTimeout = 10 * time.Second
	ShutdownTimeout   = 5 * time.Second
	RequestTimeout    = 30 * time.Second
)

// Options start a kit.
type Options struct {
	Executable string
	// KitVersion, when set, is the version of the kit's package: a kit whose kit.initialize
	// answers another version is refused (section 4, H11).
	KitVersion string
	Client     ClientInfo
	Locale     string // BCP 47; optional
	Appearance string // "light" or "dark"; optional
	// Files serves files.* to the kit (section 5.1). Nil serves nothing, which a version 2 kit
	// cannot work without; it is allowed only for probing.
	Files *FileHost
	// Stderr receives the kit's diagnostic log. Nil discards it.
	Stderr io.Writer
	// Notify receives the kit's notifications (document.didChangeState, kit.progress, …).
	Notify func(method string, params json.RawMessage)
}

type ClientInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// Kit is a running kit with its initialized host connection.
type Kit struct {
	*Conn
	cmd     *exec.Cmd
	dir     string
	exited  chan struct{}
	stdout  atomic.Bool // the kit wrote to stdout after its ready line (forbidden, section 3)
	Info    InitializeResult
	exitErr error
}

type InitializeResult struct {
	ProtocolVersion int             `json:"protocolVersion"`
	Kit             KitID           `json:"kit"`
	Capabilities    json.RawMessage `json:"capabilities"`
}

type KitID struct {
	ID      string `json:"id"`
	Version string `json:"version"`
}

// LaunchError reports a kit that did not get as far as an initialized host connection.
type LaunchError struct {
	Stage string // "spawn", "ready", "connect", "initialize"
	Err   error
}

func (e *LaunchError) Error() string { return fmt.Sprintf("khp: launch (%s): %v", e.Stage, e.Err) }
func (e *LaunchError) Unwrap() error { return e.Err }

// ReadyLine is the one line a kit writes to stdout once its endpoint listens.
type ReadyLine struct {
	Type            string `json:"type"`
	ProtocolVersion int    `json:"protocolVersion"`
}

// Launch starts the kit headless, waits for its ready line, connects, and initializes as the
// host (sections 3 and 4).
func Launch(ctx context.Context, o Options) (*Kit, error) {
	dir, err := os.MkdirTemp("", "khp-")
	if err != nil {
		return nil, &LaunchError{"spawn", err}
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		os.RemoveAll(dir)
		return nil, &LaunchError{"spawn", err}
	}
	endpoint := filepath.Join(dir, "kit.sock")
	token := make([]byte, 32)
	if _, err := rand.Read(token); err != nil {
		os.RemoveAll(dir)
		return nil, &LaunchError{"spawn", err}
	}
	cmd := exec.Command(o.Executable, "--kition-kit")
	cmd.Env = append(os.Environ(),
		fmt.Sprintf("KITION_KIT_PROTOCOL=%d", ProtocolVersion),
		"KITION_KIT_ENDPOINT="+endpoint,
		"KITION_KIT_TOKEN="+hex.EncodeToString(token),
		"KITION_KIT_SURFACE=headless",
	)
	cmd.Stderr = o.Stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		os.RemoveAll(dir)
		return nil, &LaunchError{"spawn", err}
	}
	if err := cmd.Start(); err != nil {
		os.RemoveAll(dir)
		return nil, &LaunchError{"spawn", err}
	}
	k := &Kit{cmd: cmd, dir: dir, exited: make(chan struct{})}
	ready := make(chan error, 1)
	go func() {
		r := bufio.NewReader(stdout)
		line, err := r.ReadBytes('\n')
		if err != nil {
			ready <- fmt.Errorf("the kit closed stdout before its ready line (%q): %w", line, err)
			return
		}
		var rl ReadyLine
		if err := json.Unmarshal(line, &rl); err != nil || rl.Type != "ready" {
			ready <- fmt.Errorf("not a ready line: %q", line)
			return
		}
		if rl.ProtocolVersion != ProtocolVersion {
			ready <- &VersionError{Ready: rl.ProtocolVersion}
			return
		}
		ready <- nil
		if n, _ := io.Copy(io.Discard, r); n > 0 {
			k.stdout.Store(true)
		}
	}()
	go func() { k.exitErr = cmd.Wait(); close(k.exited) }()

	timer := time.NewTimer(ReadyTimeout)
	defer timer.Stop()
	select {
	case err = <-ready:
	case <-k.exited:
		err = fmt.Errorf("the kit exited before its ready line: %v", k.exitErr)
	case <-timer.C:
		err = fmt.Errorf("no ready line within %s", ReadyTimeout)
	case <-ctx.Done():
		err = ctx.Err()
	}
	if err != nil {
		k.kill()
		return nil, &LaunchError{"ready", err}
	}

	sock, err := net.Dial("unix", endpoint)
	if err != nil {
		k.kill()
		return nil, &LaunchError{"connect", err}
	}
	var handler Handler
	if o.Files != nil {
		handler = o.Files.Serve
	}
	k.Conn = NewConn(sock, handler, o.Notify)

	services := []string{"files"}
	params := map[string]any{
		"protocolVersion": ProtocolVersion,
		"token":           hex.EncodeToString(token),
		"role":            "host",
		"client":          o.Client,
		"hostServices":    services,
	}
	if o.Locale != "" {
		params["locale"] = o.Locale
	}
	if o.Appearance != "" {
		params["appearance"] = o.Appearance
	}
	ictx, cancel := context.WithTimeout(ctx, InitializeTimeout)
	defer cancel()
	if err := k.Call(ictx, "kit.initialize", params, &k.Info); err != nil {
		k.kill()
		return nil, &LaunchError{"initialize", err}
	}
	if k.Info.ProtocolVersion != ProtocolVersion {
		k.kill()
		return nil, &LaunchError{"initialize", &VersionError{Initialize: k.Info.ProtocolVersion}}
	}
	if o.KitVersion != "" && k.Info.Kit.Version != o.KitVersion {
		k.kill()
		return nil, &LaunchError{"initialize", fmt.Errorf("%s answers version %s, its package is %s", k.Info.Kit.ID, k.Info.Kit.Version, o.KitVersion)}
	}
	if err := k.Notify("kit.initialized", map[string]any{}); err != nil {
		k.kill()
		return nil, &LaunchError{"initialize", err}
	}
	return k, nil
}

// VersionError is a kit answering another protocol version than the host asked for.
type VersionError struct{ Ready, Initialize int }

func (e *VersionError) Error() string {
	if e.Ready != 0 {
		return fmt.Sprintf("the kit's ready line announces protocol %d, the host speaks %d", e.Ready, ProtocolVersion)
	}
	return fmt.Sprintf("kit.initialize answered protocol %d, the host speaks %d", e.Initialize, ProtocolVersion)
}

// WroteStdoutAfterReady reports a kit that broke the one-line stdout rule of section 3.
func (k *Kit) WroteStdoutAfterReady() bool { return k.stdout.Load() }

// PID is the kit process's id.
func (k *Kit) PID() int { return k.cmd.Process.Pid }

// Exited is closed when the kit process has exited.
func (k *Kit) Exited() <-chan struct{} { return k.exited }

// Shutdown asks the kit to stop (kit.shutdown), waits up to 5 s for it to exit, then kills it.
func (k *Kit) Shutdown(ctx context.Context) error {
	sctx, cancel := context.WithTimeout(ctx, ShutdownTimeout)
	defer cancel()
	err := k.Call(sctx, "kit.shutdown", map[string]any{}, nil)
	if errors.Is(err, ErrClosed) {
		err = nil // the kit may close the connection as it exits
	}
	select {
	case <-k.exited:
	case <-sctx.Done():
		k.kill()
	}
	k.Conn.Close()
	os.RemoveAll(k.dir)
	return err
}

func (k *Kit) kill() {
	if k.Conn != nil {
		k.Conn.Close()
	}
	_ = k.cmd.Process.Kill()
	<-k.exited
	os.RemoveAll(k.dir)
}
