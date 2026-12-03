// SPDX-License-Identifier: AGPL-3.0-or-later

package app

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A client of the person's own reaches the managed workspace with the connect file's token; the
// file is gone once the app closes.
func TestExternalClientConnects(t *testing.T) {
	data := t.TempDir()
	a, err := New(data, "", func(string, any) {})
	if err != nil {
		t.Fatal(err)
	}
	a.Managed = filepath.Join(data, "workspace")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := a.StartMCP(ctx); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(data, ConnectFile))
	if err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(filepath.Join(data, ConnectFile)); info.Mode().Perm() != 0o600 {
		t.Errorf("connect file mode %v", info.Mode().Perm())
	}
	var c Connect
	json.Unmarshal(b, &c)
	ask := func(token string) map[string]any {
		conn, err := net.Dial("tcp", c.Endpoint)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		req, _ := json.Marshal(map[string]any{"token": token, "request": map[string]any{"method": "tools/list"}})
		conn.Write(append(req, '\n'))
		line, _ := bufio.NewReader(conn).ReadBytes('\n')
		var answer map[string]any
		json.Unmarshal(line, &answer)
		return answer
	}
	// The token is accepted; the managed workspace isn't open yet.
	if got := ask(c.Token); !strings.Contains(got["error"].(string), "工作区还没有打开") {
		t.Errorf("with the token: %v", got)
	}
	if got := ask("wrong"); !strings.Contains(got["error"].(string), "doesn't match") {
		t.Errorf("a wrong token: %v", got)
	}
	a.Close()
	if _, err := os.Stat(filepath.Join(data, ConnectFile)); !os.IsNotExist(err) {
		t.Errorf("connect file after Close: %v", err)
	}
}
