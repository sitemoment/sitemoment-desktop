// SPDX-License-Identifier: AGPL-3.0-or-later
package health

import (
	"context"
	"time"

	"github.com/sitemoment/sitemoment-desktop/internal/rank"
	"github.com/sitemoment/sitemoment-desktop/internal/store"
)

// SingleResult is an ephemeral single-page check; it never replaces daily history.
type SingleResult struct {
	Page          *rank.CrawledPage `json:"page,omitempty"`
	Audit         *rank.Report      `json:"audit,omitempty"`
	Issues        []store.Issue     `json:"issues"`
	RobotsBlocked bool              `json:"robotsBlocked"`
}

// CheckURL uses the same crawl, site rules and regression rules as Checker.
// Site-wide duplicate/cannibalization rules need a full crawl and aren't asserted here.
func CheckURL(ctx context.Context, f *rank.Fetcher, raw string, prev map[string]store.Page) (SingleResult, error) {
	res, e := rank.Crawl(ctx, f, raw, rank.CrawlOptions{SingleURL: true, MaxPages: 1, Concurrency: 1, Budget: 40 * time.Second, SitemapLimit: 1000})
	if e != nil {
		return SingleResult{}, e
	}
	out := SingleResult{Issues: fromRank(rank.SiteIssues(res)), RobotsBlocked: !res.Allowed(raw) || res.RobotsStatus >= 500}
	if len(res.Pages) > 0 {
		out.Page = &res.Pages[0]
		if out.Page.OK() {
			out.Audit, _ = rank.Audit(ctx, f, raw)
		}
	}
	ni, ca, lost := regressed(prev, res, time.Now().Unix())
	for _, v := range []struct {
		code, sev string
		urls      []string
	}{{CodeNewNoindex, rank.SeverityP0, ni}, {CodeCanonical, rank.SeverityP1, ca}, {CodeLost, rank.SeverityP0, lost}} {
		if len(v.urls) > 0 {
			out.Issues = append(out.Issues, newIssue(v.code, v.sev, v.urls))
		}
	}
	return out, nil
}
