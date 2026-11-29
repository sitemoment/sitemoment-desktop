// SPDX-License-Identifier: AGPL-3.0-or-later
package app

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/sitemoment/sitemoment-desktop/internal/store"
)

// Check returns the exact check referenced by a notification, including checks
// outside the recent history list. Never substitute the site's newest check.
func (h *HealthService) Check(ctx context.Context, siteID, crawlID int64) (HealthView, error) {
	c, err := h.Ops.Store.Crawl(ctx, crawlID)
	if errors.Is(err, store.ErrNotFound) {
		return HealthView{}, errors.New("这次体检记录已删除或已过期")
	}
	if err != nil {
		return HealthView{}, err
	}
	if c.SiteID != siteID {
		return HealthView{}, errors.New("这次体检不属于当前站点")
	}
	v := HealthView{Latest: &c, Last: &c}
	if c.Summary != "" {
		if err := json.Unmarshal([]byte(c.Summary), &v.Summary); err != nil {
			return HealthView{}, err
		}
	}
	v.Issues, err = h.Ops.Store.CrawlIssues(ctx, c.ID)
	return v, err
}
