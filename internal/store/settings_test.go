// SPDX-License-Identifier: AGPL-3.0-or-later
package store

import "testing"

func TestSettings(t *testing.T) {
	s := open(t)
	if v, err := s.Setting(ctx, "llm.provider"); err != nil || v != "" {
		t.Fatalf("missing = %q, %v", v, err)
	}
	for _, v := range []string{"openai", "anthropic"} {
		if err := s.SetSetting(ctx, "llm.provider", v); err != nil {
			t.Fatal(err)
		}
		if got, err := s.Setting(ctx, "llm.provider"); err != nil || got != v {
			t.Fatalf("got %q, %v; want %q", got, err, v)
		}
	}
	if err := s.SetSetting(ctx, "llm.provider", ""); err != nil {
		t.Fatal(err)
	}
	if v, _ := s.Setting(ctx, "llm.provider"); v != "" {
		t.Fatalf("after delete = %q", v)
	}
}

func TestSetSettingsAtomic(t *testing.T) {
	s := open(t)
	before := map[string]string{"ui.tabs": "old tabs", "ui.activeTab": "old active"}
	if err := s.SetSettings(ctx, before); err != nil {
		t.Fatal(err)
	}
	// Simulate a storage failure partway through a snapshot, independent of map order.
	if _, err := s.db.ExecContext(ctx, `CREATE TRIGGER fail_ui_active BEFORE UPDATE ON settings WHEN NEW.key = 'ui.activeTab' BEGIN SELECT RAISE(ABORT, 'disk failure'); END`); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSettings(ctx, map[string]string{"ui.tabs": "new tabs", "ui.activeTab": "new active"}); err == nil {
		t.Fatal("storage failure ignored")
	}
	for key, want := range before {
		if got, err := s.Setting(ctx, key); err != nil || got != want {
			t.Fatalf("partial snapshot: %s = %q, %v", key, got, err)
		}
	}
	if _, err := s.db.ExecContext(ctx, "DROP TRIGGER fail_ui_active"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSettings(ctx, map[string]string{"ui.tabs": "", "ui.activeTab": "new active"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Setting(ctx, "ui.tabs"); got != "" {
		t.Fatal("deleted preference retained")
	}
	if got, _ := s.Setting(ctx, "ui.activeTab"); got != "new active" {
		t.Fatal("new snapshot not saved")
	}
}
