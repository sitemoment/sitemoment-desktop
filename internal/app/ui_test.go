// SPDX-License-Identifier: AGPL-3.0-or-later
package app

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/sitemoment/sitemoment-desktop/internal/store"
)

func TestUISettings(t *testing.T) {
	st := openStore(t) // openStore uses t.TempDir().
	s := &UIService{Store: st}
	values := map[string]string{"ui.tabs": `[{"id":"all","kind":"all","page":"overview","view":{}}]`, "ui.activeTab": `"all"`}
	if err := s.Save(ctx, values); err != nil {
		t.Fatal(err)
	}
	restored, err := (&UIService{Store: st}).Load(ctx, []string{"ui.tabs", "ui.activeTab", "ui.missing"})
	if err != nil || restored["ui.tabs"] != values["ui.tabs"] || restored["ui.activeTab"] != `"all"` || restored["ui.missing"] != "" {
		t.Fatalf("restore = %v, %v", restored, err)
	}
	for _, invalid := range []map[string]string{{"sync.paused": "true", "ui.activeTab": `"bad"`}, {"ui.tabs": "not json"}, {"ui.": "null"}} {
		if err := s.Save(ctx, invalid); err == nil {
			t.Fatal("invalid preference accepted")
		}
	}
	restored, _ = s.Load(ctx, []string{"ui.activeTab"})
	if restored["ui.activeTab"] != `"all"` {
		t.Fatal("invalid snapshot partly saved")
	}
	if _, err := s.Load(ctx, []string{"google.clientSecret"}); err == nil {
		t.Fatal("non-UI setting exposed")
	}
	if err := s.Save(ctx, map[string]string{"ui.activeTab": ""}); err != nil {
		t.Fatal(err)
	}
	restored, _ = s.Load(ctx, []string{"ui.activeTab"})
	if restored["ui.activeTab"] != "" {
		t.Fatal("preference not removed")
	}
}

func TestUISettingsReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ui.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	svc := &UIService{Store: st}
	if err := svc.Save(ctx, map[string]string{"ui.tabs": "[]", "ui.activeTab": `"last"`}); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	got, err := (&UIService{Store: reopened}).Load(ctx, []string{"ui.activeTab"})
	if err != nil || got["ui.activeTab"] != `"last"` {
		t.Fatalf("reopened = %v, %v", got, err)
	}
}

func TestUISettingsBounds(t *testing.T) {
	svc := &UIService{Store: openStore(t)}
	if err := svc.Save(ctx, map[string]string{"ui.tabs": `"` + strings.Repeat("a", 1024*1024) + `"`}); err == nil {
		t.Fatal("oversized snapshot accepted")
	}
	keys := make([]string, 65)
	if _, err := svc.Load(ctx, keys); err == nil {
		t.Fatal("oversized read accepted")
	}
}
