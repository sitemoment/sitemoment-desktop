// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build kit

package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/sitemoment/sitemoment-desktop/internal/outreach/core"
)

// First launch on a Mac that has a 0.1.x workspace in ~/Documents/OutreachDex: it opens, with its
// contacts, instead of a new workspace beside it.
func TestOpenDefaultAdoptsTheLegacyWorkspace(t *testing.T) {
	h := newHarness(t)
	home := filepath.Join(h.dir, "home")
	legacy := filepath.Join(home, "Documents", "OutreachDex")
	root := h.open(filepath.Join("home", "Documents", "OutreachDex"))
	slug := h.slug(root, "Kept Person")
	h.a.Close()
	config, _ := os.ReadFile(filepath.Join(legacy, core.ConfigFile))
	os.Remove(filepath.Join(legacy, core.ConfigFile))
	os.WriteFile(filepath.Join(legacy, core.LegacyConfigFile), config, 0o644)

	a, err := New(filepath.Join(h.dir, "data2"), bundle(), func(string, any) {})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	h.a = a
	info, err := a.OpenDefault(context.Background(), home)
	if err != nil {
		t.Fatal(err)
	}
	if info["root"] != root {
		t.Fatalf("opened %v, want %s", info["root"], root)
	}
	if detail := h.call(root, "contact.get", map[string]any{"slug": slug}).(map[string]any); detail["contact"] == nil {
		t.Errorf("the 0.1.x contact is missing: %v", detail)
	}
	if _, err := os.Stat(filepath.Join(home, "Documents", "OutreachDex 2")); err == nil {
		t.Error("a second default workspace was created")
	}
}
