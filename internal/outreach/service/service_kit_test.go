// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build kit

package service

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/sitemoment/sitemoment-desktop/internal/outreach/core"
	"github.com/sitemoment/sitemoment-desktop/internal/outreach/kitpool"
)

func bundle(t *testing.T) string {
	if dir := os.Getenv("KITION_SDK_BUNDLE"); dir != "" {
		return dir
	}
	abs, _ := filepath.Abs(filepath.Join("..", "..", "..", "third_party", "kition"))
	return abs
}

// A new workspace from every template: the contacts workbook built through kit.table, then
// listed and reconciled like the app does on open.
func TestCreateWorkspaces(t *testing.T) {
	for _, tpl := range core.Templates {
		t.Run(tpl.ID, func(t *testing.T) {
			ctx := context.Background()
			ws, err := core.CreateWorkspace(filepath.Join(t.TempDir(), "ws"), tpl.ID)
			if err != nil {
				t.Fatal(err)
			}
			pool := kitpool.New(ws.Root, bundle(t), core.Version)
			defer pool.Close()
			config, _ := ws.LoadConfig()
			if err := CreateContacts(ctx, pool, config); err != nil {
				t.Fatal(err)
			}
			s := &Service{Workspace: ws, Docs: NewDocs(pool, func(string, any) {})}
			for _, name := range []string{"contacts", "channels", "identities", "interactions"} {
				table, err := s.Table(ctx, name)
				if err != nil {
					t.Fatal(err)
				}
				for _, f := range table.Fields {
					t.Logf("%s.%s: %s", name, f.Title, f.Type)
				}
			}
			if _, err := s.Table(ctx, "table"); err == nil {
				t.Error("the sample table of a new document is still there")
			}
			if err := s.WriteRows(ctx, "contacts", []Row{{Values: map[string]any{"Name": "Ada Lovelace", "Email": "ada@example.com"}}}, "system:test"); err != nil {
				t.Fatal(err)
			}
			rows, err := s.ReconcileContacts(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if len(rows) != 1 || rows[0].Text("Slug") != "ada-lovelace" || rows[0].Text("Stage") != config.InitialStage() {
				t.Fatalf("rows %+v", rows)
			}
			again, _ := s.Rows(ctx, "contacts")
			if again[0].Text("Slug") != "ada-lovelace" {
				t.Fatalf("the slug wasn't saved: %+v", again)
			}
		})
	}
}
