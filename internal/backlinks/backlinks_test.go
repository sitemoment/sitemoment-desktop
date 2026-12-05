// SPDX-License-Identifier: AGPL-3.0-or-later
package backlinks

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestTop20DirectoriesCompleteness(t *testing.T) {
	items := Top20Directories()
	if len(items) != 20 {
		t.Fatalf("expected 20 builtin directories, got %d", len(items))
	}
	wantNames := []string{
		"Trustpilot", "SourceForge", "Crunchbase", "G2", "Indie Hackers",
		"SaaSHub", "StackShare", "Startup Ranking", "Peerlist", "FutureTools",
		"GetLatka", "FoundrList", "SideProjectors", "CrowdReviews", "SiteLike",
		"PromoteProject", "IndieLaunch", "SaaS Browser", "ScoutForge", "Toolradar",
	}
	seenIDs := map[string]bool{}
	for i, want := range wantNames {
		if items[i].Name != want {
			t.Fatalf("rank %d = %q, want %q", i+1, items[i].Name, want)
		}
		if items[i].ID == "" || seenIDs[items[i].ID] {
			t.Fatalf("duplicate or empty id %q", items[i].ID)
		}
		seenIDs[items[i].ID] = true
		if items[i].SubmitURL == "" || items[i].Domain == "" {
			t.Fatalf("missing url/domain on %q", items[i].Name)
		}
	}
}

func TestVerifyBacklinkDofollowAndNofollow(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/dofollow":
			_, _ = w.Write([]byte(`<html><body><a href="https://thumbnailsnap.com" rel="nofollow">bad</a><a href="https://www.thumbnailsnap.com/tools">ThumbnailSnap</a></body></html>`))
		case "/nofollow":
			_, _ = w.Write([]byte(`<html><body><a href="https://thumbnailsnap.com/" rel="noopener nofollow">Visit</a></body></html>`))
		default:
			_, _ = w.Write([]byte(`<html><body><a href="https://other.com">Other</a></body></html>`))
		}
	}))
	defer srv.Close()

	ctx := context.Background()
	r1 := VerifyBacklink(ctx, srv.Client(), srv.URL+"/dofollow", "thumbnailsnap.com")
	if !r1.Found || r1.Rel != "dofollow" || r1.Anchor != "ThumbnailSnap" {
		t.Fatalf("dofollow check failed: %+v", r1)
	}

	r2 := VerifyBacklink(ctx, srv.Client(), srv.URL+"/nofollow", "thumbnailsnap.com")
	if !r2.Found || r2.Rel != "nofollow" || r2.Anchor != "Visit" {
		t.Fatalf("nofollow check failed: %+v", r2)
	}

	r3 := VerifyBacklink(ctx, srv.Client(), srv.URL+"/missing", "thumbnailsnap.com")
	if r3.Found || r3.Error == "" {
		t.Fatalf("missing link should report Found=false with error, got %+v", r3)
	}
}
