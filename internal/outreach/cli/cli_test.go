// SPDX-License-Identifier: AGPL-3.0-or-later

package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/sitemoment/sitemoment-desktop/internal/outreach/gcsp/gcsptest"
)

func TestSourceCheckCommand(t *testing.T) {
	base := gcsptest.Mock(t, "dev-token")
	var out, errs bytes.Buffer
	if ran, code := Run([]string{"source", "check", base, "--token", "dev-token"}, &out, &errs); !ran || code != 0 || !strings.Contains(out.String(), "The source passes") {
		t.Errorf("good source: %v %d\n%s%s", ran, code, out.String(), errs.String())
	}
	out.Reset()
	if _, code := Run([]string{"source", "check", "--token", "wrong", base}, &out, &errs); code != 1 || !strings.Contains(out.String(), "FAIL  manifest: The source rejected the credentials (401)") {
		t.Errorf("wrong token: %d\n%s", code, out.String())
	}
	out.Reset()
	if _, code := Run([]string{"source", "check", base, "--token", "dev-token", "--json"}, &out, &errs); code != 0 || !strings.Contains(out.String(), `"passed": true`) {
		t.Errorf("json: %d\n%s", code, out.String())
	}
	if _, code := Run([]string{"source", "check"}, &out, &errs); code != 2 {
		t.Errorf("no URL: %d", code)
	}
	if ran, _ := Run(nil, &out, &errs); ran {
		t.Error("no arguments ran a command")
	}
}
