// SPDX-License-Identifier: AGPL-3.0-or-later
package app

import (
	"context"

	"github.com/sitemoment/sitemoment-desktop/internal/agent"
)

// AgentPortfolio hands the 全部站点 table to the agent's sites_overview tool.
type AgentPortfolio struct{ Service *PortfolioService }

// Portfolio is PortfolioService.Get in the agent's terms.
func (a AgentPortfolio) Portfolio(ctx context.Context, days int) (agent.PortfolioTable, error) {
	p, err := a.Service.Get(ctx, days)
	if err != nil {
		return agent.PortfolioTable{}, err
	}
	out := agent.PortfolioTable{Days: p.Days, Ends: make([]agent.PortfolioEnd, 0, len(p.Ends)), Rows: make([]agent.PortfolioRow, 0, len(p.Rows))}
	for _, e := range p.Ends {
		out.Ends = append(out.Ends, agent.PortfolioEnd{Source: e.Source, Label: e.Label, Day: e.Day})
	}
	for _, r := range p.Rows {
		row := agent.PortfolioRow{Host: r.Host, Clicks: r.Clicks, PrevClicks: r.PrevClicks, Impressions: r.Impressions, PrevImpressions: r.PrevImpressions,
			Sessions: r.Sessions, AvgEngagementSeconds: r.AvgEngagementSeconds, EngagementRate: r.EngagementRate, BingClicks: r.BingClicks, Health: r.Health, NewUsers: r.NewUsers, ActiveUsers: r.ActiveUsers, Errors: r.Errors,
			Rate5xx: r.Rate5xx, Sources: make([]agent.PortfolioSource, 0, len(r.Sources))}
		for _, s := range r.Sources {
			row.Sources = append(row.Sources, agent.PortfolioSource{Source: s.Source, Label: s.Label, State: s.State, NewestDay: s.NewestDay, Behind: s.Behind})
		}
		out.Rows = append(out.Rows, row)
	}
	return out, nil
}
