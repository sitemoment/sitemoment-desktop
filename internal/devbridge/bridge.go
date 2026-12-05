// SPDX-License-Identifier: AGPL-3.0-or-later
// Package devbridge exposes an explicitly authorized, read-only coding MCP.
package devbridge

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sitemoment/sitemoment-desktop/internal/agent"
	"github.com/sitemoment/sitemoment-desktop/internal/google"
	"github.com/sitemoment/sitemoment-desktop/internal/rank"
	"github.com/sitemoment/sitemoment-desktop/internal/redact"
	"github.com/sitemoment/sitemoment-desktop/internal/store"
	"github.com/sitemoment/sitemoment-desktop/internal/webdata"
)

type Bridge struct {
	Store   *store.Store
	WorkDir string
	Product agent.Product
	// Fetcher checks online URLs with the normal guards (no loopback, no
	// private addresses, 80/443 only, also on redirects). LocalFetcher has
	// AllowLoopback and is used only for literal loopback URLs, so an online
	// page that redirects to (or resolves to) 127.0.0.1 is still refused.
	Fetcher      *rank.Fetcher
	LocalFetcher *rank.Fetcher
	PSI          *webdata.PSI
	QueryPages   func(context.Context, store.Site, string, string) ([]google.Row, error)
}

func (b *Bridge) Server() *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "sitemoment", Version: "1.0.0"}, nil)
	// Record SDK-level rejections too, without persisting their argument-bearing errors.
	s.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if method != "tools/call" {
				return next(ctx, method, req)
			}
			if r, ok := req.(*mcp.CallToolRequest); ok {
				cfg, e := ReadSettings(ctx, b.Store)
				if e != nil || !cfg.Enabled {
					client := ""
					if p := r.Session.InitializeParams(); p != nil && p.ClientInfo != nil {
						client = p.ClientInfo.Name
					}
					return b.Call(ctx, client, r.Params.Name, nil), nil
				}
			}
			called := false
			response, err := next(context.WithValue(ctx, callMarker{}, &called), method, req)
			if !called {
				if r, ok := req.(*mcp.CallToolRequest); ok {
					client := ""
					if p := r.Session.InitializeParams(); p != nil && p.ClientInfo != nil {
						client = p.ClientInfo.Name
					}
					c := store.DevbridgeCall{CreatedAt: time.Now().Unix(), Client: redact.Secrets(redact.Text(client, 200)), Tool: redact.Secrets(redact.Text(r.Params.Name, 100)), Error: "工具不存在或参数不符合定义"}
					if e := b.Store.RecordDevbridgeCall(context.WithoutCancel(ctx), c); e != nil {
						return nil, fmt.Errorf("无法写入调用记录")
					}
				}
			}
			return response, err
		}
	})
	for _, def := range definitions() {
		s.AddTool(&mcp.Tool{Name: def.name, Description: def.description, InputSchema: def.schema, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}}, func(ctx context.Context, r *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			args := map[string]any{}
			if e := json.Unmarshal(r.Params.Arguments, &args); e != nil {
				return result(map[string]any{"error": "参数必须是 JSON 对象"}, true), nil
			}
			client := ""
			if p := r.Session.InitializeParams(); p != nil && p.ClientInfo != nil {
				client = p.ClientInfo.Name
			}
			return b.Call(ctx, client, r.Params.Name, args), nil
		})
	}
	for _, name := range []string{"sm_seo_pass", "sm_fix_errors"} {
		s.AddPrompt(&mcp.Prompt{Name: name, Description: "使用 SiteMoment 证据修复代码并验证"}, func(_ context.Context, r *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
			text := Workflow
			if r.Params.Name == "sm_fix_errors" {
				text = "先调用 sm_fix_queue，kinds=[\"error\",\"performance\",\"ai\"]。\n" + text
			}
			return &mcp.GetPromptResult{Messages: []*mcp.PromptMessage{{Role: "user", Content: &mcp.TextContent{Text: text}}}}, nil
		})
	}
	return s
}

type callMarker struct{}

// Call is also used by the desktop's test button; every call re-reads permissions.
func (b *Bridge) Call(ctx context.Context, client, name string, args map[string]any) *mcp.CallToolResult {
	if called, ok := ctx.Value(callMarker{}).(*bool); ok {
		*called = true
	}
	var site store.Site
	var out any
	var err error
	count := 0
	cfg, e := ReadSettings(ctx, b.Store)
	err = e
	if err == nil && !cfg.Enabled {
		err = fmt.Errorf("请在 SiteMoment 设置 → AI 编程助手 里打开")
	}
	if err == nil {
		if name == "sm_sites" {
			out, err = b.sites(ctx, cfg, limit(args))
			count = countRows(out)
		} else if name == "sm_matrix_queue" {
			out, err = b.matrixQueue(ctx, cfg, args)
			count = countRows(out)
		} else {
			site, err = b.ResolveSite(ctx, str(args, "site"))
			if err == nil && !cfg.allows(site.ID) {
				err = fmt.Errorf("站点 %s 未授权，请在 SiteMoment 设置 → AI 编程助手 勾选此站点", site.Host)
			}
			if err == nil {
				out, err = b.run(ctx, site, name, args)
				count = countRows(out)
			}
		}
	}
	if err != nil {
		count = 0
	}
	if err != nil {
		out = map[string]any{"error": redact.Secrets(redact.Text(err.Error(), 2000))}
		if cfg.Enabled && site.ID == 0 {
			if list, e := b.sites(ctx, cfg, 100); e == nil {
				out.(map[string]any)["sites"] = list.(map[string]any)["sites"]
			}
		}
	}
	c := store.DevbridgeCall{CreatedAt: time.Now().Unix(), Client: redact.Secrets(redact.Text(client, 200)), Tool: redact.Secrets(redact.Text(name, 100)), SiteID: site.ID, ResultCount: count}
	if err != nil {
		c.Error = redact.Secrets(redact.Text(err.Error(), 1000))
	}
	if e := b.Store.RecordDevbridgeCall(context.WithoutCancel(ctx), c); e != nil {
		return result(map[string]any{"error": "无法写入调用记录，请重试"}, true)
	}
	return result(out, err != nil)
}
func result(v any, failed bool) *mcp.CallToolResult {
	raw, _ := json.Marshal(v)
	var safe any
	_ = json.Unmarshal(raw, &safe)
	safe = sanitize(safe)
	raw, _ = json.Marshal(safe)
	text := redact.Truncate(string(raw), 9999)
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}, StructuredContent: safe, IsError: failed}
}
func sanitize(v any) any {
	switch x := v.(type) {
	case string:
		return redact.Secrets(redact.Stack(x, 10000))
	case []any:
		if len(x) > 100 {
			x = x[:100]
		}
		for i, y := range x {
			x[i] = sanitize(y)
		}
		return x
	case map[string]any:
		for k, y := range x {
			low := strings.NewReplacer("_", "", "-", "").Replace(strings.ToLower(k))
			if low == "token" || low == "apikey" || low == "refreshtoken" || low == "accesstoken" || low == "credential" || low == "authorization" || low == "secret" || low == "password" || low == "modelkey" || low == "clientsecret" {
				delete(x, k)
			} else {
				x[k] = sanitize(y)
			}
		}
	}
	return v
}
func countRows(v any) int {
	raw, _ := json.Marshal(v)
	var x map[string]any
	_ = json.Unmarshal(raw, &x)
	for _, k := range []string{"items", "rows", "sites", "samples"} {
		if r, ok := x[k].([]any); ok {
			return len(r)
		}
	}
	return 1
}
func str(a map[string]any, k string) string { v, _ := a[k].(string); return strings.TrimSpace(v) }
func limit(a map[string]any) int {
	n := 20
	switch v := a["limit"].(type) {
	case float64:
		n = int(v)
	case int:
		n = v
	}
	return min(100, max(1, n))
}
func (b *Bridge) sites(ctx context.Context, cfg Settings, n int) (any, error) {
	sites, e := b.Store.Sites(ctx)
	if e != nil {
		return nil, e
	}
	rows := []any{}
	for _, s := range sites {
		if !cfg.allows(s.ID) {
			continue
		}
		latest := map[string]string{}
		for source, slice := range map[string]string{"gsc": "date", "ga": "date", "bing": "daily"} {
			v, e := b.Store.LatestDay(ctx, s.ID, source, slice)
			if e != nil {
				return nil, e
			}
			latest[source] = v
		}
		v, e := b.Store.MXDPLatestDay(ctx, s.ID)
		if e != nil {
			return nil, e
		}
		latest["mxdp"] = v
		if cfDay, ce := b.Store.LatestCFDay(ctx, s.ID); ce == nil && cfDay != "" {
			latest["cf"] = cfDay
		}
		rows = append(rows, map[string]any{"id": s.ID, "host": s.Host, "name": s.Name, "repoPath": s.RepoPath, "sources": map[string]bool{"gsc": s.GSCProperty != "", "ga4": s.GAProperty != "", "bing": s.BingSite != "", "mxdp": s.MXDPBase != "", "cf": s.CFZoneID != ""}, "latest": latest})
		if len(rows) >= n {
			break
		}
	}
	return map[string]any{"sites": rows, "note": "仅列出已授权站点；请传 site 或在设置里关联仓库"}, nil
}
func (b *Bridge) agentRead(ctx context.Context, s store.Site, name string, a map[string]any) (any, error) {
	copied := map[string]any{}
	for k, v := range a {
		copied[k] = v
	}
	copied["site"] = s.Host
	copied["limit"] = float64(limit(a))
	r, e := agent.CodingRead(ctx, &agent.Env{Deps: &agent.Deps{Store: b.Store, Product: b.Product}, Site: s}, name, copied)
	if e != nil {
		return nil, e
	}
	var out any
	if json.Unmarshal([]byte(r.Text), &out) != nil {
		out = map[string]any{"text": r.Text}
	}
	return out, nil
}
