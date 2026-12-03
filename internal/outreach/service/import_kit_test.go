// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build kit

package service

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestImport(t *testing.T) {
	s := newService(t, "expert-outreach")
	ctx := context.Background()
	call(t, s, "contact.create", Args{"Name": "Existing Person", "Email": "existing@example.com"})
	dir := t.TempDir()

	// Columns named after channels become channels, not contact fields.
	csv := filepath.Join(dir, "people.csv")
	os.WriteFile(csv, []byte("\xEF\xBB\xBFName,WhatsApp,TikTok,Messenger,LinkedIn,Email,Stage,Language,Unknown\n"+
		"Imported Person,+44 20 0000 0000,@tt,fb.me/ip,linkedin.com/in/ip,ip@example.com,No such stage,zh-CN,x\n"+
		"Renamed,,,,,EXISTING@example.com,,,\n"+
		",,,,,,,,\n"+
		",,,,,nobody@example.com,,,\n"), 0o644)
	preview := call(t, s, "import.preview", Args{"path": csv}).(map[string]any)
	mapping := preview["mapping"].([]any)
	if !slices.Equal(mapping, []any{"Name", "WhatsApp", "TikTok", "Facebook", "LinkedIn", "Email", "Stage", "Language", nil}) || preview["total"] != 3 {
		t.Fatalf("preview %+v", preview)
	}
	result := call(t, s, "import.run", Args{"path": csv, "mapping": mapping}).(map[string]any)
	if result["created"] != 1 || result["updated"] != 1 || len(result["ignored"].([]string)) != 2 {
		t.Errorf("result %+v", result)
	}
	imported, err := s.Contact(ctx, "imported-person")
	if err != nil || imported.Text("Language") != "Chinese" || imported.Text("Stage") != "To research" {
		t.Fatalf("imported %+v, %v", imported.Values, err)
	}
	var kinds []string
	for _, c := range call(t, s, "contact.get", Args{"slug": "imported-person"}).(map[string]any)["channels"].([]Row) {
		kinds = append(kinds, c.Text("Kind"))
		if c.Text("Source") != "Import: people.csv" {
			t.Errorf("channel source %q", c.Text("Source"))
		}
	}
	slices.Sort(kinds)
	if !slices.Equal(kinds, []string{"email", "facebook", "linkedin", "tiktok", "whatsapp"}) {
		t.Errorf("channels %v", kinds)
	}
	// Matched by email (any case): the existing contact took the new name.
	if renamed, _ := s.Contact(ctx, "existing-person"); renamed.Text("Name") != "Renamed" {
		t.Errorf("matched contact %+v", renamed.Values)
	}

	// A TSV with Chinese headers; a second run updates by name instead of duplicating.
	tsv := filepath.Join(dir, "名单.tsv")
	os.WriteFile(tsv, []byte("姓名\t公司\t备注\n张三\t某大学\t第一次\n"), 0o644)
	preview = call(t, s, "import.preview", Args{"path": tsv}).(map[string]any)
	if !slices.Equal(preview["mapping"].([]any), []any{"Name", "Affiliation", "Notes"}) {
		t.Fatalf("tsv mapping %v", preview["mapping"])
	}
	call(t, s, "import.run", Args{"path": tsv, "mapping": preview["mapping"]})
	if again := call(t, s, "import.run", Args{"path": tsv, "mapping": preview["mapping"]}).(map[string]any); again["created"] != 0 || again["updated"] != 1 {
		t.Errorf("second run %+v", again)
	}
	if rows, _ := s.Rows(ctx, "contacts"); !slices.ContainsFunc(rows, func(r Row) bool { return r.Text("Name") == "张三" && r.Text("Affiliation") == "某大学" }) {
		t.Error("张三 not imported")
	}

	if e := callErr(t, s, "import.run", Args{"path": tsv, "mapping": []any{"Notes", "Affiliation", nil}}); !strings.Contains(e, "Name") {
		t.Errorf("no Name column: %s", e)
	}
	callErr(t, s, "import.run", Args{"path": tsv, "mapping": []any{"Name"}})
	callErr(t, s, "import.run", Args{"path": tsv, "mapping": []any{"Name", "Slug", nil}})
	latin1 := filepath.Join(dir, "latin1.csv")
	os.WriteFile(latin1, []byte("Name\nJos\xe9\n"), 0o644)
	if e := callErr(t, s, "import.preview", Args{"path": latin1}); !strings.Contains(e, "UTF-8") {
		t.Errorf("latin-1: %s", e)
	}
}
