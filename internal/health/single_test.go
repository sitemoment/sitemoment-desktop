// SPDX-License-Identifier: AGPL-3.0-or-later
package health

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/sitemoment/sitemoment-desktop/internal/rank"
)

func TestSingleCheckDoesNotCrawlOtherSitemapPages(t *testing.T) {
	var other atomic.Int32
	var base string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/robots.txt":
			fmt.Fprint(w, "User-agent: *\nDisallow: /blocked\n")
		case "/sitemap.xml":
			w.Header().Set("Content-Type", "application/xml")
			fmt.Fprintf(w, `<urlset><url><loc>%s/other</loc></url></urlset>`, base)
		case "/other":
			other.Add(1)
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, "<title>Other</title>")
		default:
			t.Error("fetched blocked page")
		}
	}))
	defer srv.Close()
	base = srv.URL
	checked, e := CheckURL(context.Background(), rank.NewFetcher(rank.FetcherConfig{AllowLoopback: true}), base+"/blocked", nil)
	if e != nil {
		t.Fatal(e)
	}
	if !checked.RobotsBlocked || checked.Page != nil || other.Load() != 0 {
		t.Fatalf("wrong target: %+v, other hits %d", checked, other.Load())
	}
}
