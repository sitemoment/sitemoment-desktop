// SPDX-License-Identifier: AGPL-3.0-or-later

// Package seoapi defines public SEO result types returned by the SiteMoment relay.
package seoapi

// SERPOrganic is one organic Google result.
type SERPOrganic struct {
	Rank    int    `json:"rank"`
	URL     string `json:"url"`
	Domain  string `json:"domain"`
	Title   string `json:"title"`
	Snippet string `json:"snippet,omitempty"`
}

// SERPResult is a normalized first-page Google SERP response.
type SERPResult struct {
	Query      string        `json:"query"`
	Country    string        `json:"country"`
	Source     string        `json:"source"`
	Organic    []SERPOrganic `json:"organic"`
	Related    []string      `json:"related,omitempty"`
	Questions  []string      `json:"questions,omitempty"`
	AIOverview bool          `json:"aiOverview,omitempty"`
}
