// SPDX-License-Identifier: AGPL-3.0-or-later

package app

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"time"

	"github.com/sitemoment/sitemoment-desktop/internal/outreach/service"
)

// The MCP bridge: `outreachdex mcp`, started by the Agent's CLI, forwards each tools/list and
// tools/call to the running app over a local socket, so every tool runs in the app that owns the
// workspace (and its open editors). Each terminal gets a token of its own that stands for its
// workspace and session: the bridge takes both from the token, never from the request, and the
// token ends with the terminal.

// MCPRequest is what the bridge forwards. Over the bridge, Workspace and Session are the
// token's.
type MCPRequest struct {
	Method    string          `json:"method"`
	Params    json.RawMessage `json:"params"`
	Workspace string          `json:"workspace"`
	Session   string          `json:"session"`
}

// maxBridgeRequest bounds one request line, read before the token is checked.
const maxBridgeRequest = 16 << 20

type mcpBridge struct {
	endpoint string
	listener net.Listener
	grants   map[string]bridgeGrant // token → what it stands for
}

type bridgeGrant struct{ root, session string }

// StartMCP listens for the bridge on a local port until ctx ends or the app closes.
func (a *App) StartMCP(ctx context.Context) error {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	a.mu.Lock()
	a.bridge = &mcpBridge{endpoint: l.Addr().String(), listener: l, grants: map[string]bridgeGrant{}}
	a.mu.Unlock()
	go func() {
		select {
		case <-ctx.Done():
		case <-a.ctx.Done():
		}
		l.Close()
	}()
	if err := a.openExternal(); err != nil {
		fmt.Fprintf(a.stderr(), "outreach: the MCP connection file: %v\n", err)
	}
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go a.serveBridge(ctx, conn)
		}
	}()
	return nil
}

// MCPGrant mints a bridge token for one Agent session in the workspace at root, and answers the
// bridge's address with it ("" before StartMCP). revoke ends the token.
func (a *App) MCPGrant(root, session string) (endpoint, token string, revoke func()) {
	secret := make([]byte, 32)
	rand.Read(secret)
	token = hex.EncodeToString(secret)
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.bridge == nil {
		return "", "", func() {}
	}
	if a.bridge.grants == nil {
		a.bridge.grants = map[string]bridgeGrant{}
	}
	bridge := a.bridge
	bridge.grants[token] = bridgeGrant{root: root, session: session}
	return bridge.endpoint, token, func() {
		a.mu.Lock()
		delete(bridge.grants, token)
		a.mu.Unlock()
	}
}

// grant answers what token stands for.
func (a *App) grant(token string) (bridgeGrant, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.bridge == nil {
		return bridgeGrant{}, false
	}
	for t, g := range a.bridge.grants {
		if subtle.ConstantTimeCompare([]byte(token), []byte(t)) == 1 {
			return g, true
		}
	}
	return bridgeGrant{}, false
}

func (a *App) serveBridge(ctx context.Context, conn net.Conn) {
	defer conn.Close()
	ctx, done, ok := a.begin(ctx)
	if !ok {
		return
	}
	defer done()
	conn.SetReadDeadline(time.Now().Add(30 * time.Second))
	line, err := bufio.NewReader(io.LimitReader(conn, maxBridgeRequest)).ReadBytes('\n')
	if err != nil {
		return
	}
	conn.SetReadDeadline(time.Time{})
	var frame struct {
		Token   string     `json:"token"`
		Request MCPRequest `json:"request"`
	}
	answer := map[string]any{}
	var g bridgeGrant
	if json.Unmarshal(line, &frame) == nil && frame.Token != "" {
		g, ok = a.grant(frame.Token)
	} else {
		ok = false
	}
	if !ok {
		answer["error"] = "The MCP session token doesn't match this SiteMoment. Open SiteMoment and run `sitemoment-desktop outreach mcp` again."
	} else {
		if g.root == "" { // an external client's grant: the managed workspace
			g.root = a.managedRoot()
		}
		frame.Request.Workspace, frame.Request.Session = g.root, g.session
		if result, err := a.MCP(ctx, frame.Request); err != nil {
			answer["error"] = err.Error()
		} else {
			answer["result"] = result
		}
	}
	b, _ := json.Marshal(answer)
	conn.Write(append(b, '\n'))
}

// MCP answers tools/list and tools/call for a workspace open in this app.
func (a *App) MCP(ctx context.Context, req MCPRequest) (any, error) {
	ws, err := a.Workspace(req.Workspace)
	if err != nil {
		return nil, errors.New("外联的工作区还没有打开（SiteMoment 刚启动或外联不可用），稍后再试。")
	}
	switch req.Method {
	case "tools/list":
		tools := service.WorkspaceTools()
		kit, err := service.KitTools(a.Bundle)
		if err != nil {
			return nil, err
		}
		return map[string]any{"tools": append(tools, kit...)}, nil
	case "tools/call":
	default:
		return nil, errors.New("Unsupported method")
	}
	var params struct {
		Name      string         `json:"name"`
		Arguments map[string]any `json:"arguments"`
	}
	if err := json.Unmarshal(req.Params, &params); err != nil || params.Name == "" {
		return nil, errors.New("tool name required")
	}
	if params.Arguments == nil {
		params.Arguments = map[string]any{}
	}
	root := ws.Workspace.Root
	a.mu.Lock()
	uiContext := a.context[root]
	a.mu.Unlock()
	result, err := ws.CallTool(ctx, service.AgentCall{Session: req.Session, Name: params.Name, Args: service.Args(params.Arguments), Context: uiContext,
		Open: func(kind, target string) {
			a.Emit("agent-open", map[string]any{"root": root, "session": req.Session, "kind": kind, "target": target})
		}})
	// Every call, refusals too, shows in the Agent panel's activity for its session.
	if entry := ws.RecordActivity(req.Session, params.Name, service.Args(params.Arguments), result, err); entry != nil {
		entry["root"] = root
		a.Emit("agent-activity", entry)
	}
	if err != nil {
		return nil, err
	}
	if service.IsWriting(params.Name) {
		a.Emit("workspace-changed", map[string]any{"root": root})
	}
	text, _ := json.Marshal(result)
	structured := any(map[string]any{"result": result})
	var object map[string]any
	if json.Unmarshal(text, &object) == nil && object != nil {
		structured = object
	}
	return map[string]any{"content": []map[string]any{{"type": "text", "text": string(text)}}, "structuredContent": structured}, nil
}
