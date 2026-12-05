// SPDX-License-Identifier: AGPL-3.0-or-later
package app

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"

	"github.com/sitemoment/sitemoment-desktop/internal/skills"
	"github.com/sitemoment/sitemoment-desktop/internal/store"
)

const skillsEnabledSettingKey = "skills.enabled"

// SkillView is the full status and content of one built-in SiteMoment skill.
type SkillView struct {
	ID                   string   `json:"id"`
	Name                 string   `json:"name"`
	Category             string   `json:"category"`
	Summary              string   `json:"summary"`
	Tags                 []string `json:"tags"`
	Enabled              bool     `json:"enabled"`
	HasAuditor           bool     `json:"hasAuditor"`
	SkillMD              string   `json:"skillMd"`
	SpecMD               string   `json:"specMd"`
	InstalledClaude      bool     `json:"installedClaude"`
	InstalledCodex       bool     `json:"installedCodex"`
	InstalledAntigravity bool     `json:"installedAntigravity"`
	InstalledRepo        bool     `json:"installedRepo"`
	RepoPath             string   `json:"repoPath"`
	ScriptPath           string   `json:"scriptPath"`
}

// SkillService manages SiteMoment's built-in AI skills (enable/disable, sync to
// Claude Code / Codex / Antigravity / site repo, and run embedded static SEO audits).
type SkillService struct {
	Store   *store.Store
	DataDir string
	// Optional test override for user agent skill directories.
	Targets *skills.AgentTargets
}

func (s *SkillService) targets() skills.AgentTargets {
	if s.Targets != nil {
		return *s.Targets
	}
	return skills.DefaultAgentTargets()
}

func (s *SkillService) loadEnabled(ctx context.Context) map[string]bool {
	out := map[string]bool{}
	if s.Store == nil {
		return out
	}
	raw, err := s.Store.Setting(ctx, skillsEnabledSettingKey)
	if err != nil || strings.TrimSpace(raw) == "" {
		return out
	}
	_ = json.Unmarshal([]byte(raw), &out)
	return out
}

func (s *SkillService) saveEnabled(ctx context.Context, m map[string]bool) error {
	if s.Store == nil {
		return nil
	}
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return s.Store.SetSetting(ctx, skillsEnabledSettingKey, string(b))
}

// EnabledIDs returns the IDs of all skills currently enabled in SiteMoment.
func (s *SkillService) EnabledIDs(ctx context.Context) []string {
	m := s.loadEnabled(ctx)
	var out []string
	for _, sk := range skills.Catalog() {
		if m[sk.ID] {
			out = append(out, sk.ID)
		}
	}
	return out
}

// List returns every built-in skill along with its enable toggle, install status
// across local coding agents (and optional siteID's bound repo), and full docs.
func (s *SkillService) List(ctx context.Context, siteID int64) ([]SkillView, error) {
	enabled := s.loadEnabled(ctx)
	t := s.targets()
	repoPath := ""
	if siteID > 0 && s.Store != nil {
		if site, err := s.Store.Site(ctx, siteID); err == nil {
			repoPath = strings.TrimSpace(site.RepoPath)
		}
	}
	repoSkillsDir := ""
	if repoPath != "" {
		repoSkillsDir = filepath.Join(repoPath, ".agents", "skills")
	}

	cat := skills.Catalog()
	out := make([]SkillView, 0, len(cat))
	for _, sk := range cat {
		scriptPath := ""
		if s.DataDir != "" && sk.ScriptRel != "" {
			scriptPath = filepath.Join(s.DataDir, "skills", sk.ID, filepath.FromSlash(sk.ScriptRel))
		}
		out = append(out, SkillView{
			ID:                   sk.ID,
			Name:                 sk.Name,
			Category:             sk.Category,
			Summary:              sk.Summary,
			Tags:                 sk.Tags,
			Enabled:              enabled[sk.ID],
			HasAuditor:           sk.HasAuditor,
			SkillMD:              sk.SkillMD,
			SpecMD:               sk.SpecMD,
			InstalledClaude:      skills.IsInstalled(sk.ID, t.Claude),
			InstalledCodex:       skills.IsInstalled(sk.ID, t.Codex),
			InstalledAntigravity: skills.IsInstalled(sk.ID, t.Antigravity),
			InstalledRepo:        repoSkillsDir != "" && skills.IsInstalled(sk.ID, repoSkillsDir),
			RepoPath:             repoPath,
			ScriptPath:           scriptPath,
		})
	}
	return out, nil
}

// SetEnabled enables or disables skillID in SiteMoment.
// When enabling, it automatically extracts the local auditor script and installs
// the skill into Claude Code, Codex, and Antigravity user skill directories so
// the user's AI immediately discovers and can use it.
func (s *SkillService) SetEnabled(ctx context.Context, skillID string, enable bool, siteID int64) ([]SkillView, error) {
	if _, ok := skills.ByID(skillID); !ok {
		return nil, errors.New("未知的内置 Skill: " + skillID)
	}
	m := s.loadEnabled(ctx)
	m[skillID] = enable
	if err := s.saveEnabled(ctx, m); err != nil {
		return nil, err
	}
	t := s.targets()
	if enable {
		if s.DataDir != "" {
			_, _ = skills.EnsureLocalScript(s.DataDir, skillID)
		}
		for _, dir := range []string{t.Codex, t.Claude, t.Antigravity} {
			if dir != "" {
				_, _ = skills.InstallTo(skillID, dir)
			}
		}
	}
	return s.List(ctx, siteID)
}

// SyncToAgent installs or removes skillID for a specific target:
// "claude" | "codex" | "antigravity" | "all" | "repo".
func (s *SkillService) SyncToAgent(ctx context.Context, skillID, target string, install bool, siteID int64) ([]SkillView, error) {
	if _, ok := skills.ByID(skillID); !ok {
		return nil, errors.New("未知的内置 Skill: " + skillID)
	}
	t := s.targets()
	var dirs []string
	switch strings.ToLower(strings.TrimSpace(target)) {
	case "claude":
		dirs = []string{t.Claude}
	case "codex":
		dirs = []string{t.Codex}
	case "antigravity":
		dirs = []string{t.Antigravity}
	case "all":
		dirs = []string{t.Codex, t.Claude, t.Antigravity}
	case "repo":
		if siteID <= 0 || s.Store == nil {
			return nil, errors.New("请先选择一个站点")
		}
		site, err := s.Store.Site(ctx, siteID)
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(site.RepoPath) == "" {
			return nil, errors.New("该站点尚未绑定本地代码仓库（请先在 站点设置 关联代码仓库）")
		}
		dirs = []string{filepath.Join(site.RepoPath, ".agents", "skills")}
	default:
		return nil, errors.New("未知的目标：" + target)
	}
	for _, d := range dirs {
		if d == "" {
			continue
		}
		if install {
			if _, err := skills.InstallTo(skillID, d); err != nil {
				return nil, err
			}
		} else {
			if err := skills.RemoveFrom(skillID, d); err != nil {
				return nil, err
			}
		}
	}
	return s.List(ctx, siteID)
}

// RunSEOAudit runs the embedded `seo-static-audit` deterministic Python auditor
// against target (live URL, local dev URL, or local static build directory like ./dist).
// If target is empty and siteID > 0, it audits https://<site.Host>.
func (s *SkillService) RunSEOAudit(ctx context.Context, siteID int64, target string, maxPages int) (skills.SEOAuditReport, error) {
	target = strings.TrimSpace(target)
	baseURL := ""
	if siteID > 0 && s.Store != nil {
		if site, err := s.Store.Site(ctx, siteID); err == nil && site.Host != "" {
			baseURL = "https://" + site.Host
			if target == "" {
				target = baseURL
			}
		}
	}
	if target == "" {
		return skills.SEOAuditReport{}, errors.New("请输入要检测的网址或本地静态构建目录（例如 ./dist）")
	}
	return skills.RunSEOAudit(ctx, s.DataDir, target, baseURL, maxPages)
}
