// SPDX-License-Identifier: AGPL-3.0-or-later

// Package gcsptest runs the reference GCSP/1 mock source (gcsp-mock.mjs beside this file) for tests.
package gcsptest

import (
	"fmt"
	"net"
	"net/http"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// Mock serves the mock source with token on a free local port until the test ends, and answers
// its base URL. args are more of the script's options (--page-size 7, --broken-cursor, …). The
// test is skipped without node.
func Mock(t *testing.T, token string, args ...string) string {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for the GCSP mock")
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	_, file, _, _ := runtime.Caller(0)
	script := filepath.Join(filepath.Dir(file), "gcsp-mock.mjs")
	cmd := exec.Command(node, append([]string{script, "--port", fmt.Sprint(port), "--token", token}, args...)...)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	base := fmt.Sprintf("http://127.0.0.1:%d", port)
	for i := 0; ; i++ {
		if resp, err := http.Get(base + "/manifest"); err == nil {
			resp.Body.Close()
			return base
		}
		if i > 100 {
			t.Fatal("the GCSP mock didn't start")
		}
		time.Sleep(50 * time.Millisecond)
	}
}
