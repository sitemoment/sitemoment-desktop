// SPDX-License-Identifier: AGPL-3.0-or-later

package app

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
)

// An MCP client of the person's own (Claude Code in their terminal) reaches the managed
// workspace through the bridge: while the app runs, ConnectFile holds the bridge's address and a
// token for it (readable by the person only, new every launch, removed when the app closes).
// `sitemoment-desktop outreach mcp` reads it (internal/outreach/cli).

// ConnectFile is where the running app leaves the bridge's address and token, in its data folder.
const ConnectFile = "mcp.json"

// Connect is the content of ConnectFile.
type Connect struct {
	Endpoint string `json:"endpoint"`
	Token    string `json:"token"`
}

// externalSession names what external clients do in the app's activity log.
const externalSession = "external"

// openExternal grants the managed workspace to external clients and writes ConnectFile. It does
// nothing without a managed workspace or before StartMCP.
func (a *App) openExternal() error {
	if a.Managed == "" {
		return nil
	}
	secret := make([]byte, 32)
	rand.Read(secret)
	token := hex.EncodeToString(secret)
	a.mu.Lock()
	if a.bridge == nil {
		a.mu.Unlock()
		return nil
	}
	// The root is resolved per request (managedRoot): the workspace may not exist yet.
	a.bridge.grants[token] = bridgeGrant{root: "", session: externalSession}
	endpoint := a.bridge.endpoint
	a.mu.Unlock()
	b, _ := json.Marshal(Connect{Endpoint: endpoint, Token: token})
	path := filepath.Join(a.Data, ConnectFile)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// closeExternal removes ConnectFile.
func (a *App) closeExternal() { os.Remove(filepath.Join(a.Data, ConnectFile)) }

// managedRoot is the managed workspace's root as workspaces are keyed ("" without one).
func (a *App) managedRoot() string {
	if a.Managed == "" {
		return ""
	}
	root, err := filepath.EvalSymlinks(a.Managed)
	if err != nil {
		return ""
	}
	return root
}
