// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build kit

package kitpool

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sitemoment/sitemoment-desktop/internal/outreach/khp"
)

// A kit whose kit.initialize answers another version than its package manifest is refused (H11).
func TestKitVersionMustMatchItsPackage(t *testing.T) {
	real, _ := filepath.Abs(filepath.Join("..", "..", "..", "third_party", "kition"))
	if dir := os.Getenv("KITION_SDK_BUNDLE"); dir != "" {
		real = dir
	}
	bundle := t.TempDir()
	os.Symlink(filepath.Join(real, "bin"), filepath.Join(bundle, "bin"))
	b, _ := os.ReadFile(filepath.Join(real, "SHA256SUMS"))
	os.WriteFile(filepath.Join(bundle, "SHA256SUMS"), b, 0o644)
	os.MkdirAll(filepath.Join(bundle, "kits", "table"), 0o755)
	manifest, _ := os.ReadFile(filepath.Join(real, "kits", "table", "kit.json"))
	m, _ := ReadManifest(real, "table")
	os.WriteFile(filepath.Join(bundle, "kits", "table", "kit.json"), []byte(strings.Replace(string(manifest), `"version": "`+m.Version+`"`, `"version": "0.0.1"`, 1)), 0o644)
	if changed, _ := ReadManifest(bundle, "table"); changed.Version != "0.0.1" {
		t.Fatalf("manifest %+v", changed)
	}
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "a.ktable"), nil, 0o644)
	pool := New(root, bundle, func(string) (*string, error) { return nil, nil })
	defer pool.Close()
	if _, err := pool.Commands(context.Background(), "a.ktable"); err == nil || !strings.Contains(err.Error(), "its package is 0.0.1") {
		t.Errorf("a kit of another version: %v", err)
	}
}

// The pool starts a kit only when its executable matches its pin (H11): the real kit.table,
// pinned to another SHA-256, is refused; pinned to its own, it starts.
func TestPoolRefusesAnExecutableThatDoesntMatchItsPin(t *testing.T) {
	real := testBundle()
	rel := filepath.ToSlash(strings.TrimPrefix(Executable(real, "table"), real+string(filepath.Separator)))
	sum, err := digest(Executable(real, "table"))
	if err != nil {
		t.Fatal(err)
	}
	bundle := t.TempDir()
	os.Symlink(filepath.Join(real, "bin"), filepath.Join(bundle, "bin"))
	os.MkdirAll(filepath.Join(bundle, "kits", "table"), 0o755)
	manifest, _ := os.ReadFile(filepath.Join(real, "kits", "table", "kit.json"))
	os.WriteFile(filepath.Join(bundle, "kits", "table", "kit.json"), manifest, 0o644)
	root := t.TempDir()
	for i, pin := range []string{strings.Repeat("0", 64), sum} {
		os.WriteFile(filepath.Join(bundle, "SHA256SUMS"), []byte(pin+"  "+rel+"\n"), 0o644)
		pool := New(root, bundle, khp.Version)
		_, err := pool.Create(context.Background(), fmt.Sprintf("t%d.ktable", i), "ktable", []Step{{Command: "table.tables.list"}}, "system:test")
		pool.Close()
		if pin == sum && err != nil {
			t.Errorf("pinned to its own SHA-256: %v", err)
		}
		if pin != sum && (err == nil || !strings.Contains(err.Error(), "doesn't match the one this OutreachDex was released with")) {
			t.Errorf("pinned to another SHA-256: %v", err)
		}
	}
}
