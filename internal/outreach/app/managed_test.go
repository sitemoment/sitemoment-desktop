// SPDX-License-Identifier: AGPL-3.0-or-later

package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sitemoment/sitemoment-desktop/internal/outreach/core"
	"github.com/sitemoment/sitemoment-desktop/internal/outreach/store"
)

func oldWorkspace(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "OutreachDex")
	for rel, text := range map[string]string{core.ContactsFile: "table", "people/ada.md": "# Ada", ".outreachdex.lock": "", ".DS_Store": "x"} {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, rel)), 0o755)
		if err := os.WriteFile(filepath.Join(dir, rel), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	dir, _ = filepath.EvalSymlinks(dir)
	return dir
}

func TestMoveIn(t *testing.T) {
	ctx := context.Background()
	a, err := New(t.TempDir(), "", func(string, any) {})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	old := oldWorkspace(t)
	a.DB.SetSetting("last_workspace", old)
	a.DB.SetSetting("source-language:"+old+":shop", "Chinese")
	a.DB.Exec(`INSERT INTO outreach_sources(id, workspace, source_key, name, base_url, header, secret, manifest, created_at) VALUES('s1', ?, 'shop', 'Shop', 'x', '', '', '{}', 1)`, old)
	a.DB.Exec("INSERT INTO `outreach_workflows`(id, user_id) VALUES('w1', ?)", store.WorkspaceUserID(old))

	managed := filepath.Join(t.TempDir(), "outreach", "workspace")
	from, err := a.MoveIn(ctx, managed, nil)
	if err != nil || from != old {
		t.Fatalf("MoveIn = %q, %v", from, err)
	}
	to, _ := filepath.EvalSymlinks(managed)
	if b, err := os.ReadFile(filepath.Join(managed, "people/ada.md")); err != nil || string(b) != "# Ada" {
		t.Fatalf("copied note %q, %v", b, err)
	}
	for _, skipped := range []string{".outreachdex.lock", ".DS_Store"} {
		if _, err := os.Stat(filepath.Join(managed, skipped)); err == nil {
			t.Errorf("%s was copied", skipped)
		}
	}
	if _, err := os.Stat(filepath.Join(old, movedNote)); err != nil {
		t.Errorf("no note in the old folder: %v", err)
	}
	if _, err := os.Stat(filepath.Join(old, "people/ada.md")); err != nil {
		t.Errorf("the old folder lost its files: %v", err)
	}
	var workspace, last, language string
	var user int64
	a.DB.QueryRow(`SELECT workspace FROM outreach_sources WHERE id = 's1'`).Scan(&workspace)
	a.DB.QueryRow("SELECT user_id FROM `outreach_workflows` WHERE id = 'w1'").Scan(&user)
	a.DB.Setting("last_workspace", &last)
	a.DB.Setting("source-language:"+to+":shop", &language)
	if workspace != to || user != store.WorkspaceUserID(to) || last != to || language != "Chinese" {
		t.Fatalf("database: source %q, mail user %d, last %q, language %q", workspace, user, last, language)
	}
	// Once moved, nothing more happens.
	if from, err := a.MoveIn(ctx, managed, []string{old}); err != nil || from != "" {
		t.Fatalf("second MoveIn = %q, %v", from, err)
	}
}

func TestMoveInWaitsForTheOldApp(t *testing.T) {
	a, err := New(t.TempDir(), "", func(string, any) {})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	old := oldWorkspace(t)
	held, _ := os.OpenFile(filepath.Join(old, ".outreachdex.lock"), os.O_RDWR, 0)
	defer held.Close()
	if err := lockFile(held); err != nil {
		t.Fatal(err)
	}
	managed := filepath.Join(t.TempDir(), "workspace")
	if _, err := a.MoveIn(context.Background(), managed, []string{old}); err == nil || !strings.Contains(err.Error(), "OutreachDex") {
		t.Fatalf("MoveIn while the old app has it open: %v", err)
	}
	if _, err := os.Stat(managed); err == nil {
		t.Error("a half move was left behind")
	}
}
