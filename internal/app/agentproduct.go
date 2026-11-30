// SPDX-License-Identifier: AGPL-3.0-or-later
package app

import (
	"context"

	"github.com/sitemoment/sitemoment-desktop/internal/agent"
)

// AgentProduct hands live product reads to the agent's product data tools:
// an error group's samples and stacks (ProductService.ErrorDetail, with the
// token from the keychain).
type AgentProduct struct{ Service *ProductService }

// ErrorDetail reads one error group with its samples live from the product.
func (a AgentProduct) ErrorDetail(ctx context.Context, siteID int64, id string) (agent.ProductErrorDetail, error) {
	d, err := a.Service.ErrorDetail(ctx, siteID, id)
	if err != nil {
		return agent.ProductErrorDetail{}, err
	}
	out := agent.ProductErrorDetail{Error: d.Error, Samples: make([]agent.ProductErrorSample, 0, len(d.Samples))}
	for _, s := range d.Samples {
		out.Samples = append(out.Samples, agent.ProductErrorSample{OccurredAt: s.OccurredAt, Release: s.Release, Message: s.Message, Stack: s.Stack,
			Route: s.Route, Path: s.Path, Status: s.Status, Platform: s.Platform, Browser: s.Browser, OS: s.OS})
	}
	return out, nil
}
