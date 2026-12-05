// SPDX-License-Identifier: AGPL-3.0-or-later
package app

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/sitemoment/sitemoment-desktop/internal/cliagent"
	"github.com/sitemoment/sitemoment-desktop/internal/store"
)

func TestCLIAgentServiceDefaultsToSiteMomentWorkspace(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("PTY test runs on unix")
	}
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "sitemoment.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	site, err := st.AddSite(ctx, "thumbnailsnap.com", 1)
	if err != nil {
		t.Fatal(err)
	}

	mgr := cliagent.NewManager(nil)
	defer mgr.Shutdown()
	svc := &CLIAgentService{Store: st, Manager: mgr, DataDir: dir}

	// Unbound site should open in <DataDir>/workspaces/thumbnailsnap.com with .sitemoment marker, NOT $HOME.
	sess, err := svc.Start(ctx, StartCLIAgentRequest{SiteID: site.ID, Agent: "shell"})
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	wantDir := filepath.Join(dir, "sites", "thumbnailsnap.com")
	if sess.Cwd != wantDir {
		t.Fatalf("cwd = %q, want %q", sess.Cwd, wantDir)
	}
	marker, err := os.ReadFile(filepath.Join(wantDir, ".sitemoment"))
	if err != nil {
		t.Fatalf("missing .sitemoment marker: %v", err)
	}
	if strings.TrimSpace(string(marker)) != "thumbnailsnap.com" {
		t.Fatalf(".sitemoment = %q", string(marker))
	}
	_ = svc.Stop(ctx, sess.ID)

	// Once a repoPath is bound, it should switch to the site's repoPath.
	repo := t.TempDir()
	if err := st.SetRepoPath(ctx, site.ID, repo); err != nil {
		t.Fatal(err)
	}
	sess2, err := svc.Start(ctx, StartCLIAgentRequest{SiteID: site.ID, Agent: "shell"})
	if err != nil {
		t.Fatalf("Start with repo failed: %v", err)
	}
	if sess2.Cwd != repo {
		t.Fatalf("cwd with repo = %q, want %q", sess2.Cwd, repo)
	}
	_ = svc.Stop(ctx, sess2.ID)
}
