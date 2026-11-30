// SPDX-License-Identifier: AGPL-3.0-or-later
package agent

import (
	"context"
	"fmt"
)

// CodingRead reuses the Agent's query, playbook and redacted error-detail layer.
// The explicit allowlist never exposes product people/events or paid tools.
func CodingRead(ctx context.Context, env *Env, name string, args map[string]any) (*Result, error) {
	switch name {
	case "gsc_query":
		return runGSCQuery(ctx, env, args)
	case "ga_query":
		return runGAQuery(ctx, env, args)
	case "bing_query":
		return runBingQuery(ctx, env, args)
	case "product_errors":
		return runProductErrors(ctx, env, args)
	case "load_playbook":
		return runPlaybook(ctx, env, args)
	}
	return nil, fmt.Errorf("不提供此工具")
}
