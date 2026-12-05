// SPDX-License-Identifier: AGPL-3.0-or-later
package smcli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sitemoment/sitemoment-desktop/internal/cloud"
	"github.com/sitemoment/sitemoment-desktop/internal/store"
)

type testRelayAPI struct {
	signedIn bool
	err      error
	calls    int
	tool     string
	params   map[string]any
}

func (f *testRelayAPI) Me(context.Context) (cloud.Me, error) {
	if !f.signedIn {
		return cloud.Me{}, cloud.ErrSignedOut
	}
	me := cloud.Me{Credits: &cloud.Credits{Used: 11, Limit: 100, Month: "2026-12"}}
	me.Plan.Name = "pro"
	return me, nil
}
func (f *testRelayAPI) Catalog(context.Context) ([]cloud.Tool, error) {
	return []cloud.Tool{{Name: "search_known_keywords", Label: "库存查词", MaxCredits: 1, Enabled: true}}, nil
}
func (f *testRelayAPI) Data(_ context.Context, tool string, p map[string]any) (cloud.DataResult, error) {
	f.calls++
	f.tool, f.params = tool, p
	return cloud.DataResult{Data: json.RawMessage(`{"items":[{"keyword":"test","volume":100}]}`), Credits: 1, Source: "relay"}, f.err
}
func (f *testRelayAPI) Quote(context.Context, string, map[string]any) (cloud.Quote, error) {
	return cloud.Quote{MaxCredits: 1}, nil
}

func TestSEOCLIUsesRunningAppLoginAndCredits(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "sitemoment.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	if err = st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	api := &testRelayAPI{}
	stop, err := StartRelay(ctx, dir, api, func(context.Context) error { api.signedIn = true; return nil })
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	info, err := os.Stat(filepath.Join(dir, relayFile))
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("private connect file: %v %v", info, err)
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"seo", "status"}, "signed in: false"},
		{[]string{"seo", "connect"}, "signed in: true"},
		{[]string{"seo", "balance"}, "已用 11 / 100"},
		{[]string{"seo", "status", "--json"}, `"signedIn":true`},
		{[]string{"kw", "search", "test", "--gl", "gb", "--limit", "20"}, "Known Keywords"},
	} {
		var out bytes.Buffer
		if err := RunWithStore(ctx, st, dir, dir, tc.args, &out); err != nil {
			t.Fatalf("%v: %v", tc.args, err)
		}
		if !strings.Contains(out.String(), tc.want) {
			t.Fatalf("%v = %s; want %s", tc.args, out.String(), tc.want)
		}
	}
	if api.calls != 1 || api.tool != "search_known_keywords" || api.params["gl"] != "gb" {
		t.Fatalf("relay calls=%+v", api)
	}
	client := &relayClient{dir: dir}
	for _, want := range []error{cloud.ErrSignedOut, cloud.ErrDataUnavailable, cloud.ErrDataUnsupported} {
		api.err = want
		if _, err := client.Data(ctx, "test", nil); !errors.Is(err, want) {
			t.Fatalf("wire error=%v want %v", err, want)
		}
	}
	api.err = &cloud.CreditsError{Used: 99, Limit: 100, Need: 2}
	_, err = client.Data(ctx, "test", nil)
	var ce *cloud.CreditsError
	if !errors.As(err, &ce) || ce.Used != 99 || ce.Limit != 100 {
		t.Fatalf("wire credits=%v", err)
	}
}
