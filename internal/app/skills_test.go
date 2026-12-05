// SPDX-License-Identifier: AGPL-3.0-or-later
package app

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/sitemoment/sitemoment-desktop/internal/skills"
)

func TestSkillServiceEnableSyncAndList(t *testing.T) {
	st, siteID := openTestSEOAPIStore(t)
	tmp := t.TempDir()
	targets := &skills.AgentTargets{
		Codex:       filepath.Join(tmp, "codex"),
		Claude:      filepath.Join(tmp, "claude"),
		Antigravity: filepath.Join(tmp, "agy"),
	}
	svc := &SkillService{
		Store:   st,
		DataDir: filepath.Join(tmp, "data"),
		Targets: targets,
	}
	ctx := context.Background()

	list, err := svc.List(ctx, siteID)
	if err != nil || len(list) != 1 {
		t.Fatalf("List failed: len=%d err=%v", len(list), err)
	}
	if list[0].Enabled || list[0].InstalledClaude {
		t.Fatalf("expected disabled & uninstalled initially: %+v", list[0])
	}

	// Enable auto-syncs to Claude, Codex, and Antigravity.
	list, err = svc.SetEnabled(ctx, "seo-static-audit", true, siteID)
	if err != nil {
		t.Fatalf("SetEnabled(true) failed: %v", err)
	}
	if !list[0].Enabled || !list[0].InstalledClaude || !list[0].InstalledCodex || !list[0].InstalledAntigravity {
		t.Fatalf("expected enabled and synced to all agents: %+v", list[0])
	}

	// Remove from Claude specifically.
	list, err = svc.SyncToAgent(ctx, "seo-static-audit", "claude", false, siteID)
	if err != nil || list[0].InstalledClaude || !list[0].InstalledCodex {
		t.Fatalf("expected claude removed and codex kept: %+v (err=%v)", list[0], err)
	}
}
