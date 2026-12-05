// SPDX-License-Identifier: AGPL-3.0-or-later
package smcli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sitemoment/sitemoment-desktop/internal/store"
)

func TestSMCLISitesBriefQueueOutreachAndAutoDetect(t *testing.T) {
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
	s1, err := st.AddSite(ctx, "kition.ai", 1)
	if err != nil {
		t.Fatal(err)
	}
	s2, err := st.AddSite(ctx, "heartie.net", 2)
	if err != nil {
		t.Fatal(err)
	}
	_ = s2

	// Create site workspace directory with .sitemoment marker and outreach subfolder.
	siteDir := filepath.Join(dir, "sites", "kition.ai")
	outreachDir := filepath.Join(siteDir, "outreach", "people")
	if err := os.MkdirAll(outreachDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(siteDir, ".sitemoment"), []byte("kition.ai\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outreachDir, "alice.md"), []byte("# Alice\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. sm sites
	var buf bytes.Buffer
	if err := RunWithStore(ctx, st, dir, dir, []string{"sites"}, &buf); err != nil {
		t.Fatalf("sm sites failed: %v", err)
	}
	if !strings.Contains(buf.String(), "kition.ai") || !strings.Contains(buf.String(), "heartie.net") {
		t.Fatalf("sm sites output missing hosts: %s", buf.String())
	}

	// 2. Auto-detect site from nested outreach subfolder via parent .sitemoment
	buf.Reset()
	if err := RunWithStore(ctx, st, dir, outreachDir, []string{"brief", "--days", "28"}, &buf); err != nil {
		t.Fatalf("sm brief auto-detect failed: %v", err)
	}
	if !strings.Contains(buf.String(), "# kition.ai (28d)") {
		t.Fatalf("unexpected brief output: %s", buf.String())
	}

	// 3. sm outreach reports exact isolated dir and counts
	buf.Reset()
	if err := RunWithStore(ctx, st, dir, siteDir, []string{"outreach", "--json"}, &buf); err != nil {
		t.Fatalf("sm outreach --json failed: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(buf.Bytes(), &out); err != nil {
		t.Fatalf("invalid json: %v (%s)", err, buf.String())
	}
	if out["site"] != "kition.ai" || out["people"] != float64(1) {
		t.Fatalf("unexpected outreach json: %+v", out)
	}

	// 4. sitemoment queue --all works across matrix
	buf.Reset()
	if err := RunWithStore(ctx, st, dir, dir, []string{"queue", "--all"}, &buf); err != nil {
		t.Fatalf("sitemoment queue --all failed: %v", err)
	}
	if !strings.Contains(buf.String(), "# Matrix Queue") {
		t.Fatalf("unexpected queue output: %s", buf.String())
	}

	// 5. sitemoment mxdp spec prints protocol details & connect command
	buf.Reset()
	if err := RunWithStore(ctx, st, dir, dir, []string{"mxdp", "spec"}, &buf); err != nil {
		t.Fatalf("sitemoment mxdp spec failed: %v", err)
	}
	specText := buf.String()
	for _, want := range []string{"mxdp/1", "/mxdp/v1/manifest", "people", "ops", "sitemoment mxdp connect"} {
		if !strings.Contains(specText, want) {
			t.Fatalf("mxdp spec missing %q:\n%s", want, specText)
		}
	}

	// 6. sitemoment mxdp status reports unbound site cleanly
	buf.Reset()
	if err := RunWithStore(ctx, st, dir, siteDir, []string{"mxdp", "status", "--json"}, &buf); err != nil {
		t.Fatalf("sitemoment mxdp status failed: %v", err)
	}
	var mxdpOut map[string]any
	if err := json.Unmarshal(buf.Bytes(), &mxdpOut); err != nil {
		t.Fatalf("invalid mxdp status json: %v (%s)", err, buf.String())
	}
	if mxdpOut["site"] != "kition.ai" || mxdpOut["bound"] != false {
		t.Fatalf("unexpected mxdp status json: %+v", mxdpOut)
	}

	// 7. sitemoment help documents seo / kw / serp / trends commands
	buf.Reset()
	if err := RunWithStore(ctx, st, dir, dir, []string{"help"}, &buf); err != nil {
		t.Fatalf("sitemoment help failed: %v", err)
	}
	for _, want := range []string{"sitemoment seo balance", "sitemoment kw suggest", "sitemoment kw lookup", "sitemoment serp", "sitemoment trends", "sitemoment backlinks list"} {
		if !strings.Contains(buf.String(), want) {
			t.Fatalf("help missing %q", want)
		}
	}

	// 8. sitemoment backlinks list & set work directly against site store
	buf.Reset()
	if err := RunWithStore(ctx, st, dir, siteDir, []string{"backlinks", "list"}, &buf); err != nil {
		t.Fatalf("sitemoment backlinks list failed: %v", err)
	}
	for _, want := range []string{"Trustpilot", "SourceForge", "Toolradar"} {
		if !strings.Contains(buf.String(), want) {
			t.Fatalf("backlinks list missing %q", want)
		}
	}
	buf.Reset()
	if err := RunWithStore(ctx, st, dir, siteDir, []string{"backlinks", "set", "SaaSHub", "--status", "submitted", "--url", "https://saashub.com/kition"}, &buf); err != nil {
		t.Fatalf("sitemoment backlinks set failed: %v", err)
	}
	if !strings.Contains(buf.String(), "submitted 1") {
		t.Fatalf("unexpected backlinks set output: %s", buf.String())
	}
	_ = s1
}
