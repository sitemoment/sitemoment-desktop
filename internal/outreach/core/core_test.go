// SPDX-License-Identifier: AGPL-3.0-or-later

package core

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTemplatesParse(t *testing.T) {
	for _, tpl := range Templates {
		c, err := TemplateConfig(tpl.ID)
		if err != nil {
			t.Fatalf("%s: %v", tpl.ID, err)
		}
		if c.InitialStage() == "" || c.First(RoleWaiting) == "" || c.First(RoleActive) == "" {
			t.Fatalf("%s: stages %+v", tpl.ID, c.Stages)
		}
	}
	if _, err := ParseConfig([]byte("version = 1\nstages = [{ label = \"A\", role = \"open\" }]\n")); err == nil {
		t.Fatal("a configuration without waiting and active stages was accepted")
	}
}

func TestCreateWorkspace(t *testing.T) {
	ws, err := CreateWorkspace(filepath.Join(t.TempDir(), "ws"), "user-relationships")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range append(folders, ConfigFile, "playbooks/product-users.md", "playbooks/outreach.md") {
		if _, err := os.Stat(filepath.Join(ws.Root, f)); err != nil {
			t.Errorf("missing %s", f)
		}
	}
	playbooks, err := ws.Playbooks()
	if err != nil || len(playbooks) == 0 {
		t.Fatalf("playbooks %v, %v", playbooks, err)
	}
	if _, err := OpenWorkspace(ws.Root); err != nil {
		t.Fatal(err)
	}
}

func TestPaths(t *testing.T) {
	ws := &Workspace{Root: t.TempDir()}
	for _, rel := range []string{"", "../x.md", "/etc/passwd", "a/../b.md", ".hidden.md", "people/.git/x", `a\b.md`} {
		if _, err := ws.File(rel); err == nil {
			t.Errorf("%q was accepted", rel)
		}
	}
	os.Symlink(os.TempDir(), filepath.Join(ws.Root, "link"))
	if _, err := ws.File("link/x.md"); err == nil {
		t.Error("a path through a symbolic link was accepted")
	}
}

// The editors' storage: create once, replace only at the expected version.
func TestWriteVersions(t *testing.T) {
	ws := &Workspace{Root: t.TempDir()}
	v1, err := ws.Write("people/ada.md", []byte("# Ada\n"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ws.Write("people/ada.md", []byte("again"), nil); !errors.Is(err, ErrConflict) {
		t.Fatalf("a second create: %v", err)
	}
	v2, err := ws.Write("people/ada.md", []byte("# Ada\n\nMore.\n"), &v1)
	if err != nil || v2 == v1 {
		t.Fatalf("replace: %q, %v", v2, err)
	}
	if _, err := ws.Write("people/ada.md", []byte("stale"), &v1); !errors.Is(err, ErrConflict) {
		t.Fatalf("a stale replace: %v", err)
	}
	if b, v, _ := ws.Read("people/ada.md"); string(b) != "# Ada\n\nMore.\n" || v != v2 {
		t.Fatalf("read %q at %q", b, v)
	}
	if _, err := ws.Write("notes.txt", []byte("x"), nil); err == nil {
		t.Fatal("a non-document file was written")
	}
	if left, _ := filepath.Glob(filepath.Join(ws.Root, "people", ".write-*")); len(left) > 0 {
		t.Fatalf("temporary files left behind: %v", left)
	}
}

// A 0.1.x workspace (globalcontact.toml) opens: its configuration is copied, the original kept.
func TestOpenAdoptsLegacyConfig(t *testing.T) {
	ws, err := CreateWorkspace(filepath.Join(t.TempDir(), "ws"), "blank")
	if err != nil {
		t.Fatal(err)
	}
	config, _ := os.ReadFile(filepath.Join(ws.Root, ConfigFile))
	os.Remove(filepath.Join(ws.Root, ConfigFile))
	os.WriteFile(filepath.Join(ws.Root, LegacyConfigFile), config, 0o644)
	if _, err := OpenWorkspace(ws.Root); err != nil {
		t.Fatal(err)
	}
	adopted, err := os.ReadFile(filepath.Join(ws.Root, ConfigFile))
	if err != nil || string(adopted) != string(config) {
		t.Errorf("adopted %q, %v", adopted, err)
	}
	if _, err := os.Stat(filepath.Join(ws.Root, LegacyConfigFile)); err != nil {
		t.Error("the 0.1.x configuration is gone")
	}

	broken := t.TempDir()
	os.WriteFile(filepath.Join(broken, LegacyConfigFile), []byte("stages = 1"), 0o644)
	if _, err := OpenWorkspace(broken); err == nil || !strings.Contains(err.Error(), LegacyConfigFile) {
		t.Errorf("a broken 0.1.x configuration: %v", err)
	}
	if _, err := os.Stat(filepath.Join(broken, ConfigFile)); err == nil {
		t.Error("a broken configuration was adopted")
	}
}
