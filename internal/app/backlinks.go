// SPDX-License-Identifier: AGPL-3.0-or-later
package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/sitemoment/sitemoment-desktop/internal/backlinks"
	"github.com/sitemoment/sitemoment-desktop/internal/store"
)

const backlinksSettingPrefix = "backlinks.site."

type persistedEntryState struct {
	Status      backlinks.Status `json:"status"`
	ListingURL  string           `json:"listingUrl,omitempty"`
	SubmittedAt int64            `json:"submittedAt,omitempty"`
	UpdatedAt   int64            `json:"updatedAt,omitempty"`
	Notes       string           `json:"notes,omitempty"`
	CheckHTTP   int              `json:"checkHttp,omitempty"`
	CheckFound  bool             `json:"checkFound,omitempty"`
	CheckRel    string           `json:"checkRel,omitempty"`
	CheckAnchor string           `json:"checkAnchor,omitempty"`
	CheckError  string           `json:"checkError,omitempty"`
	CheckedAt   int64            `json:"checkedAt,omitempty"`
}

type persistedSiteBacklinks struct {
	Kit    backlinks.SubmissionKit        `json:"kit"`
	States map[string]persistedEntryState `json:"states"`
	Custom []backlinks.DirectoryEntry     `json:"custom,omitempty"`
}

// BacklinkService manages per-site cold-start directory submissions (Top 20 high-DR
// directories + custom backlinks), reusable submission kits, and live link verification.
type BacklinkService struct {
	Store *store.Store
	HTTP  *http.Client
	Now   func() time.Time
}

func (s *BacklinkService) now() int64 {
	if s.Now != nil {
		return s.Now().Unix()
	}
	return time.Now().Unix()
}

func backlinksKey(siteID int64) string {
	return fmt.Sprintf("%s%d", backlinksSettingPrefix, siteID)
}

func (s *BacklinkService) loadPersisted(ctx context.Context, siteID int64) persistedSiteBacklinks {
	out := persistedSiteBacklinks{States: map[string]persistedEntryState{}}
	if s.Store == nil {
		return out
	}
	raw, err := s.Store.Setting(ctx, backlinksKey(siteID))
	if err != nil || strings.TrimSpace(raw) == "" {
		return out
	}
	_ = json.Unmarshal([]byte(raw), &out)
	if out.States == nil {
		out.States = map[string]persistedEntryState{}
	}
	return out
}

func (s *BacklinkService) savePersisted(ctx context.Context, siteID int64, data persistedSiteBacklinks) error {
	if s.Store == nil {
		return errors.New("store unavailable")
	}
	b, err := json.Marshal(data)
	if err != nil {
		return err
	}
	return s.Store.SetSetting(ctx, backlinksKey(siteID), string(b))
}

func (s *BacklinkService) buildView(site store.Site, p persistedSiteBacklinks) backlinks.SiteBacklinks {
	kit := p.Kit
	if strings.TrimSpace(kit.SiteURL) == "" && site.Host != "" {
		kit.SiteURL = "https://" + site.Host
	}
	if strings.TrimSpace(kit.ProductName) == "" && site.Host != "" {
		base := strings.Split(strings.TrimPrefix(site.Host, "www."), ".")[0]
		if len(base) > 0 {
			kit.ProductName = strings.ToUpper(base[:1]) + base[1:]
		}
	}
	builtin := backlinks.Top20Directories()
	items := make([]backlinks.DirectoryEntry, 0, len(builtin)+len(p.Custom))
	for _, entry := range builtin {
		if st, ok := p.States[entry.ID]; ok {
			applyEntryState(&entry, st)
		}
		items = append(items, entry)
	}
	for i, custom := range p.Custom {
		custom.Custom = true
		custom.Rank = len(builtin) + i + 1
		if custom.Status == "" {
			custom.Status = backlinks.StatusTodo
		}
		if st, ok := p.States[custom.ID]; ok {
			applyEntryState(&custom, st)
		}
		items = append(items, custom)
	}
	return backlinks.SiteBacklinks{
		SiteID:  site.ID,
		Host:    site.Host,
		Kit:     kit,
		Items:   items,
		Summary: backlinks.ComputeSummary(items),
	}
}

func applyEntryState(e *backlinks.DirectoryEntry, st persistedEntryState) {
	if st.Status != "" {
		e.Status = st.Status
	}
	e.ListingURL = st.ListingURL
	e.SubmittedAt = st.SubmittedAt
	e.UpdatedAt = st.UpdatedAt
	e.Notes = st.Notes
	e.CheckHTTP = st.CheckHTTP
	e.CheckFound = st.CheckFound
	e.CheckRel = st.CheckRel
	e.CheckAnchor = st.CheckAnchor
	e.CheckError = st.CheckError
	e.CheckedAt = st.CheckedAt
}

// Get returns the full backlink workspace (kit + Top 20 + custom entries + summary) for siteID.
func (s *BacklinkService) Get(ctx context.Context, siteID int64) (backlinks.SiteBacklinks, error) {
	if s.Store == nil {
		return backlinks.SiteBacklinks{}, errors.New("store unavailable")
	}
	site, err := s.Store.Site(ctx, siteID)
	if err != nil {
		return backlinks.SiteBacklinks{}, err
	}
	p := s.loadPersisted(ctx, siteID)
	return s.buildView(site, p), nil
}

// SaveKit updates the site's reusable directory submission kit.
func (s *BacklinkService) SaveKit(ctx context.Context, siteID int64, kit backlinks.SubmissionKit) (backlinks.SiteBacklinks, error) {
	site, err := s.Store.Site(ctx, siteID)
	if err != nil {
		return backlinks.SiteBacklinks{}, err
	}
	p := s.loadPersisted(ctx, siteID)
	p.Kit = backlinks.SubmissionKit{
		ProductName:      strings.TrimSpace(kit.ProductName),
		SiteURL:          strings.TrimSpace(kit.SiteURL),
		Tagline:          strings.TrimSpace(kit.Tagline),
		ShortDescription: strings.TrimSpace(kit.ShortDescription),
		LongDescription:  strings.TrimSpace(kit.LongDescription),
		Categories:       strings.TrimSpace(kit.Categories),
		ContactEmail:     strings.TrimSpace(kit.ContactEmail),
		Pricing:          strings.TrimSpace(kit.Pricing),
		LogoURL:          strings.TrimSpace(kit.LogoURL),
	}
	if err := s.savePersisted(ctx, siteID, p); err != nil {
		return backlinks.SiteBacklinks{}, err
	}
	return s.buildView(site, p), nil
}

// UpdateEntry updates status, listing URL, and notes for one directory entry (by id or name).
func (s *BacklinkService) UpdateEntry(ctx context.Context, siteID int64, idOrName, statusStr, listingURL, notes string) (backlinks.SiteBacklinks, error) {
	site, err := s.Store.Site(ctx, siteID)
	if err != nil {
		return backlinks.SiteBacklinks{}, err
	}
	p := s.loadPersisted(ctx, siteID)
	view := s.buildView(site, p)

	entryID := resolveBacklinkID(view.Items, idOrName)
	if entryID == "" {
		return backlinks.SiteBacklinks{}, fmt.Errorf("未找到目录 %q", idOrName)
	}

	st := p.States[entryID]
	if statusStr != "" {
		ns := backlinks.Status(strings.ToLower(strings.TrimSpace(statusStr)))
		switch ns {
		case backlinks.StatusTodo, backlinks.StatusSubmitted, backlinks.StatusLive, backlinks.StatusSkipped:
			st.Status = ns
		default:
			return backlinks.SiteBacklinks{}, fmt.Errorf("无效的状态 %q（可选 todo | submitted | live | skipped）", statusStr)
		}
	}
	now := s.now()
	if (st.Status == backlinks.StatusSubmitted || st.Status == backlinks.StatusLive) && st.SubmittedAt == 0 {
		st.SubmittedAt = now
	}
	st.ListingURL = strings.TrimSpace(listingURL)
	st.Notes = strings.TrimSpace(notes)
	st.UpdatedAt = now
	p.States[entryID] = st

	if err := s.savePersisted(ctx, siteID, p); err != nil {
		return backlinks.SiteBacklinks{}, err
	}
	return s.buildView(site, p), nil
}

// AddCustom adds a user-defined directory or backlink target to the site's list.
func (s *BacklinkService) AddCustom(ctx context.Context, siteID int64, name, submitURL, linkType string, dr int, notes string) (backlinks.SiteBacklinks, error) {
	site, err := s.Store.Site(ctx, siteID)
	if err != nil {
		return backlinks.SiteBacklinks{}, err
	}
	name = strings.TrimSpace(name)
	submitURL = strings.TrimSpace(submitURL)
	if name == "" || submitURL == "" {
		return backlinks.SiteBacklinks{}, errors.New("请填写目录名称和提交/页面链接")
	}
	if !strings.HasPrefix(submitURL, "http://") && !strings.HasPrefix(submitURL, "https://") {
		submitURL = "https://" + submitURL
	}
	domain := ""
	if u, perr := url.Parse(submitURL); perr == nil {
		domain = strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	}
	linkType = strings.ToLower(strings.TrimSpace(linkType))
	if linkType != "dofollow" && linkType != "nofollow" && linkType != "mixed" {
		linkType = "dofollow"
	}
	if dr < 0 {
		dr = 0
	}
	if dr > 100 {
		dr = 100
	}

	p := s.loadPersisted(ctx, siteID)
	id := "custom-" + uuid.NewString()[:8]
	now := s.now()
	p.Custom = append(p.Custom, backlinks.DirectoryEntry{
		ID:        id,
		Name:      name,
		Domain:    domain,
		DR:        dr,
		Tier:      3,
		LinkType:  linkType,
		Cost:      "free",
		Category:  "自定义目录",
		SubmitURL: submitURL,
		Custom:    true,
		Status:    backlinks.StatusTodo,
		UpdatedAt: now,
		Notes:     strings.TrimSpace(notes),
	})
	p.States[id] = persistedEntryState{
		Status:    backlinks.StatusTodo,
		Notes:     strings.TrimSpace(notes),
		UpdatedAt: now,
	}
	if err := s.savePersisted(ctx, siteID, p); err != nil {
		return backlinks.SiteBacklinks{}, err
	}
	return s.buildView(site, p), nil
}

// RemoveCustom deletes a user-added directory entry from the site.
func (s *BacklinkService) RemoveCustom(ctx context.Context, siteID int64, id string) (backlinks.SiteBacklinks, error) {
	site, err := s.Store.Site(ctx, siteID)
	if err != nil {
		return backlinks.SiteBacklinks{}, err
	}
	p := s.loadPersisted(ctx, siteID)
	next := make([]backlinks.DirectoryEntry, 0, len(p.Custom))
	for _, c := range p.Custom {
		if c.ID != id {
			next = append(next, c)
		}
	}
	p.Custom = next
	delete(p.States, id)
	if err := s.savePersisted(ctx, siteID, p); err != nil {
		return backlinks.SiteBacklinks{}, err
	}
	return s.buildView(site, p), nil
}

// VerifyEntry fetches the entry's ListingURL and checks whether it contains a live
// backlink to site.Host (and whether it is dofollow or nofollow).
func (s *BacklinkService) VerifyEntry(ctx context.Context, siteID int64, idOrName string) (backlinks.SiteBacklinks, error) {
	site, err := s.Store.Site(ctx, siteID)
	if err != nil {
		return backlinks.SiteBacklinks{}, err
	}
	p := s.loadPersisted(ctx, siteID)
	view := s.buildView(site, p)

	entryID := resolveBacklinkID(view.Items, idOrName)
	if entryID == "" {
		return backlinks.SiteBacklinks{}, fmt.Errorf("未找到目录 %q", idOrName)
	}
	var target backlinks.DirectoryEntry
	for _, it := range view.Items {
		if it.ID == entryID {
			target = it
			break
		}
	}
	vr := backlinks.VerifyBacklink(ctx, s.HTTP, target.ListingURL, site.Host)
	now := s.now()
	st := p.States[entryID]
	if st.Status == "" {
		st.Status = target.Status
	}
	st.ListingURL = target.ListingURL
	st.Notes = target.Notes
	st.CheckHTTP = vr.HTTPStatus
	st.CheckFound = vr.Found
	st.CheckRel = vr.Rel
	st.CheckAnchor = vr.Anchor
	st.CheckError = vr.Error
	st.CheckedAt = now
	st.UpdatedAt = now
	if vr.Found {
		st.Status = backlinks.StatusLive
		if st.SubmittedAt == 0 {
			st.SubmittedAt = now
		}
	}
	p.States[entryID] = st
	if err := s.savePersisted(ctx, siteID, p); err != nil {
		return backlinks.SiteBacklinks{}, err
	}
	return s.buildView(site, p), nil
}

// VerifyAll verifies every directory entry on siteID that has a non-empty ListingURL.
func (s *BacklinkService) VerifyAll(ctx context.Context, siteID int64) (backlinks.SiteBacklinks, error) {
	site, err := s.Store.Site(ctx, siteID)
	if err != nil {
		return backlinks.SiteBacklinks{}, err
	}
	p := s.loadPersisted(ctx, siteID)
	view := s.buildView(site, p)
	now := s.now()
	checkedAny := false

	for _, it := range view.Items {
		if strings.TrimSpace(it.ListingURL) == "" {
			continue
		}
		checkedAny = true
		vr := backlinks.VerifyBacklink(ctx, s.HTTP, it.ListingURL, site.Host)
		st := p.States[it.ID]
		if st.Status == "" {
			st.Status = it.Status
		}
		st.ListingURL = it.ListingURL
		st.Notes = it.Notes
		st.CheckHTTP = vr.HTTPStatus
		st.CheckFound = vr.Found
		st.CheckRel = vr.Rel
		st.CheckAnchor = vr.Anchor
		st.CheckError = vr.Error
		st.CheckedAt = now
		st.UpdatedAt = now
		if vr.Found {
			st.Status = backlinks.StatusLive
			if st.SubmittedAt == 0 {
				st.SubmittedAt = now
			}
		}
		p.States[it.ID] = st
	}
	if !checkedAny {
		return view, errors.New("还没有任何目录填写「已上线页面链接」，请先在对应行填入提交后的页面 URL")
	}
	if err := s.savePersisted(ctx, siteID, p); err != nil {
		return backlinks.SiteBacklinks{}, err
	}
	return s.buildView(site, p), nil
}

func resolveBacklinkID(items []backlinks.DirectoryEntry, query string) string {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return ""
	}
	qCompact := strings.ReplaceAll(strings.ReplaceAll(q, " ", ""), "-", "")
	for _, it := range items {
		if strings.ToLower(it.ID) == q || strings.ToLower(it.Name) == q || strings.ToLower(it.Domain) == q {
			return it.ID
		}
		nameCompact := strings.ReplaceAll(strings.ReplaceAll(strings.ToLower(it.Name), " ", ""), "-", "")
		if nameCompact == qCompact {
			return it.ID
		}
	}
	return ""
}
