// SPDX-License-Identifier: AGPL-3.0-or-later

// Command mxdp-check reads a product's MXDP/1 manifest and the first page
// of every resource it lists, and prints what it got, for a manual check
// against a real product. It is read-only and keeps nothing: no database,
// no keychain. The token comes from MXDP_TOKEN, never from a flag.
//
//	MXDP_TOKEN=... go run ./cmd/mxdp-check -base https://example.com
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/sitemoment/sitemoment-desktop/internal/mxdp"
	"github.com/sitemoment/sitemoment-desktop/internal/netproxy"
)

func main() {
	base := flag.String("base", "", "the product address, or its .../mxdp/v1 address")
	limit := flag.Int("limit", mxdp.MaxLimit, "page size")
	flag.Parse()
	token := strings.TrimSpace(os.Getenv("MXDP_TOKEN"))
	if *base == "" || token == "" {
		fmt.Fprintln(os.Stderr, "usage: MXDP_TOKEN=... mxdp-check -base https://example.com")
		os.Exit(2)
	}
	api, err := mxdp.NormalizeBase(*base)
	if err != nil {
		log.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	c := &mxdp.Client{HTTP: netproxy.New().Client(60 * time.Second), Base: api, Token: token}

	m, err := c.Manifest(ctx)
	if err != nil {
		log.Fatal(err)
	}
	p := m.Product
	fmt.Printf("API        %s\n", api)
	fmt.Printf("protocol   %s (generated %s)\n", m.Protocol, time.Unix(m.GeneratedAt, 0).UTC().Format(time.RFC3339))
	fmt.Printf("product    %s (%s) %s\n", p.ID, p.Name, p.URL)
	fmt.Printf("release    %s\n", p.Release)
	fmt.Printf("repository %s (source root %q)\n", p.Repository, p.SourceRoot)
	fmt.Printf("timezone   %s, retention %d days\n", p.Timezone, p.RetentionDays)
	fmt.Printf("scopes     %s\n", strings.Join(m.Scopes, ", "))
	fmt.Printf("attributes %d, event types %d\n", len(m.Attributes), len(m.EventTypes))
	for _, t := range m.EventTypes {
		fmt.Printf("  event type %s\n", t.Type)
	}
	params := mxdp.Params{Limit: *limit}
	for _, name := range mxdp.Resources {
		if !m.Has(name) {
			fmt.Printf("%-9s  not listed\n", name)
			continue
		}
		var n int
		var more bool
		switch name {
		case mxdp.ResourcePeople:
			pg, e := c.People(ctx, params)
			n, more, err = len(pg.Items), pg.HasMore, e
		case mxdp.ResourceEvents:
			pg, e := c.Events(ctx, params)
			n, more, err = len(pg.Items), pg.HasMore, e
		case mxdp.ResourceErrors:
			pg, e := c.Errors(ctx, params)
			n, more, err = len(pg.Items), pg.HasMore, e
		case mxdp.ResourceRequests:
			pg, e := c.Requests(ctx, params)
			n, more, err = len(pg.Items), pg.HasMore, e
		case mxdp.ResourceAI:
			pg, e := c.AI(ctx, params)
			n, more, err = len(pg.Items), pg.HasMore, e
		}
		if err != nil {
			fmt.Printf("%-9s  error: %v\n", name, err)
			continue
		}
		fmt.Printf("%-9s  first page: %d items, has_more=%v\n", name, n, more)
	}
}
