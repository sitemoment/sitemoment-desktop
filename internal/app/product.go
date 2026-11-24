// SPDX-License-Identifier: AGPL-3.0-or-later
package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/sitemoment/sitemoment-desktop/internal/mxdp"
	"github.com/sitemoment/sitemoment-desktop/internal/mxdpsync"
	"github.com/sitemoment/sitemoment-desktop/internal/secret"
	"github.com/sitemoment/sitemoment-desktop/internal/store"
)

// mxdpTokenKey is the keychain key of a site's MXDP token.
func mxdpTokenKey(siteID int64) string { return "mxdp-" + strconv.FormatInt(siteID, 10) }

// errNoMXDPToken means the site's token is missing from the keychain.
var errNoMXDPToken = fmt.Errorf("产品数据的 token 不在钥匙串里，请重新连接: %w", mxdp.ErrUnauthorized)

// errMXDPOtherBase means the keychain holds a token for another address
// than the one asked for (or a value without an address).
var errMXDPOtherBase = fmt.Errorf("产品数据没有连接到这个地址，请重新连接: %w", mxdp.ErrUnauthorized)

// mxdpSecret is the keychain value of a site's MXDP token: the API base it
// belongs to, a newline, the token. Tying the two keeps a sync that still
// reads an earlier address from sending it a newer address's token.
func mxdpSecret(base, token string) string { return base + "\n" + token }

// MXDPTokens reads sites' MXDP tokens from the keychain (mxdpsync.Tokens).
// It is not a frontend service.
type MXDPTokens struct{ Secrets secret.Store }

// MXDPToken implements mxdpsync.Tokens: the site's token, only when it was
// saved for base.
func (m *MXDPTokens) MXDPToken(siteID int64, base string) (string, error) {
	v, err := m.Secrets.Get(mxdpTokenKey(siteID))
	if errors.Is(err, secret.ErrNotFound) {
		return "", errNoMXDPToken
	}
	if err != nil {
		return "", err
	}
	b, t, ok := strings.Cut(v, "\n")
	if !ok || base == "" || b != base || t == "" {
		return "", errMXDPOtherBase
	}
	return t, nil
}

// ProductService binds a site to a product's MXDP data source.
type ProductService struct {
	Store   *store.Store
	Secrets secret.Store
	HTTP    *http.Client     // from internal/netproxy
	Limiter mxdp.Limiter     // the sync's per-host limiter; nil: none
	Sync    func(int64)      // starts a background sync
	Now     func() time.Time // default time.Now
}

// ProductInfo is what the frontend shows about a site's product data.
type ProductInfo struct {
	Bound     bool               `json:"bound"`
	Base      string             `json:"base"`
	Product   *store.MXDPProduct `json:"product,omitempty"` // nil until a manifest was read
	Resources []string           `json:"resources"`         // readable resources, in sync order
	Counts    store.MXDPCounts   `json:"counts"`
	SyncedAt  int64              `json:"syncedAt"` // last complete sync, 0 if none
}

func (p *ProductService) now() time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return time.Now()
}

// Connect reads the manifest at base with token and, when it is MXDP/1,
// keeps the token in the keychain, binds the site (a different address
// clears the site's earlier product data), saves the manifest snapshot and
// starts a sync.
func (p *ProductService) Connect(ctx context.Context, siteID int64, base, token string) (ProductInfo, error) {
	api, err := mxdp.NormalizeBase(base)
	if err != nil {
		return ProductInfo{}, errors.New("地址必须是 https 开头（本地开发可以用 http://localhost）")
	}
	token = strings.TrimSpace(token)
	if token == "" || strings.ContainsAny(token, " \t\r\n") {
		return ProductInfo{}, errors.New("请填写 MXDP token")
	}
	if _, err := p.Store.Site(ctx, siteID); err != nil {
		return ProductInfo{}, err
	}
	m, err := (&mxdp.Client{HTTP: p.HTTP, Base: api, Token: token, Limiter: p.Limiter}).Manifest(ctx)
	if err != nil {
		return ProductInfo{}, errors.New(syncMessage(err))
	}
	key := mxdpTokenKey(siteID)
	prev, perr := p.Secrets.Get(key)
	if err := p.Secrets.Set(key, mxdpSecret(api, token)); err != nil {
		return ProductInfo{}, err
	}
	err = p.Store.BindMXDP(ctx, siteID, api)
	if err == nil {
		err = p.Store.SaveMXDPProduct(ctx, api, mxdpsync.Snapshot(siteID, m, p.now().Unix()))
	}
	if err != nil {
		// Best effort: put back the secret this call replaced.
		switch {
		case perr == nil:
			_ = p.Secrets.Set(key, prev)
		case errors.Is(perr, secret.ErrNotFound):
			_ = p.Secrets.Delete(key)
		}
		return ProductInfo{}, err
	}
	if p.Sync != nil {
		p.Sync(siteID)
	}
	return p.Info(ctx, siteID)
}

// Disconnect unbinds the site's product data, deletes it locally and
// removes the token from the keychain.
func (p *ProductService) Disconnect(ctx context.Context, siteID int64) error {
	if err := p.Store.BindMXDP(ctx, siteID, ""); err != nil {
		return err
	}
	return p.Secrets.Delete(mxdpTokenKey(siteID))
}

// Info describes the site's product data source.
func (p *ProductService) Info(ctx context.Context, siteID int64) (ProductInfo, error) {
	site, err := p.Store.Site(ctx, siteID)
	if err != nil {
		return ProductInfo{}, err
	}
	info := ProductInfo{Bound: site.MXDPBase != "", Base: site.MXDPBase, Resources: []string{}}
	if !info.Bound {
		return info, nil
	}
	prod, err := p.Store.MXDPProduct(ctx, siteID)
	switch {
	case err == nil:
		info.Product = &prod
		info.Resources = manifestResources(prod.Manifest)
	case !errors.Is(err, store.ErrNotFound):
		return ProductInfo{}, err
	}
	if info.Counts, err = p.Store.MXDPCounts(ctx, siteID); err != nil {
		return ProductInfo{}, err
	}
	info.SyncedAt, err = p.Store.LastFetched(ctx, siteID, "mxdp", "fetch")
	return info, err
}

// manifestResources lists the resources of a stored manifest, in sync order.
func manifestResources(raw string) []string {
	out := []string{}
	var m mxdp.Manifest
	if json.Unmarshal([]byte(raw), &m) != nil {
		return out
	}
	for _, r := range mxdp.Resources {
		if m.Has(r) {
			out = append(out, r)
		}
	}
	return out
}
