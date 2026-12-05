// SPDX-License-Identifier: AGPL-3.0-or-later
package devbridge

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sitemoment/sitemoment-desktop/internal/store"
)

// Service is the desktop settings API. ChooseDir is injected by main.go.
// None of its filesystem-writing methods are registered as MCP tools.
type Service struct {
	Store     *store.Store
	ChooseDir func() (string, error)
}
type View struct {
	Settings   Settings              `json:"settings"`
	Sites      []store.Site          `json:"sites"`
	Calls      []store.DevbridgeCall `json:"calls"`
	Executable string                `json:"executable"`
	Platform   string                `json:"platform"`
	Agents     string                `json:"agents"`
}

func (s *Service) Get(ctx context.Context) (View, error) {
	var v View
	var e error
	v.Settings, e = ReadSettings(ctx, s.Store)
	if e != nil {
		return v, e
	}
	v.Sites, e = s.Store.Sites(ctx)
	if e != nil {
		return v, e
	}
	v.Calls, e = s.Store.DevbridgeCalls(ctx)
	if e != nil {
		return v, e
	}
	v.Executable, e = os.Executable()
	v.Platform = runtime.GOOS
	v.Agents = AgentsSnippet
	return v, e
}
func (s *Service) Save(ctx context.Context, c Settings) error {
	sites, e := s.Store.Sites(ctx)
	if e != nil {
		return e
	}
	allowed := map[int64]bool{}
	for _, v := range sites {
		allowed[v.ID] = true
	}
	for _, id := range c.Sites {
		if !allowed[id] {
			return fmt.Errorf("站点不存在")
		}
	}
	vals := map[string]string{}
	for k, v := range map[string]any{"enabled": c.Enabled, "write": false, "sites": c.Sites} {
		raw, e := json.Marshal(v)
		if e != nil {
			return e
		}
		vals["devbridge."+k] = string(raw)
	}
	return s.Store.SetDevbridgeSettings(ctx, vals)
}
func (s *Service) AssociateRepo(ctx context.Context, id int64) (string, error) {
	if _, e := s.Store.Site(ctx, id); e != nil {
		return "", e
	}
	if s.ChooseDir == nil {
		return "", fmt.Errorf("目录选择器不可用")
	}
	p, e := s.ChooseDir()
	if e != nil || p == "" {
		return "", e
	}
	p = canonicalPath(p)
	info, e := os.Stat(p)
	if e != nil {
		return "", e
	}
	if !info.IsDir() {
		return "", fmt.Errorf("请选择目录")
	}
	return p, s.Store.SetRepoPath(ctx, id, p)
}
func (s *Service) ClearRepo(ctx context.Context, id int64) error {
	return s.Store.SetRepoPath(ctx, id, "")
}
func (s *Service) WriteSiteFile(ctx context.Context, id int64) (string, error) {
	return s.export(ctx, id, ".sitemoment", func(site store.Site) string { return site.Host + "\n" })
}
func (s *Service) ExportSkill(ctx context.Context, id int64) (string, error) {
	return s.export(ctx, id, filepath.Join(".claude", "skills", "sitemoment-seo", "SKILL.md"), func(store.Site) string { return Skill })
}
func (s *Service) export(ctx context.Context, id int64, rel string, body func(store.Site) string) (string, error) {
	site, e := s.Store.Site(ctx, id)
	if e != nil {
		return "", e
	}
	if site.RepoPath == "" {
		return "", fmt.Errorf("先关联代码仓库")
	}
	root := canonicalPath(site.RepoPath)
	target := filepath.Join(root, rel)
	// Refuse symlinked descendants, including a symlinked existing target.
	current := root
	parts := strings.Split(rel, string(filepath.Separator))
	for i, part := range parts {
		current = filepath.Join(current, part)
		info, e := os.Lstat(current)
		if e == nil {
			if info.Mode()&os.ModeSymlink != 0 {
				return "", fmt.Errorf("导出路径包含符号链接")
			}
			if i < len(parts)-1 && !info.IsDir() {
				return "", fmt.Errorf("导出路径不是目录")
			}
		} else if os.IsNotExist(e) && i < len(parts)-1 {
			if e = os.Mkdir(current, 0755); e != nil {
				return "", e
			}
		} else if e != nil && !os.IsNotExist(e) {
			return "", e
		}
	}
	text := body(site)
	f, e := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if os.IsExist(e) {
		old, e := os.ReadFile(target)
		if e == nil && string(old) == text {
			return target, nil
		}
		return "", fmt.Errorf("文件已存在，未覆盖：%s", target)
	}
	if e != nil {
		return "", e
	}
	_, e = f.WriteString(text)
	ce := f.Close()
	if e != nil {
		return "", e
	}
	return target, ce
}
func (s *Service) Test(ctx context.Context) string {
	cwd, _ := os.Getwd()
	r := New(s.Store, cwd).Call(ctx, "SiteMoment 设置测试", "sm_sites", map[string]any{})
	for _, c := range r.Content {
		if t, ok := c.(*mcp.TextContent); ok {
			return t.Text
		}
	}
	return "无结果"
}

// EnableAllSites turns on the read-only MCP bridge and authorizes every local site in one click.
func (s *Service) EnableAllSites(ctx context.Context) error {
	sites, e := s.Store.Sites(ctx)
	if e != nil {
		return e
	}
	ids := make([]int64, 0, len(sites))
	for _, site := range sites {
		ids = append(ids, site.ID)
	}
	return s.Save(ctx, Settings{Enabled: true, Sites: ids})
}
