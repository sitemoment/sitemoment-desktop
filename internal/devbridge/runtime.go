// SPDX-License-Identifier: AGPL-3.0-or-later
package devbridge

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"time"
	_ "time/tzdata"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sitemoment/sitemoment-desktop/internal/app"
	"github.com/sitemoment/sitemoment-desktop/internal/google"
	"github.com/sitemoment/sitemoment-desktop/internal/netproxy"
	"github.com/sitemoment/sitemoment-desktop/internal/paths"
	"github.com/sitemoment/sitemoment-desktop/internal/rank"
	"github.com/sitemoment/sitemoment-desktop/internal/secret"
	"github.com/sitemoment/sitemoment-desktop/internal/store"
	"github.com/sitemoment/sitemoment-desktop/internal/webdata"
)

// New wires only read clients. No scheduler, sync, model or paid client is started.
type Options struct{ GoogleClientID, GoogleClientSecret string }

func New(st *store.Store, dir string, options ...Options) *Bridge {
	proxy := netproxy.New()
	httpc := proxy.Client(60 * time.Second)
	secrets := secret.Keyring{Service: "SiteMoment"}
	prod := &app.ProductService{Store: st, Secrets: secrets, HTTP: httpc}
	b := &Bridge{Store: st, WorkDir: dir, Product: app.AgentProduct{Service: prod}, Fetcher: rank.NewFetcher(rank.FetcherConfig{Proxy: proxy.Proxy}), LocalFetcher: rank.NewFetcher(rank.FetcherConfig{AllowLoopback: true}), PSI: webdata.NewPSI("", "", webdata.WithProxy(proxy.Proxy))}
	oauth := &google.OAuth{HTTP: httpc, ClientID: os.Getenv("SITEMOMENT_GOOGLE_CLIENT_ID"), ClientSecret: os.Getenv("SITEMOMENT_GOOGLE_CLIENT_SECRET")}
	if len(options) > 0 && oauth.ClientID == "" {
		oauth.ClientID = options[0].GoogleClientID
		oauth.ClientSecret = options[0].GoogleClientSecret
	}
	config := &app.GoogleConfig{Store: st, OAuth: oauth}
	config.Load(context.Background())
	tokens := &app.GoogleTokens{OAuth: oauth, Secrets: secrets}
	b.QueryPages = func(ctx context.Context, s store.Site, from, to string) ([]google.Row, error) {
		key := "devbridge:gsc-query-page:" + s.GSCProperty + ":" + from + ":" + to
		if raw, _, hit, e := st.WebCache(ctx, key, time.Now().Unix()); e == nil && hit {
			var rows []google.Row
			if json.Unmarshal([]byte(raw), &rows) == nil {
				return rows, nil
			}
		}
		token, e := tokens.AccessToken(ctx, s.GoogleAccount)
		if e != nil {
			return nil, e
		}
		rows, e := (&google.GSC{HTTP: httpc}).Query(ctx, token, s.GSCProperty, google.Query{Start: from, End: to, Dimensions: []string{"query", "page"}})
		if e != nil {
			return nil, e
		}
		raw, _ := json.Marshal(rows)
		e = st.SetWebCache(ctx, key, string(raw), time.Now().Unix(), time.Now().Add(time.Hour).Unix())
		return rows, e
	}
	return b
}

// Run uses the desktop data directory and migrations, then exclusively stdio MCP.
func Run(ctx context.Context, options ...Options) error {
	dir, e := paths.DataDir()
	if e != nil {
		return e
	}
	st, e := store.Open(filepath.Join(dir, "sitemoment.db"))
	if e != nil {
		return e
	}
	defer st.Close()
	if e = st.Migrate(ctx); e != nil {
		return e
	}
	if e = st.PruneDevbridgeCalls(ctx, time.Now().Unix()); e != nil {
		return e
	}
	cwd, e := os.Getwd()
	if e != nil {
		return e
	}
	return New(st, cwd, options...).Server().Run(ctx, &mcp.StdioTransport{})
}
