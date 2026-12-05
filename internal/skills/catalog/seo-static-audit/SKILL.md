---
name: seo-static-audit
description: >-
  Audit, diagnose, and fix static-site SEO and AI-readability (HTML-first, Astro/SSG,
  head metadata, icons/font preload, canonical/robots, OG/Twitter cards, JSON-LD @graph,
  robots.txt/sitemap.xml/llms.txt, crawlable <a href> navigation, clean URLs/true 404,
  Blog feed+pagination+RSS, and Help sidebar in raw HTML). Use whenever the user asks to
  check, audit, score, harden, or build SEO for a landing site, product site, blog, docs/help
  center, Astro project, or static build output (`./dist`, `./out`, localhost, or live URL).
---

# Static Site SEO Audit & Hardening (`seo-static-audit`)

Search engines (Google, Bing) and AI crawlers read **raw initial HTML** before JS runs.
Never trust DevTools Elements alone — always inspect raw HTML (`curl` or static build files) and verify every requirement deterministically.

## Workflow

### Step 1 — Run the Deterministic Auditor First

Run [`scripts/audit_seo.py`](./scripts/audit_seo.py) (zero third-party dependencies, Python 3 stdlib) against **either** a live/local dev URL **or** a local static build directory (`dist/`, `out/`, `build/`):

```bash
# Audit a live site or local dev server (e.g. Astro dev/preview)
python3 ~/.codex/skills/seo-static-audit/scripts/audit_seo.py https://example.com --max-pages 15

# Audit a local static build output before deploying
python3 ~/.codex/skills/seo-static-audit/scripts/audit_seo.py ./dist --base-url https://example.com

# Machine-readable JSON output for deeper analysis
python3 ~/.codex/skills/seo-static-audit/scripts/audit_seo.py https://example.com --json
```

Pass `--pages / /pricing /blog/ /help/` to explicitly include key templates (home, pricing, one blog post, one help doc, one category page).

If SiteMoment Desktop's `sitemoment` CLI is installed, pair technical audit results with live performance/index data:
- `sitemoment brief --site <host>` (GSC + GA4 + Cloudflare + PSI mobile LCP/TTFB/CLS + crawl score)
- `sitemoment page "<url>" --site <host>` (cross-source page metrics)
- `sitemoment check <local-url>` (quick HTTP/HTML regression check)

### Step 2 — Triage Findings by Severity

Fix **all `FAIL` (P0)** items before touching `WARN` (P1) polish:

1. **P0 — Crawlability & Indexability (Blockers)**
   - **Empty HTML / SPA shell**: raw HTML has missing `<h1>`, empty body, or 0 internal `<a href>` links → move marketing/Blog/Help to SSG/SSR (prefer **Astro** with zero-JS default + `client:idle`/`client:visible` islands); keep logged-in app under `/app/` with `noindex`.
   - **Root discovery files**:
     - `/robots.txt` must return `200` UTF-8 plain text, never blanket `Disallow: /`, never disallow `/_astro/` or `/_next/`, must declare absolute `Sitemap: https://...` pointing to live `200` XML.
     - `sitemap.xml` / `sitemap-index.xml`: only canonical, indexable, `200` `https://` URLs; never include `noindex`, redirects, 404s, `#`, query filters (`?category=`), or `/app/`/`/account/`.
     - True HTTP `404` + `noindex` on unknown paths (never soft-404 HTTP `200` returning `index.html`).
   - **Crawlable `<a href>` & Clean URLs**:
     - Every nav item, card, category filter, footer link, pagination link, and Help sidebar link must be a real `<a href="/...">` present in raw HTML (no `onclick` navigation, no `#/path`, no `?page=` / `?category=` for distinct pages; redirect legacy queries with `308`).
   - **Canonical & Robots Meta**:
     - Every indexable page has absolute self-referencing `https://` `<link rel="canonical">` (no `#`, no `utm_`), unique `<title>` and `<meta name="description">`, and `<meta name="robots" content="index, follow, max-image-preview:large, max-snippet:-1, max-video-preview:-1">`.
     - Remove `<meta name="keywords">` (unsupported by Google since 2009).

2. **P1 — Rich Snippets, Sharing, AI Discovery & Content Architecture**
   - **Icons & Font Preload**:
     - Light + dark SVG favicons (`media="(prefers-color-scheme: ...)"`) with `?v=` cache-busting, opaque 180×180 `apple-touch-icon.png`, `theme-color`, all returning `200`.
     - Preload only the single primary above-the-fold `.woff2` font with **both** `as="font"` and `crossorigin`.
   - **Open Graph & Twitter Card**:
     - Complete `og:type`, `og:title`, `og:description`, `og:url` (matches canonical), `og:image` (`1200×630` PNG/JPG, unique per key page/article rather than one generic sitewide image), `twitter:card=summary_large_image`.
   - **JSON-LD (`@graph` in initial HTML)**:
     - Homepage: `Organization` (`@id: https://<host>/#organization`) + `WebSite` + `SoftwareApplication` (or `DataCatalog`/`CollectionPage` for directories/portals).
     - Inner pages: reference `#organization` via `@id` instead of duplicating the homepage graph. Use `BlogPosting` on posts, `TechArticle`/`FAQPage` + `BreadcrumbList` on Help, `WebApplication` on tools.
     - **Hard rules**: everything marked in JSON-LD (prices, FAQs) must be visible in page text; never fabricate `aggregateRating`; aggregated `ItemList` entries must link to original source URLs, not thin scraped copies.
   - **`/llms.txt`** (note trailing `s`, per `llmstxt.org`): Markdown directory with `# Brand`, summary, `## Start here` stable `200` URLs, `## Optional`. Useful for coding agents & docs Q&A (not a Google ranking signal, never put `Disallow` or ephemeral IDs in it).
   - **Blog Feed (`/blog/`)**:
     - Reverse-chronological card feed (title in `<a href>`, summary only — never full post text on list page), real category paths (`/blog/type/data/`), real pagination URLs (`/blog/2`, self-canonical, `rel="prev"`/`rel="next"`), unified `/rss.xml` + `<link rel="alternate" type="application/rss+xml">`, `sitemap-blog.xml` updated on publish.
     - Data posts include charts in initial HTML (inline SVG or `<img>` with numeric `alt` + `<figure>/<figcaption>` + readable `<table>`, never Canvas-only). Vary HTML structure across Data / Guide / Comparison posts. Never republish scraped RSS items.
     - Never put `loading="lazy"` on the first above-the-fold hero/card image (LCP).
   - **Help Center (`/help/`)**:
     - One URL per question/task (no 40-question mega-FAQ).
     - Full sidebar link tree rendered in **initial HTML** (`<details open>` / CSS collapse OK; JS-fetched menus NOT OK). Verify with `curl -sL <help-url> | grep 'href="/help/'`.
     - Breadcrumb `<nav>` + `BreadcrumbList` JSON-LD + H1 question + answer-first intro + related next links.

3. **P2 — Speed & Core Web Vitals**
   - Content/Blog/Help pages should have ~0 non-JSON-LD `<script>` tags (`curl -s <url> | grep -c '<script'`).
   - All `<img>` tags specify `width`, `height`, and descriptive `alt` to prevent CLS.
   - Target Google "Good" thresholds on Mobile PSI: **LCP < 2.5s**, **INP < 200ms**, **CLS < 0.1**.

### Step 3 — Implement Fixes Using the Reference Templates

When writing or refactoring Astro / HTML templates, load [`references/spec.md`](./references/spec.md) for the exact copy-paste snippets:
- Reference `<head>` block (icons, font preload, meta, OG/Twitter)
- JSON-LD `@graph` + `@id` + `ItemList` + `FAQPage`
- `astro.config.mjs` (`site`, `prefetch`, `@astrojs/sitemap`, Starlight)
- Blog `paginate()` (`[...page].astro`) + `@astrojs/rss` + `HelpSidebar.astro`

### Step 4 — Re-Run Verification Loop

After editing the project and rebuilding (`npm run build` / starting local preview):
1. Re-run `python3 ~/.codex/skills/seo-static-audit/scripts/audit_seo.py ...` and confirm **0 FAILs** and all addressed WARNs cleared.
2. Spot-check raw HTML with `curl -sL` (confirm `<h1>`, `<link rel="canonical">`, JSON-LD, `<a href>` nav/sidebar links, and `<script>` count).
3. Summarize exact file edits + before/after audit score + any manual off-site follow-ups (GSC sitemap submission, URL Inspection, Rich Results Test, social card debuggers).
