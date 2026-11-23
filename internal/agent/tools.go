// SPDX-License-Identifier: AGPL-3.0-or-later
package agent

import "context"

// toolset is the tools offered in one turn and whether paid tools are among
// them: local data needs a site (the session's, or any local site through
// the site argument), product data some site with an MXDP source, paid
// data a sign-in and a mode that may spend.
func (a *Agent) toolset(ctx context.Context, env *Env, mode string) ([]*Tool, bool) {
	var out []*Tool
	d := env.Deps
	hasSite, hasMXDP := env.Site.ID != 0, env.Site.ID != 0 && env.Site.MXDPBase != ""
	if d.Store != nil && !hasMXDP {
		if sites, err := d.Store.Sites(ctx); err == nil {
			for _, s := range sites {
				hasSite = true
				hasMXDP = hasMXDP || s.MXDPBase != ""
			}
		}
	}
	if hasSite {
		out = append(out, localTools()...)
		out = append(out, opsTools()...)
		if hasMXDP {
			out = append(out, productTools()...)
		}
		if d.Portfolio != nil {
			out = append(out, sitesTools()...)
		}
	}
	out = append(out, webTools(d)...)
	if d.Collectors != nil {
		out = append(out, collectorTools(d.Collectors.Tools())...)
	}
	paid := false
	if mode != ModeFreeOnly && d.Cloud != nil && d.Cloud.SignedIn() {
		if ct := cloudTools(ctx, d); len(ct) > 0 {
			out = append(out, ct...)
			paid = true
		}
	}
	return out, paid
}
