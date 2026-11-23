// SPDX-License-Identifier: AGPL-3.0-or-later
package app

import (
	"strings"
	"testing"
)

func TestAgentProductErrorDetail(t *testing.T) {
	p, _, site := seededProduct(t)
	a := AgentProduct{Service: p}
	d, err := a.ErrorDetail(ctx, site.ID, "e_cur")
	if err != nil || d.Error.ID != "e_cur" || d.Error.File != "internal/api/usage.go" || d.Error.Line != 203 || len(d.Samples) != 1 ||
		d.Samples[0].Status != 500 || d.Samples[0].Release != "r2" || !strings.Contains(d.Samples[0].Stack, "usage.go:203") {
		t.Fatalf("detail = %+v, %v", d, err)
	}
	if _, err := a.ErrorDetail(ctx, site.ID, "e_nope"); err == nil || !strings.Contains(err.Error(), "已经没有这个错误") {
		t.Fatalf("unknown error: %v", err)
	}
}
