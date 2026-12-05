// SPDX-License-Identifier: AGPL-3.0-or-later

// Package skills embeds built-in SiteMoment AI skills (such as seo-static-audit)
// into the desktop binary so users can view, enable/disable, sync to Claude Code /
// Codex / Antigravity / project repos, and run deterministic audits right inside the app.
package skills

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

//go:embed all:catalog
var catalogFS embed.FS

// BuiltinSkill describes a bundled AI skill shipped inside SiteMoment Desktop.
type BuiltinSkill struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Category    string   `json:"category"`
	Summary     string   `json:"summary"`
	Tags        []string `json:"tags"`
	SkillMD     string   `json:"skillMd"`
	SpecMD      string   `json:"specMd"`
	HasAuditor  bool     `json:"hasAuditor"`
	ScriptRel   string   `json:"scriptRel"`
}

// AuditFinding matches one FAIL/WARN/PASS finding emitted by audit_seo.py --json.
type AuditFinding struct {
	Severity string `json:"severity"`
	Category string `json:"category"`
	Scope    string `json:"scope"`
	Code     string `json:"code"`
	Message  string `json:"message"`
}

// AuditPageSummary summarizes one audited HTML page.
type AuditPageSummary struct {
	Path          string   `json:"path"`
	Status        int      `json:"status"`
	Title         string   `json:"title"`
	H1Count       int      `json:"h1Count"`
	InternalLinks int      `json:"internalLinks"`
	JSScripts     int      `json:"jsScripts"`
	JSONLDTypes   []string `json:"jsonLdTypes"`
}

// AuditCounts summarizes finding counts.
type AuditCounts struct {
	Fail int `json:"fail"`
	Warn int `json:"warn"`
	Pass int `json:"pass"`
}

// SEOAuditReport is the structured JSON output from scripts/audit_seo.py.
type SEOAuditReport struct {
	Target       string             `json:"target"`
	BaseURL      string             `json:"baseUrl"`
	Mode         string             `json:"mode"`
	PagesAudited int                `json:"pagesAudited"`
	Counts       AuditCounts        `json:"counts"`
	Pages        []AuditPageSummary `json:"pages"`
	Findings     []AuditFinding     `json:"findings"`
}

// Catalog returns all built-in skills bundled inside SiteMoment Desktop.
func Catalog() []BuiltinSkill {
	skillMD, _ := fs.ReadFile(catalogFS, "catalog/seo-static-audit/SKILL.md")
	specMD, _ := fs.ReadFile(catalogFS, "catalog/seo-static-audit/references/spec.md")
	return []BuiltinSkill{
		{
			ID:       "seo-static-audit",
			Name:     "SEO 静态页落地与自动检测",
			Category: "SEO 技术规范",
			Summary:  "按 15 节静态站 SEO 规范（HTML-first、Astro、Head/图标/字体 Preload、Canonical/Robots、OG/Twitter、JSON-LD @graph、robots.txt/sitemap/llms.txt、真实 <a href> 导航、真 404、Blog 分页+RSS、Help 源码侧栏）自动审计线上页或本地 dist 目录，并指导 AI 逐项修复。",
			Tags:     []string{"HTML-first", "Astro / SSG", "JSON-LD", "llms.txt", "Blog & Help", "Python 自动审计"},
			SkillMD:  string(skillMD),
			SpecMD:   string(specMD),
			HasAuditor: true,
			ScriptRel:  "scripts/audit_seo.py",
		},
	}
}

// ByID returns the built-in skill matching id.
func ByID(id string) (BuiltinSkill, bool) {
	for _, s := range Catalog() {
		if s.ID == id {
			return s, true
		}
	}
	return BuiltinSkill{}, false
}

// TargetDirs returns the standard user-level skill directories for Claude Code,
// Codex, and Antigravity.
type AgentTargets struct {
	Codex       string
	Claude      string
	Antigravity string
}

// DefaultAgentTargets resolves ~/.codex/skills, ~/.claude/skills, ~/.gemini/config/skills.
func DefaultAgentTargets() AgentTargets {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return AgentTargets{}
	}
	return AgentTargets{
		Codex:       filepath.Join(home, ".codex", "skills"),
		Claude:      filepath.Join(home, ".claude", "skills"),
		Antigravity: filepath.Join(home, ".gemini", "config", "skills"),
	}
}

// IsInstalled reports whether skillID/SKILL.md exists inside skillsRoot.
func IsInstalled(skillID, skillsRoot string) bool {
	if strings.TrimSpace(skillsRoot) == "" || strings.TrimSpace(skillID) == "" {
		return false
	}
	p := filepath.Join(skillsRoot, skillID, "SKILL.md")
	info, err := os.Stat(p)
	return err == nil && !info.IsDir()
}

// InstallTo writes all embedded files of skillID into <skillsRoot>/<skillID>/.
// If the destination is a symlink, it writes through to the real directory (or replaces broken symlinks).
func InstallTo(skillID, skillsRoot string) (string, error) {
	if _, ok := ByID(skillID); !ok {
		return "", fmt.Errorf("unknown built-in skill %q", skillID)
	}
	if strings.TrimSpace(skillsRoot) == "" {
		return "", errors.New("empty destination skills directory")
	}
	dstRoot := filepath.Join(skillsRoot, skillID)
	// Resolve symlink if it points to an existing directory; otherwise create real dir.
	if info, err := os.Lstat(dstRoot); err == nil && info.Mode()&os.ModeSymlink != 0 {
		if resolved, rerr := filepath.EvalSymlinks(dstRoot); rerr == nil {
			dstRoot = resolved
		} else {
			_ = os.Remove(dstRoot)
		}
	}
	srcRoot := "catalog/" + skillID
	err := fs.WalkDir(catalogFS, srcRoot, func(path string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return werr
		}
		rel, err := filepath.Rel(srcRoot, path)
		if err != nil {
			return err
		}
		target := dstRoot
		if rel != "." {
			target = filepath.Join(dstRoot, filepath.FromSlash(rel))
		}
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := fs.ReadFile(catalogFS, path)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		perm := os.FileMode(0o644)
		if strings.HasSuffix(target, ".py") || strings.HasSuffix(target, ".sh") {
			perm = 0o755
		}
		return os.WriteFile(target, data, perm)
	})
	if err != nil {
		return "", err
	}
	return dstRoot, nil
}

// RemoveFrom deletes <skillsRoot>/<skillID> (whether directory or symlink).
func RemoveFrom(skillID, skillsRoot string) error {
	if strings.TrimSpace(skillsRoot) == "" || strings.TrimSpace(skillID) == "" {
		return nil
	}
	target := filepath.Join(skillsRoot, skillID)
	info, err := os.Lstat(target)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return os.Remove(target)
	}
	return os.RemoveAll(target)
}

// EnsureLocalScript extracts the embedded skill into <dataDir>/skills/<skillID>
// and returns the absolute path to its auditor script.
func EnsureLocalScript(dataDir, skillID string) (string, error) {
	sk, ok := ByID(skillID)
	if !ok {
		return "", fmt.Errorf("unknown built-in skill %q", skillID)
	}
	if sk.ScriptRel == "" {
		return "", errors.New("skill has no executable auditor script")
	}
	root := filepath.Join(dataDir, "skills")
	installed, err := InstallTo(skillID, root)
	if err != nil {
		return "", err
	}
	return filepath.Join(installed, filepath.FromSlash(sk.ScriptRel)), nil
}

// RunSEOAudit runs the embedded audit_seo.py script against a live URL or local
// static build directory and parses its structured JSON report.
func RunSEOAudit(ctx context.Context, dataDir, target, baseURL string, maxPages int) (SEOAuditReport, error) {
	target = strings.TrimSpace(target)
	if target == "" {
		return SEOAuditReport{}, errors.New("请提供要检测的站点 URL 或本地静态产物目录")
	}
	if maxPages <= 0 || maxPages > 30 {
		maxPages = 8
	}
	scriptPath, err := EnsureLocalScript(dataDir, "seo-static-audit")
	if err != nil {
		return SEOAuditReport{}, err
	}
	pythonBin := findPython()
	if pythonBin == "" {
		return SEOAuditReport{}, errors.New("本机未找到 python3，无法运行静态 SEO 检测脚本")
	}
	args := []string{scriptPath, target, "--max-pages", fmt.Sprintf("%d", maxPages), "--json"}
	if strings.TrimSpace(baseURL) != "" {
		args = append(args, "--base-url", strings.TrimSpace(baseURL))
	}
	cmd := exec.CommandContext(ctx, pythonBin, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	runErr := cmd.Run()
	// audit_seo.py exits 1 when FAIL > 0 while still writing valid JSON to stdout.
	raw := bytes.TrimSpace(stdout.Bytes())
	if len(raw) == 0 {
		if runErr != nil {
			return SEOAuditReport{}, fmt.Errorf("检测脚本执行失败：%v %s", runErr, strings.TrimSpace(stderr.String()))
		}
		return SEOAuditReport{}, errors.New("检测脚本未返回输出")
	}
	var report SEOAuditReport
	if err := json.Unmarshal(raw, &report); err != nil {
		return SEOAuditReport{}, fmt.Errorf("解析检测结果失败：%w（stderr: %s）", err, strings.TrimSpace(stderr.String()))
	}
	return report, nil
}

func findPython() string {
	candidates := []string{"python3", "python"}
	if runtime.GOOS == "windows" {
		candidates = []string{"python.exe", "python3.exe", "py.exe"}
	}
	for _, c := range candidates {
		if p, err := exec.LookPath(c); err == nil && p != "" {
			return p
		}
	}
	for _, p := range []string{"/usr/bin/python3", "/opt/homebrew/bin/python3", "/usr/local/bin/python3"} {
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p
		}
	}
	return ""
}
