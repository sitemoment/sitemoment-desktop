// SPDX-License-Identifier: AGPL-3.0-or-later

package kitpool

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A bundle with one kit, its executable pinned by SHA256SUMS like the SDK bundle's.
func fakeBundle(t *testing.T) string {
	bundle := t.TempDir()
	os.MkdirAll(filepath.Join(bundle, "kits", "table"), 0o755)
	os.WriteFile(filepath.Join(bundle, "kits", "table", "kit.json"), []byte(`{"id":"kit.table","name":"Table","version":"1.2.3","agent":{"prefix":"table"}}`), 0o644)
	os.WriteFile(filepath.Join(bundle, "kits", "note"), nil, 0o644)
	exe := Executable(bundle, "table")
	os.MkdirAll(filepath.Dir(exe), 0o755)
	os.WriteFile(exe, []byte("kit executable"), 0o755)
	sum := sha256.Sum256([]byte("kit executable"))
	rel, _ := filepath.Rel(bundle, exe)
	os.WriteFile(filepath.Join(bundle, "SHA256SUMS"), []byte("0000  LICENSE\n"+hex.EncodeToString(sum[:])+"  "+filepath.ToSlash(rel)+"\n"), 0o644)
	return bundle
}

func tamper(t *testing.T, exe string) {
	os.WriteFile(exe, []byte("another executable"), 0o755)
	os.Chtimes(exe, time.Now().Add(time.Minute), time.Now().Add(time.Minute))
}

func TestVerifyAgainstTheBundlePins(t *testing.T) {
	bundle := fakeBundle(t)
	if err := Verify(bundle, "table"); err != nil {
		t.Fatal(err)
	}
	tamper(t, Executable(bundle, "table"))
	if err := Verify(bundle, "table"); err == nil || !strings.Contains(err.Error(), "The Table kit doesn't match") {
		t.Errorf("a changed executable: %v", err)
	}
	os.WriteFile(filepath.Join(bundle, "SHA256SUMS"), []byte("0000  LICENSE\n"), 0o644)
	if err := Verify(bundle, "table"); err == nil || !strings.Contains(err.Error(), "isn't pinned") {
		t.Errorf("an unpinned executable: %v", err)
	}
	if err := Verify(bundle, "sheet"); err == nil || strings.Contains(err.Error(), "KITION") {
		t.Errorf("a kit that isn't shipped: %v", err)
	}
}

// A packaged app pins what it signed; its own pins take the place of the bundle's.
func TestVerifyAgainstTheLock(t *testing.T) {
	bundle := fakeBundle(t)
	exe := Executable(bundle, "table")
	tamper(t, exe) // as signing does: the bundle's pin no longer matches
	Kits = []string{"table"}
	defer func() { Kits = []string{"table", "note"} }()
	lock, err := WriteLock(bundle)
	if err != nil {
		t.Fatal(err)
	}
	if len(lock.Kits) != 1 || lock.Kits[0].ID != "kit.table" || lock.Kits[0].Version != "1.2.3" || !strings.HasPrefix(lock.Kits[0].Executable, "bin/") {
		t.Fatalf("lock %+v", lock)
	}
	if err := Verify(bundle, "table"); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(exe, []byte("kit executable"), 0o755)
	os.Chtimes(exe, time.Now().Add(2*time.Minute), time.Now().Add(2*time.Minute))
	if err := Verify(bundle, "table"); err == nil {
		t.Error("the lock doesn't take the place of SHA256SUMS")
	}
}
