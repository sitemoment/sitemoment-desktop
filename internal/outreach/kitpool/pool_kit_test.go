// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build kit

package kitpool

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sitemoment/sitemoment-desktop/internal/outreach/khp"
)

func testBundle() string {
	if dir := os.Getenv("KITION_SDK_BUNDLE"); dir != "" {
		return dir
	}
	abs, _ := filepath.Abs(filepath.Join("..", "..", "..", "third_party", "kition"))
	return abs
}

// A kit keeps at most MaxOpen documents open, closing the least recently used; a kit that
// doesn't answer in time is stopped, and the next request starts a new one.
func TestPoolBoundsOpenDocumentsAndHungKits(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	for i := range MaxOpen + 6 {
		os.WriteFile(filepath.Join(root, fmt.Sprintf("n%d.md", i)), fmt.Appendf(nil, "# Note %d\n", i), 0o644)
	}
	pool := New(root, testBundle(), khp.Version)
	defer pool.Close()
	read := func(rel string) string {
		t.Helper()
		out, err := pool.Run(ctx, rel, []Step{{Command: "text.read"}}, "system:test")
		if err != nil {
			t.Fatal(err)
		}
		return string(out[0])
	}
	for i := range MaxOpen + 6 {
		read(fmt.Sprintf("n%d.md", i))
	}
	pool.mu.Lock()
	k := pool.kits["note"]
	pool.mu.Unlock()
	if n := len(k.docs); n != MaxOpen || k.docs["n0.md"] != nil || k.docs[fmt.Sprintf("n%d.md", MaxOpen+5)] == nil {
		t.Errorf("%d documents open", n)
	}
	if text := read("n0.md"); !strings.Contains(text, "Note 0") {
		t.Errorf("reopened %s", text)
	}

	saved := CallTimeout
	CallTimeout = 0
	_, err := pool.Run(ctx, "n1.md", []Step{{Command: "text.read"}}, "system:test")
	CallTimeout = saved
	if err == nil || !strings.Contains(err.Error(), "was restarted") {
		t.Errorf("a call past its time: %v", err)
	}
	select {
	case <-k.Done():
	default:
		t.Error("the kit that didn't answer is still running")
	}
	if text := read("n1.md"); !strings.Contains(text, "Note 1") {
		t.Errorf("after the restart %s", text)
	}
}
