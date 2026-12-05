// SPDX-License-Identifier: AGPL-3.0-or-later
package skills

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCatalogInstallAndLocalStaticAudit(t *testing.T) {
	cat := Catalog()
	if len(cat) == 0 || cat[0].ID != "seo-static-audit" {
		t.Fatalf("expected seo-static-audit in catalog, got %+v", cat)
	}
	if !strings.Contains(cat[0].SkillMD, "seo-static-audit") || !strings.Contains(cat[0].SpecMD, "robots.txt") {
		t.Fatalf("embedded skill docs appear empty")
	}

	tmp := t.TempDir()
	skillsRoot := filepath.Join(tmp, "agent-skills")
	if IsInstalled("seo-static-audit", skillsRoot) {
		t.Fatal("should not be installed yet")
	}
	installed, err := InstallTo("seo-static-audit", skillsRoot)
	if err != nil {
		t.Fatalf("InstallTo failed: %v", err)
	}
	if !IsInstalled("seo-static-audit", skillsRoot) {
		t.Fatalf("expected installed at %s", installed)
	}

	// Build a minimal static site in tmp/dist and run the real Python auditor against it.
	dist := filepath.Join(tmp, "dist")
	if err := os.MkdirAll(dist, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(dist, "robots.txt"), []byte("User-agent: *\nAllow: /\nSitemap: https://example.com/sitemap.xml\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dist, "sitemap.xml"), []byte(`<?xml version="1.0" encoding="UTF-8"?><urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9"><url><loc>https://example.com/</loc></url></urlset>`), 0o644)
	_ = os.WriteFile(filepath.Join(dist, "llms.txt"), []byte("# Example\n\n> Example site.\n\n## Start here\n- [Home](https://example.com/)\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dist, "404.html"), []byte("<html><head><meta name='robots' content='noindex'></head><body>404</body></html>"), 0o644)
	_ = os.WriteFile(filepath.Join(dist, "index.html"), []byte(`<!doctype html><html><head>
<meta charset="UTF-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>Example — Fast Static Product Site for Developers</title>
<meta name="description" content="Example helps developers ship fast, HTML-first static sites with clean URLs, structured JSON-LD data, and zero JavaScript bloat for search engines.">
<meta name="robots" content="index, follow, max-image-preview:large, max-snippet:-1, max-video-preview:-1">
<link rel="canonical" href="https://example.com/">
<meta property="og:type" content="website"><meta property="og:title" content="Example"><meta property="og:description" content="Fast site"><meta property="og:url" content="https://example.com/"><meta property="og:image" content="https://example.com/og.png"><meta property="og:image:width" content="1200"><meta property="og:image:height" content="630">
<meta name="twitter:card" content="summary_large_image">
<script type="application/ld+json">{"@context":"https://schema.org","@graph":[{"@type":"Organization","@id":"https://example.com/#organization","name":"Example"}]}</script>
</head><body><main><h1>Example Static Site</h1><p>This is a real HTML-first page with plenty of visible text so Googlebot, Bing, and AI crawlers can index it immediately without running client JavaScript.</p><nav><a href="/pricing">Pricing</a></nav></main></body></html>`), 0o644)

	rep, err := RunSEOAudit(context.Background(), filepath.Join(tmp, "data"), dist, "https://example.com", 5)
	if err != nil {
		t.Fatalf("RunSEOAudit failed: %v", err)
	}
	if rep.PagesAudited != 1 || rep.Counts.Fail != 0 {
		t.Fatalf("expected 1 page and 0 fails, got pages=%d counts=%+v findings=%+v", rep.PagesAudited, rep.Counts, rep.Findings)
	}

	if err := RemoveFrom("seo-static-audit", skillsRoot); err != nil {
		t.Fatalf("RemoveFrom failed: %v", err)
	}
	if IsInstalled("seo-static-audit", skillsRoot) {
		t.Fatal("should be removed")
	}
}
