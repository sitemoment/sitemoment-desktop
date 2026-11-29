// SPDX-License-Identifier: AGPL-3.0-or-later
package app

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/sitemoment/sitemoment-desktop/internal/bing"
	"github.com/sitemoment/sitemoment-desktop/internal/cloud"
	"github.com/sitemoment/sitemoment-desktop/internal/gscsync"
	"github.com/sitemoment/sitemoment-desktop/internal/store"
)

type failingBatchCloud struct {
	fakeCloud
	calls int
}

func (f *failingBatchCloud) Data(ctx context.Context, tool string, params map[string]any) (cloud.DataResult, error) {
	f.calls++
	if f.calls == 2 {
		return cloud.DataResult{}, errors.New("second batch unavailable")
	}
	return f.fakeCloud.Data(ctx, tool, params)
}

func TestKeywordPartialCloudResultRetainsChargesAndRetryIDs(t *testing.T) {
	k, st, site, _, _ := keywordService(t)
	fc := &failingBatchCloud{}
	k.Cloud = fc
	var chosen []int64
	for i := 0; i < 120; i++ {
		kw, err := st.AddKeyword(ctx, site.ID, fmt.Sprintf("word %03d", i), store.KindTarget, 1)
		if err != nil {
			t.Fatal(err)
		}
		chosen = append(chosen, kw.ID)
	}
	r, err := k.FetchCloud(ctx, site.ID, chosen)
	if err != nil || r.Updated != 100 || r.Credits != 1.5 || len(r.Failed) != 20 || r.Cached {
		t.Fatalf("partial result = %+v, %v", r, err)
	}
	for i, f := range r.Failed {
		if f.ID != chosen[100+i] || f.Error != "second batch unavailable" {
			t.Fatalf("failed item = %+v", f)
		}
	}
	first, err := st.Keyword(ctx, chosen[0])
	if err != nil || first.Volume.Value == nil {
		t.Fatalf("completed batch not saved: %+v, %v", first, err)
	}
	retry := make([]int64, len(r.Failed))
	for i, f := range r.Failed {
		retry[i] = f.ID
	}
	r, err = k.FetchCloud(ctx, site.ID, retry)
	if err != nil || r.Updated != 20 || len(fc.batches) != 2 || len(fc.batches[1]) != 20 {
		t.Fatalf("retry repeated successful work: %+v, %v, %v", r, err, fc.batches)
	}
}

type failingBingStats struct{ calls int }

func (f *failingBingStats) KeywordStats(context.Context, string, string, string, string) ([]bing.KeywordWeek, error) {
	f.calls++
	if f.calls == 2 {
		return nil, errors.New("bing unavailable")
	}
	return []bing.KeywordWeek{{Impressions: 42}}, nil
}
func TestKeywordPartialBingResult(t *testing.T) {
	k, st, site, _, _ := keywordService(t)
	k.Bing = &failingBingStats{}
	var chosen []int64
	for _, word := range []string{"one", "two", "three"} {
		kw, err := st.AddKeyword(ctx, site.ID, word, store.KindTarget, 1)
		if err != nil {
			t.Fatal(err)
		}
		chosen = append(chosen, kw.ID)
	}
	r, err := k.FetchBing(ctx, site.ID, chosen)
	if err != nil || r.Updated != 1 || r.Credits != 0 || len(r.Failed) != 2 || r.Failed[0].ID != chosen[1] {
		t.Fatalf("partial bing = %+v, %v", r, err)
	}
}

func TestSyncStatusDistinguishesBackfillFromComplete(t *testing.T) {
	st := openStore(t)
	site, err := st.AddSite(ctx, "backfill.example.com", 1)
	if err != nil {
		t.Fatal(err)
	}
	src := &fakeSource{name: "gsc", bound: true, res: gscsync.Result{Requests: 1, Remaining: 23}}
	finished := make(chan SyncStatus, 2)
	next := time.Now().Add(time.Minute).Unix()
	s := &SyncService{Store: st, Sources: []Source{src}, nextBackfillAt: next, Emit: func(_ string, data any) {
		if v, ok := data.(SyncStatus); ok && v.State != "running" {
			finished <- v
		}
	}}
	s.SyncNow(site.ID)
	select {
	case v := <-finished:
		if v.State != "done" || v.Remaining != 23 || v.NextBackfillAt != next {
			t.Fatalf("backfill status = %+v", v)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("sync timeout")
	}
	src.res.Remaining = 0
	s.SyncNow(site.ID)
	select {
	case v := <-finished:
		if v.State != "done" || v.Remaining != 0 || v.NextBackfillAt != 0 {
			t.Fatalf("complete status = %+v", v)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("sync timeout")
	}
}

func TestHealthNotificationLoadsExactCheck(t *testing.T) {
	st := openStore(t)
	site, _ := st.AddSite(ctx, "history.example.com", 1)
	other, _ := st.AddSite(ctx, "other.example.com", 1)
	old, err := st.StartCrawl(ctx, site.ID, "manual", 10)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.FinishCrawl(ctx, store.Crawl{ID: old, FinishedAt: 11, Score: 64, Summary: `{}`, P0: 1}, []store.Issue{{Code: "old", Severity: "p0", Title: "Old issue"}}); err != nil {
		t.Fatal(err)
	}
	newer, _ := st.StartCrawl(ctx, site.ID, "daily", 20)
	if err := st.FinishCrawl(ctx, store.Crawl{ID: newer, FinishedAt: 21, Score: 100, Summary: `{}`}, nil); err != nil {
		t.Fatal(err)
	}
	h := &HealthService{Ops: &Ops{Store: st}}
	v, err := h.Check(ctx, site.ID, old)
	if err != nil || v.Latest.ID != old || len(v.Issues) != 1 || v.Issues[0].Code != "old" {
		t.Fatalf("historical check = %+v, %v", v, err)
	}
	if _, err := h.Check(ctx, other.ID, old); err == nil {
		t.Fatal("accepted check of another site")
	}
	if _, err := h.Check(ctx, site.ID, 999); err == nil {
		t.Fatal("missing check silently replaced")
	}
}
