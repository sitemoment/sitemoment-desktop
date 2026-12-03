// SPDX-License-Identifier: AGPL-3.0-or-later

package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/sitemoment/sitemoment-desktop/internal/outreach/core"
	"github.com/sitemoment/sitemoment-desktop/internal/outreach/service"
)

// SiteMoment's side of outreach: its sites' product users join the open workspace as sources
// (service.EnsureSiteSource), synced when SiteMoment has synced the site's product data.

// OpenLast opens the managed workspace (made the first time), or without one the workspace the
// page had open last, so the sites' users and the mailboxes sync while the app runs, whether or
// not the page shows 外联.
func (a *App) OpenLast(ctx context.Context) error {
	if a.Managed != "" {
		_, err := a.OpenManaged(ctx)
		return err
	}
	var last string
	if err := a.DB.Setting("last_workspace", &last); err != nil || last == "" {
		return err
	}
	if _, err := os.Stat(filepath.Join(last, core.ContactsFile)); err != nil {
		return nil
	}
	_, err := a.Open(ctx, last, false, "")
	return err
}

// SyncSite connects site as a source of every open workspace (once) and syncs its people and
// events; the page hears workspace-changed.
func (a *App) SyncSite(ctx context.Context, site service.SiteSource) error {
	ctx, done, ok := a.begin(ctx)
	if !ok {
		return errClosing
	}
	defer done()
	a.mu.Lock()
	open := make([]*Workspace, 0, len(a.workspaces))
	for _, ws := range a.workspaces {
		open = append(open, ws)
	}
	a.mu.Unlock()
	var errs []error
	for _, ws := range open {
		id, err := ws.EnsureSiteSource(ctx, site)
		if err == nil {
			_, err = ws.SyncSource(ctx, id)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", site.Host, err))
		}
		a.Emit("workspace-changed", map[string]any{"root": ws.Workspace.Root})
	}
	return errors.Join(errs...)
}

// Projects are the projects of the workspace the page had open last (opened now if it isn't),
// for SiteMoment's site settings, where a site takes other projects besides its own.
func (a *App) Projects(ctx context.Context) ([]string, error) {
	var last string
	if err := a.DB.Setting("last_workspace", &last); err != nil {
		return nil, err
	}
	if last == "" {
		return []string{}, nil
	}
	ws, err := a.Workspace(last)
	if err != nil {
		if err := a.OpenLast(ctx); err != nil {
			return nil, err
		}
		if ws, err = a.Workspace(last); err != nil {
			return []string{}, nil
		}
	}
	return ws.Projects(ctx)
}
