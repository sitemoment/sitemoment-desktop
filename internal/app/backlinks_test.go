// SPDX-License-Identifier: AGPL-3.0-or-later
package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/sitemoment/sitemoment-desktop/internal/backlinks"
)

func TestBacklinkServiceLifecycleAndVerify(t *testing.T) {
	st, siteID := openTestSEOAPIStore(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<html><body><a href="https://thumbnailsnap.com/">ThumbnailSnap HD</a></body></html>`))
	}))
	defer srv.Close()

	svc := &BacklinkService{Store: st, HTTP: srv.Client()}
	ctx := context.Background()

	// 1. Default view returns all 20 high-DR directories + pre-filled kit defaults.
	view, err := svc.Get(ctx, siteID)
	if err != nil {
		t.Fatalf("Get failed: %v", err)
	}
	if len(view.Items) != 20 || view.Summary.Todo != 20 {
		t.Fatalf("unexpected initial items/summary: len=%d summary=%+v", len(view.Items), view.Summary)
	}
	if view.Kit.SiteURL != "https://thumbnailsnap.com" {
		t.Fatalf("expected default siteUrl, got %q", view.Kit.SiteURL)
	}

	// 2. Save submission kit.
	view, err = svc.SaveKit(ctx, siteID, backlinks.SubmissionKit{
		ProductName:      "ThumbnailSnap",
		SiteURL:          "https://thumbnailsnap.com",
		Tagline:          "Download HD YouTube thumbnails in one click",
		ShortDescription: "Free online YouTube thumbnail grabber and analyzer.",
		Categories:       "YouTube Tools, Creator Economy, Free Utilities",
	})
	if err != nil || view.Kit.Tagline != "Download HD YouTube thumbnails in one click" {
		t.Fatalf("SaveKit failed: %v %+v", err, view.Kit)
	}

	// 3. Mark SaaSHub submitted with a live listing URL, then verify -> auto-promotes to live + dofollow.
	view, err = svc.UpdateEntry(ctx, siteID, "SaaSHub", "submitted", srv.URL+"/saashub-listing", "已提交")
	if err != nil || view.Summary.Submitted != 1 {
		t.Fatalf("UpdateEntry failed: %v summary=%+v", err, view.Summary)
	}

	view, err = svc.VerifyEntry(ctx, siteID, "saashub")
	if err != nil {
		t.Fatalf("VerifyEntry failed: %v", err)
	}
	if view.Summary.Live != 1 || view.Summary.VerifiedFollow != 1 {
		t.Fatalf("expected auto-promoted live dofollow, got summary=%+v", view.Summary)
	}

	// 4. Add & remove custom directory.
	view, err = svc.AddCustom(ctx, siteID, "Product Hunt", "https://www.producthunt.com/posts/new", "nofollow", 91, "Launch day")
	if err != nil || len(view.Items) != 21 {
		t.Fatalf("AddCustom failed: %v len=%d", err, len(view.Items))
	}
	customID := view.Items[20].ID
	view, err = svc.RemoveCustom(ctx, siteID, customID)
	if err != nil || len(view.Items) != 20 {
		t.Fatalf("RemoveCustom failed: %v len=%d", err, len(view.Items))
	}
}
