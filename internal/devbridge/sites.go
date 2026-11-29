// SPDX-License-Identifier: AGPL-3.0-or-later
package devbridge

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/sitemoment/sitemoment-desktop/internal/store"
)

type Settings struct {
	Enabled bool    `json:"enabled"`
	Sites   []int64 `json:"sites"`
	Write   bool    `json:"write"`
}

func ReadSettings(ctx context.Context, st *store.Store) (Settings, error) {
	c := Settings{Sites: []int64{}}
	for _, x := range []struct {
		k string
		v any
	}{{"enabled", &c.Enabled}, {"sites", &c.Sites}, {"write", &c.Write}} {
		s, e := st.Setting(ctx, "devbridge."+x.k)
		if e != nil {
			return c, e
		}
		if s != "" {
			if e = json.Unmarshal([]byte(s), x.v); e != nil {
				return Settings{}, fmt.Errorf("AI 编程助手设置无效")
			}
		}
	}
	return c, nil
}
func (c Settings) allows(id int64) bool {
	for _, s := range c.Sites {
		if s == id {
			return true
		}
	}
	return false
}
func canonicalPath(p string) string {
	if p == "" {
		return ""
	}
	a, e := filepath.Abs(p)
	if e != nil {
		return ""
	}
	if r, e := filepath.EvalSymlinks(a); e == nil {
		a = r
	}
	return filepath.Clean(a)
}
func ancestors(p string) []string {
	p = canonicalPath(p)
	var out []string
	for p != "" {
		out = append(out, p)
		q := filepath.Dir(p)
		if q == p {
			break
		}
		p = q
	}
	return out
}

// ResolveSite follows the documented precedence and fails on ambiguous evidence.
// Git is read only from local files; no git subprocess or remote request is used.
func (b *Bridge) ResolveSite(ctx context.Context, want string) (store.Site, error) {
	sites, e := b.Store.Sites(ctx)
	if e != nil {
		return store.Site{}, e
	}
	choose := func(matches []store.Site) (store.Site, error) {
		if len(matches) == 1 {
			return matches[0], nil
		}
		return store.Site{}, fmt.Errorf("仓库对应多个站点，请传 site")
	}
	byHost := func(host string) (store.Site, error) {
		h, e := store.NormalizeHost(host)
		if e == nil {
			for _, s := range sites {
				if s.Host == h {
					return s, nil
				}
			}
		}
		return store.Site{}, fmt.Errorf("没有找到站点，请传 site 或在设置里关联仓库")
	}
	if want != "" {
		return byHost(want)
	}
	dirs := ancestors(b.WorkDir)
	for _, d := range dirs {
		var matches []store.Site
		for _, s := range sites {
			if s.RepoPath != "" && canonicalPath(s.RepoPath) == d {
				matches = append(matches, s)
			}
		}
		if len(matches) > 0 {
			return choose(matches)
		}
	}
	var root, gitdir string
	for _, d := range dirs {
		p := filepath.Join(d, ".git")
		info, e := os.Stat(p)
		if e != nil {
			continue
		}
		root = d
		gitdir = p
		if !info.IsDir() {
			raw, e := os.ReadFile(p)
			if e != nil {
				return store.Site{}, e
			}
			v, ok := strings.CutPrefix(strings.TrimSpace(string(raw)), "gitdir:")
			if !ok {
				return store.Site{}, fmt.Errorf("无效的 .git 文件")
			}
			gitdir = strings.TrimSpace(v)
			if !filepath.IsAbs(gitdir) {
				gitdir = filepath.Join(d, gitdir)
			}
		}
		break
	}
	if root != "" {
		raw, e := os.ReadFile(filepath.Join(root, ".sitemoment"))
		if e == nil {
			v := strings.TrimSpace(string(raw))
			if strings.ContainsAny(v, "\r\n") {
				return store.Site{}, fmt.Errorf(".sitemoment 必须是一行域名")
			}
			return byHost(v)
		}
		if !os.IsNotExist(e) {
			return store.Site{}, e
		}
		if common, e := os.ReadFile(filepath.Join(gitdir, "commondir")); e == nil {
			p := strings.TrimSpace(string(common))
			if !filepath.IsAbs(p) {
				p = filepath.Join(gitdir, p)
			}
			gitdir = p
		}
		remote := repository(localOrigin(filepath.Join(gitdir, "config")))
		if remote != "" {
			var matches []store.Site
			for _, s := range sites {
				p, e := b.Store.MXDPProduct(ctx, s.ID)
				if e == nil && repository(p.Repository) == remote {
					matches = append(matches, s)
				} else if e != nil && e != store.ErrNotFound {
					return store.Site{}, e
				}
			}
			if len(matches) > 0 {
				return choose(matches)
			}
		}
	}
	if len(sites) == 1 {
		return sites[0], nil
	}
	return store.Site{}, fmt.Errorf("请传 site 或在设置里关联仓库；可用站点见 sites")
}
func localOrigin(path string) string {
	raw, e := os.ReadFile(path)
	if e != nil {
		return ""
	}
	section := ""
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			section = strings.ToLower(line)
			continue
		}
		if section != `[remote "origin"]` {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if ok && strings.EqualFold(strings.TrimSpace(k), "url") {
			v = strings.TrimSpace(v)
			if s, e := strconv.Unquote(v); e == nil {
				v = s
			}
			return v
		}
	}
	return ""
}
func repository(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	if !strings.Contains(v, "://") && strings.Contains(v, "@") {
		_, v, _ = strings.Cut(v, "@")
		v = strings.Replace(v, ":", "/", 1)
	}
	if strings.Contains(v, "://") {
		u, e := url.Parse(v)
		if e != nil {
			return ""
		}
		v = strings.ToLower(u.Hostname()) + "/" + strings.TrimPrefix(u.Path, "/")
	}
	return strings.TrimSuffix(strings.TrimSuffix(strings.Trim(v, "/"), ".git"), "/")
}
