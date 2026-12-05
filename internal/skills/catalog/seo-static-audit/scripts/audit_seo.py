#!/usr/bin/env python3
"""
Deterministic Static Site SEO Auditor (zero third-party dependencies).

Audits either:
  1. A live or local URL (e.g. https://example.com or http://127.0.0.1:4321)
  2. A local static build directory (e.g. ./dist --base-url https://example.com)

Checks every machine-verifiable rule from the CraftSail / SiteMoment SEO Spec:
  - Root discovery files: robots.txt, sitemap.xml / sitemap-index.xml, llms.txt, rss.xml, true 404
  - <head>: charset, viewport, icons (light/dark/apple-touch-icon/theme-color), woff2 font preload + crossorigin
  - Metadata: unique title & description + lengths, no meta keywords, robots meta, canonical rules
  - Social: Open Graph + 1200x630 image + duplicate OG detection + Twitter Card
  - JSON-LD: valid JSON in raw HTML, @graph/@type, FAQ visibility check, aggregateRating guard
  - Crawlability: raw HTML <h1>, internal <a href> count, no #/ hash routing, no onclick nav, no query-page links
  - Speed / Astro discipline: non-JSON-LD <script> count, <img> width/height/alt & first-image lazy check
  - Blog (/blog) & Help (/help, /docs) structural checks (pagination, RSS, article OG, sidebar tree, breadcrumbs)
"""

from __future__ import annotations

import argparse
import gzip
import json
import os
import re
import ssl
import sys
import urllib.error
import urllib.parse
import urllib.request
import xml.etree.ElementTree as ET
from collections import Counter
from dataclasses import asdict, dataclass, field
from html.parser import HTMLParser
from pathlib import Path
from typing import Any, Dict, List, Optional, Set, Tuple


USER_AGENT = "Mozilla/5.0 (compatible; SiteMomentSEOAudit/1.0; +https://sitemoment.com)"
TIMEOUT = 15


@dataclass
class Finding:
    severity: str  # FAIL | WARN | PASS
    category: str
    scope: str     # "site" or page path/url
    code: str
    message: str


@dataclass
class PageData:
    url: str
    path: str
    status: int
    content_type: str = ""
    headers: Dict[str, str] = field(default_factory=dict)
    html: str = ""
    error: str = ""


class RawHTMLInspector(HTMLParser):
    def __init__(self) -> None:
        super().__init__(convert_charrefs=True)
        self.title_parts: List[str] = []
        self.in_title = False
        self.in_script = False
        self.script_type = ""
        self.script_buf: List[str] = []
        self.in_style = False
        self.in_h1 = False
        self.h1_buf: List[str] = []
        self.h1s: List[str] = []
        self.visible_text_parts: List[str] = []

        self.metas: List[Dict[str, str]] = []
        self.links: List[Dict[str, str]] = []
        self.anchors: List[Dict[str, str]] = []
        self.imgs: List[Dict[str, str]] = []
        self.jsonld_blocks: List[str] = []
        self.js_scripts: List[Dict[str, str]] = []
        self.onclick_navs: List[str] = []
        self.nav_aria_labels: List[str] = []
        self.has_time_tag = False
        self.has_canvas = False
        self.has_table = False
        self.has_svg = False
        self.has_figure = False
        self.has_charset = False

    def handle_starttag(self, tag: str, attrs: List[Tuple[str, Optional[str]]]) -> None:
        t = tag.lower()
        amap = {k.lower(): (v if v is not None else "") for k, v in attrs}

        if t == "title":
            self.in_title = True
        elif t == "style":
            self.in_style = True
        elif t == "h1":
            self.in_h1 = True
            self.h1_buf = []
        elif t == "meta":
            if "charset" in amap:
                self.has_charset = True
            self.metas.append(amap)
        elif t == "link":
            self.links.append(amap)
        elif t == "a":
            self.anchors.append(amap)
        elif t == "img":
            self.imgs.append(amap)
        elif t == "nav":
            if amap.get("aria-label"):
                self.nav_aria_labels.append(amap["aria-label"])
        elif t == "time":
            self.has_time_tag = True
        elif t == "canvas":
            self.has_canvas = True
        elif t == "table":
            self.has_table = True
        elif t == "svg":
            self.has_svg = True
        elif t == "figure":
            self.has_figure = True
        elif t == "script":
            self.in_script = True
            self.script_type = amap.get("type", "").strip().lower()
            self.script_buf = []
            if self.script_type != "application/ld+json":
                self.js_scripts.append(amap)

        if t in ("div", "button", "span", "li") and "onclick" in amap:
            oc = amap["onclick"]
            if re.search(r"(router\.push|location\.href|window\.location|navigate|openPage|\bgo\s*\()", oc, re.I):
                self.onclick_navs.append(f"<{t} onclick=\"{oc[:80]}\">")
        if t in ("div", "span", "li") and "data-href" in amap:
            self.onclick_navs.append(f"<{t} data-href=\"{amap['data-href'][:80]}\">")

    def handle_endtag(self, tag: str) -> None:
        t = tag.lower()
        if t == "title":
            self.in_title = False
        elif t == "style":
            self.in_style = False
        elif t == "h1":
            self.in_h1 = False
            txt = " ".join("".join(self.h1_buf).split())
            if txt:
                self.h1s.append(txt)
        elif t == "script":
            if self.in_script and self.script_type == "application/ld+json":
                self.jsonld_blocks.append("".join(self.script_buf).strip())
            self.in_script = False
            self.script_type = ""
            self.script_buf = []

    def handle_data(self, data: str) -> None:
        if self.in_title:
            self.title_parts.append(data)
        if self.in_script:
            self.script_buf.append(data)
            return
        if self.in_style:
            return
        if self.in_h1:
            self.h1_buf.append(data)
        if data.strip():
            self.visible_text_parts.append(data.strip())

    @property
    def title(self) -> str:
        return " ".join("".join(self.title_parts).split())

    @property
    def visible_text(self) -> str:
        return " ".join(self.visible_text_parts)


def make_opener() -> urllib.request.OpenerDirector:
    ctx = ssl.create_default_context()
    handler = urllib.request.HTTPSHandler(context=ctx)
    return urllib.request.build_opener(handler)


def fetch_url(opener: urllib.request.OpenerDirector, url: str) -> PageData:
    parsed = urllib.parse.urlparse(url)
    path = parsed.path or "/"
    req = urllib.request.Request(
        url,
        headers={
            "User-Agent": USER_AGENT,
            "Accept": "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8",
            "Accept-Encoding": "gzip",
        },
    )
    try:
        with opener.open(req, timeout=TIMEOUT) as resp:
            raw = resp.read(6 * 1024 * 1024)
            if resp.headers.get("Content-Encoding", "").lower() == "gzip":
                try:
                    raw = gzip.decompress(raw)
                except Exception:
                    pass
            headers = {k.lower(): v for k, v in resp.headers.items()}
            text = raw.decode("utf-8", errors="replace")
            return PageData(
                url=resp.geturl(),
                path=urllib.parse.urlparse(resp.geturl()).path or "/",
                status=resp.status,
                content_type=headers.get("content-type", ""),
                headers=headers,
                html=text,
            )
    except urllib.error.HTTPError as e:
        raw = b""
        try:
            raw = e.read(1024 * 1024)
            if e.headers and e.headers.get("Content-Encoding", "").lower() == "gzip":
                raw = gzip.decompress(raw)
        except Exception:
            pass
        headers = {k.lower(): v for k, v in (e.headers.items() if e.headers else [])}
        return PageData(
            url=url,
            path=path,
            status=e.code,
            content_type=headers.get("content-type", ""),
            headers=headers,
            html=raw.decode("utf-8", errors="replace"),
        )
    except Exception as e:
        return PageData(url=url, path=path, status=0, error=str(e))


def read_local_path(root: Path, base_url: str, rel_path: str) -> PageData:
    clean = rel_path.split("?", 1)[0].split("#", 1)[0]
    if not clean.startswith("/"):
        clean = "/" + clean
    full_url = base_url.rstrip("/") + clean
    candidates: List[Path] = []
    trimmed = clean.lstrip("/")
    if trimmed == "":
        candidates.append(root / "index.html")
    else:
        p = root / trimmed
        if p.is_file():
            candidates.append(p)
        candidates.append(root / trimmed / "index.html")
        candidates.append(root / (trimmed + ".html"))
    for c in candidates:
        if c.is_file():
            try:
                content = c.read_text(encoding="utf-8", errors="replace")
            except Exception as e:
                return PageData(url=full_url, path=clean, status=0, error=str(e))
            ext = c.suffix.lower()
            ctype = "text/html; charset=utf-8"
            if ext == ".txt":
                ctype = "text/plain; charset=utf-8"
            elif ext == ".xml":
                ctype = "application/xml; charset=utf-8"
            elif ext in (".svg", ".png", ".ico", ".jpg", ".jpeg", ".webp"):
                ctype = "image/" + ext.lstrip(".")
            return PageData(url=full_url, path=clean, status=200, content_type=ctype, html=content)
    return PageData(url=full_url, path=clean, status=404)


def discover_local_pages(root: Path, max_pages: int) -> List[str]:
    paths: List[str] = []
    for html_file in sorted(root.rglob("*.html")):
        rel = html_file.relative_to(root).as_posix()
        if rel == "404.html" or rel.endswith("/404.html"):
            continue
        if rel == "index.html":
            url_path = "/"
        elif rel.endswith("/index.html"):
            url_path = "/" + rel[: -len("index.html")]
        else:
            url_path = "/" + rel[:-5]
        paths.append(url_path)
    # Prioritize key routes (/, pricing, about, blog, help) first
    def priority(p: str) -> Tuple[int, int, str]:
        if p == "/":
            return (0, 0, p)
        if any(p.startswith(x) for x in ("/pricing", "/about", "/blog", "/help", "/docs")):
            return (1, len(p), p)
        return (2, len(p), p)

    paths.sort(key=priority)
    return paths[:max_pages]


def is_cjk_heavy(text: str) -> bool:
    cjk = sum(1 for ch in text if "\u4e00" <= ch <= "\u9fff")
    return cjk >= max(4, len(text) // 4)


def get_meta(ins: RawHTMLInspector, *, name: Optional[str] = None, prop: Optional[str] = None) -> List[str]:
    out = []
    for m in ins.metas:
        if name and m.get("name", "").lower() == name.lower():
            out.append(m.get("content", "").strip())
        if prop and m.get("property", "").lower() == prop.lower():
            out.append(m.get("content", "").strip())
    return out


def get_links(ins: RawHTMLInspector, rel: str) -> List[Dict[str, str]]:
    want = rel.lower()
    out = []
    for lk in ins.links:
        rels = [r.strip().lower() for r in lk.get("rel", "").split()]
        if want in rels:
            out.append(lk)
    return out


def flatten_jsonld(obj: Any) -> List[Dict[str, Any]]:
    nodes: List[Dict[str, Any]] = []
    if isinstance(obj, list):
        for item in obj:
            nodes.extend(flatten_jsonld(item))
    elif isinstance(obj, dict):
        if "@graph" in obj and isinstance(obj["@graph"], list):
            for item in obj["@graph"]:
                nodes.extend(flatten_jsonld(item))
        else:
            nodes.append(obj)
    return nodes


def parse_sitemap_urls(xml_text: str) -> Tuple[List[str], List[str], Optional[str]]:
    """Returns (child_sitemaps, page_urls, error)."""
    try:
        root = ET.fromstring(xml_text.strip().encode("utf-8"))
    except Exception as e:
        return [], [], str(e)
    tag = root.tag.split("}")[-1].lower()
    sitemaps: List[str] = []
    urls: List[str] = []
    if tag == "sitemapindex":
        for el in root.iter():
            if el.tag.split("}")[-1].lower() == "loc" and el.text:
                sitemaps.append(el.text.strip())
    elif tag == "urlset":
        for el in root.iter():
            if el.tag.split("}")[-1].lower() == "loc" and el.text:
                urls.append(el.text.strip())
    else:
        return [], [], f"unexpected XML root <{tag}>"
    return sitemaps, urls, None


def audit_site(
    target: str,
    base_url: str,
    explicit_pages: List[str],
    max_pages: int,
) -> Dict[str, Any]:
    is_local = not re.match(r"^https?://", target, re.I)
    root_dir = Path(target).resolve() if is_local else None
    if is_local:
        if not root_dir or not root_dir.is_dir():
            raise SystemExit(f"Directory not found: {target}")
        if not base_url:
            base_url = "https://example.com"
    else:
        base_url = target.rstrip("/")

    parsed_base = urllib.parse.urlparse(base_url)
    base_host = parsed_base.hostname or ""
    opener = make_opener()

    def get(rel_or_url: str) -> PageData:
        if is_local:
            assert root_dir is not None
            if re.match(r"^https?://", rel_or_url, re.I):
                u = urllib.parse.urlparse(rel_or_url)
                rel = u.path or "/"
            else:
                rel = rel_or_url
            return read_local_path(root_dir, base_url, rel)
        else:
            full = rel_or_url if re.match(r"^https?://", rel_or_url, re.I) else urllib.parse.urljoin(base_url + "/", rel_or_url.lstrip("/"))
            return fetch_url(opener, full)

    findings: List[Finding] = []
    add = lambda sev, cat, scope, code, msg: findings.append(Finding(sev, cat, scope, code, msg))

    # 1. Root Discovery Files (Section 8)
    robots = get("/robots.txt")
    sitemap_refs: List[str] = []
    if robots.status != 200:
        add("FAIL", "root", "/robots.txt", "robots_missing", f"/robots.txt returned HTTP {robots.status} (must return 200 plain text)")
    else:
        if "text/html" in robots.content_type.lower() or "<html" in robots.html[:300].lower():
            add("FAIL", "root", "/robots.txt", "robots_is_html", "/robots.txt returned HTML instead of UTF-8 plain text")
        else:
            add("PASS", "root", "/robots.txt", "robots_ok", "/robots.txt returns HTTP 200 plain text")
        lines = [ln.strip() for ln in robots.html.splitlines()]
        in_star = False
        disallow_all = False
        blocks_assets = []
        for ln in lines:
            if not ln or ln.startswith("#"):
                continue
            low = ln.lower()
            if low.startswith("user-agent:"):
                in_star = ln.split(":", 1)[1].strip() == "*"
            elif low.startswith("disallow:"):
                val = ln.split(":", 1)[1].strip()
                if in_star and val == "/":
                    disallow_all = True
                if any(a in val for a in ("/_astro", "/_next", "/assets", "/static")):
                    blocks_assets.append(val)
            elif low.startswith("sitemap:"):
                sm = ln.split(":", 1)[1].strip()
                sitemap_refs.append(sm)
                if not sm.startswith("https://") and not sm.startswith("http://"):
                    add("FAIL", "root", "/robots.txt", "sitemap_relative", f"Sitemap directive must be an absolute URL: {sm}")
        if disallow_all:
            add("FAIL", "root", "/robots.txt", "robots_disallow_all", "User-agent: * has `Disallow: /` — blocks all crawling!")
        if blocks_assets:
            add("FAIL", "root", "/robots.txt", "robots_blocks_assets", f"robots.txt disallows JS/CSS asset paths ({', '.join(blocks_assets)}), breaking rendering")
        if not sitemap_refs:
            add("WARN", "root", "/robots.txt", "robots_no_sitemap", "robots.txt has no `Sitemap:` directive")

    # Sitemap check
    candidate_sitemaps = list(sitemap_refs) if sitemap_refs else [base_url + "/sitemap-index.xml", base_url + "/sitemap.xml"]
    sitemap_urls: List[str] = []
    seen_sitemaps: Set[str] = set()
    sitemap_found = False
    while candidate_sitemaps:
        sm_url = candidate_sitemaps.pop(0)
        if sm_url in seen_sitemaps:
            continue
        seen_sitemaps.add(sm_url)
        sm_res = get(sm_url)
        if sm_res.status != 200:
            if sm_url in sitemap_refs:
                add("FAIL", "root", sm_url, "sitemap_404", f"Sitemap listed in robots.txt returned HTTP {sm_res.status}")
            continue
        sitemap_found = True
        children, urls, xerr = parse_sitemap_urls(sm_res.html)
        if xerr:
            add("FAIL", "root", sm_url, "sitemap_invalid_xml", f"Invalid sitemap XML: {xerr}")
            continue
        candidate_sitemaps.extend(children)
        sitemap_urls.extend(urls)

    if not sitemap_found:
        add("FAIL", "root", "/sitemap.xml", "sitemap_missing", "No reachable sitemap.xml or sitemap-index.xml found")
    else:
        bad_sm = [u for u in sitemap_urls if "#" in u or "?utm_" in u or "?category=" in u or any(x in u for x in ("/app/", "/account/", "/admin/", "/auth/"))]
        non_https = [u for u in sitemap_urls if not u.startswith("https://")]
        if bad_sm:
            add("FAIL", "root", "/sitemap.xml", "sitemap_dirty_urls", f"Sitemap contains disallowed/hash/query/app URLs: {bad_sm[:3]}")
        if non_https and not base_url.startswith("http://127.0.0.1") and not base_url.startswith("http://localhost"):
            add("WARN", "root", "/sitemap.xml", "sitemap_non_https", f"Sitemap has {len(non_https)} non-HTTPS URLs (e.g. {non_https[0]})")
        add("PASS", "root", "/sitemap.xml", "sitemap_ok", f"Parsed sitemap(s): {len(sitemap_urls)} URL(s)")

    # llms.txt check (and catch /llm.txt typo)
    llms = get("/llms.txt")
    if llms.status != 200 or "text/html" in llms.content_type.lower() or "<html" in llms.html[:300].lower():
        typo = get("/llm.txt")
        if typo.status == 200 and "<html" not in typo.html[:200].lower():
            add("FAIL", "root", "/llms.txt", "llms_typo", "Found /llm.txt instead of /llms.txt (spec requires trailing 's': llmstxt.org)")
        else:
            add("WARN", "root", "/llms.txt", "llms_missing", "/llms.txt not found (recommended Markdown directory for AI/coding agents)")
    else:
        if not re.search(r"^#\s+\S+", llms.html, re.M):
            add("WARN", "root", "/llms.txt", "llms_no_h1", "/llms.txt should start with a `# Brand` H1 heading")
        if re.search(r"^disallow:", llms.html, re.M | re.I):
            add("WARN", "root", "/llms.txt", "llms_has_disallow", "/llms.txt contains `Disallow:` (llms.txt is a directory, not robots.txt)")
        llms_links = re.findall(r"\[[^\]]+\]\((https?://[^)\s]+)\)", llms.html)
        hash_llms = [u for u in llms_links if "#/" in u]
        if hash_llms:
            add("FAIL", "root", "/llms.txt", "llms_hash_links", f"/llms.txt contains hash routes: {hash_llms[:2]}")
        else:
            add("PASS", "root", "/llms.txt", "llms_ok", f"/llms.txt present ({len(llms_links)} linked URLs)")

    # True 404 check
    if is_local:
        assert root_dir is not None
        has_404 = (root_dir / "404.html").is_file()
        if not has_404:
            add("WARN", "root", "/404.html", "no_404_page", "No static 404.html found in build output (ensure host returns HTTP 404, not soft-404 index.html)")
        else:
            add("PASS", "root", "/404.html", "has_404_page", "Static 404.html present")
    else:
        nf = get("/__seo-audit-nonexistent-404-check__")
        if nf.status == 200:
            add("FAIL", "root", "/404", "soft_404", "Nonexistent path returned HTTP 200 (SPA soft-404 wastes crawl budget; must return HTTP 404 + noindex)")
        elif nf.status == 404:
            xrobots = nf.headers.get("x-robots-tag", "").lower()
            ins404 = RawHTMLInspector()
            ins404.feed(nf.html)
            mrobots = " ".join(get_meta(ins404, name="robots")).lower()
            if "noindex" not in xrobots and "noindex" not in mrobots:
                add("WARN", "root", "/404", "404_missing_noindex", "404 page returns HTTP 404 but lacks `noindex` meta or X-Robots-Tag")
            else:
                add("PASS", "root", "/404", "true_404", "Nonexistent path returns true HTTP 404 with noindex")

    # 2. Build Page List to Audit
    pages_to_check: List[str] = []
    if explicit_pages:
        pages_to_check = list(explicit_pages)
    elif is_local:
        assert root_dir is not None
        pages_to_check = discover_local_pages(root_dir, max_pages)
    else:
        pages_to_check = ["/"]
        # Pull representative pages from sitemap (home, pricing, about, blog, help/docs, others)
        for u in sitemap_urls:
            p = urllib.parse.urlparse(u).path or "/"
            if p not in pages_to_check:
                pages_to_check.append(p)
            if len(pages_to_check) >= max_pages:
                break

    # Deduplicate preserving order
    dedup_pages: List[str] = []
    for p in pages_to_check:
        if not p.startswith("/") and not re.match(r"^https?://", p, re.I):
            p = "/" + p
        if p not in dedup_pages:
            dedup_pages.append(p)
    pages_to_check = dedup_pages[:max_pages]

    titles_seen: Dict[str, List[str]] = {}
    descs_seen: Dict[str, List[str]] = {}
    og_images_seen: Counter[str] = Counter()
    rss_checked = False
    audited_summaries: List[Dict[str, Any]] = []

    for page_target in pages_to_check:
        pd = get(page_target)
        scope = pd.path
        if pd.error:
            add("FAIL", "page", scope, "fetch_error", f"Failed to fetch: {pd.error}")
            continue
        if pd.status != 200:
            add("FAIL", "page", scope, "non_200", f"Returned HTTP {pd.status}")
            continue

        ins = RawHTMLInspector()
        ins.feed(pd.html)

        # If homepage & we only had "/", discover a few internal links (pricing/blog/help/about) automatically
        if not is_local and not explicit_pages and len(pages_to_check) < max_pages and scope == "/":
            for a in ins.anchors:
                href = a.get("href", "").strip()
                if not href or href.startswith("#") or href.startswith("mailto:") or href.startswith("javascript:"):
                    continue
                joined = urllib.parse.urljoin(base_url + "/", href)
                pu = urllib.parse.urlparse(joined)
                if pu.hostname == base_host and pu.path and pu.path not in pages_to_check:
                    if not re.search(r"\.(png|jpg|jpeg|svg|webp|ico|xml|txt|css|js|pdf|woff2?)$", pu.path, re.I):
                        pages_to_check.append(pu.path)
                        if len(pages_to_check) >= max_pages:
                            break

        is_private = any(scope.startswith(x) for x in ("/app", "/account", "/admin", "/auth"))
        is_blog_root = scope in ("/blog", "/blog/") or bool(re.match(r"^/blog/\d+/?$", scope))
        is_blog_post = scope.startswith("/blog/") and not is_blog_root and not scope.startswith("/blog/type/") and not scope.startswith("/blog/category/")
        is_help = scope.startswith("/help") or scope.startswith("/docs")

        # Charset & viewport
        if not ins.has_charset:
            add("FAIL", "head", scope, "missing_charset", "Missing <meta charset='UTF-8'>")
        if not get_meta(ins, name="viewport"):
            add("FAIL", "head", scope, "missing_viewport", "Missing <meta name='viewport'>")

        # Title (Section 5.1)
        title = ins.title
        if not title:
            add("FAIL", "meta", scope, "missing_title", "Missing <title> in raw HTML")
        else:
            titles_seen.setdefault(title, []).append(scope)
            if is_cjk_heavy(title):
                if len(title) < 8 or len(title) > 40:
                    add("WARN", "meta", scope, "title_length", f"Chinese title length {len(title)} chars (recommended 20–30): {title!r}")
            else:
                if len(title) < 15 or len(title) > 68:
                    add("WARN", "meta", scope, "title_length", f"Title length {len(title)} chars (recommended 50–60): {title!r}")
            if title.lower() in ("home", "docs", "pricing", "about", "blog", "welcome"):
                add("WARN", "meta", scope, "generic_title", f"Generic title {title!r} — include product name & value proposition")

        # Description (Section 5.2)
        descs = get_meta(ins, name="description")
        desc = descs[0] if descs else ""
        if not desc:
            add("FAIL", "meta", scope, "missing_description", "Missing <meta name='description'> in raw HTML")
        else:
            descs_seen.setdefault(desc, []).append(scope)
            if is_cjk_heavy(desc):
                if len(desc) < 25 or len(desc) > 115:
                    add("WARN", "meta", scope, "desc_length", f"Chinese description length {len(desc)} chars (recommended 70–90)")
            else:
                if len(desc) < 70 or len(desc) > 175:
                    add("WARN", "meta", scope, "desc_length", f"Description length {len(desc)} chars (recommended 140–160)")

        # No meta keywords (Section 5.3)
        if get_meta(ins, name="keywords"):
            add("WARN", "meta", scope, "meta_keywords_present", "Remove unsupported <meta name='keywords'> tag (ignored by Google since 2009)")

        # Robots meta (Section 5.4)
        robots_meta = " ".join(get_meta(ins, name="robots")).lower()
        if is_private:
            if "noindex" not in robots_meta:
                add("FAIL", "meta", scope, "private_missing_noindex", "App/account/admin page should have `noindex, nofollow`")
        else:
            if "noindex" in robots_meta:
                add("FAIL", "meta", scope, "public_noindex", f"Public page has `noindex` in meta robots ({robots_meta})")
            elif not robots_meta:
                add("WARN", "meta", scope, "missing_robots_meta", "Missing <meta name='robots' content='index, follow, max-image-preview:large, max-snippet:-1, max-video-preview:-1'>")
            elif "max-image-preview:large" not in robots_meta:
                add("WARN", "meta", scope, "robots_no_max_preview", "Consider adding `max-image-preview:large, max-snippet:-1, max-video-preview:-1` to robots meta")

        # Canonical (Section 5.5)
        canon_links = get_links(ins, "canonical")
        canonical = canon_links[0].get("href", "").strip() if canon_links else ""
        if not canonical:
            add("FAIL", "meta", scope, "missing_canonical", "Missing <link rel='canonical'> in raw HTML")
        else:
            if not canonical.startswith("https://") and not base_url.startswith("http://127.0.0.1") and not base_url.startswith("http://localhost"):
                add("FAIL", "meta", scope, "canonical_not_https", f"Canonical must be absolute HTTPS URL: {canonical}")
            if "#" in canonical or "utm_" in canonical.lower():
                add("FAIL", "meta", scope, "canonical_dirty", f"Canonical must not contain `#` or UTM params: {canonical}")
            c_path = urllib.parse.urlparse(canonical).path or "/"
            if c_path.rstrip("/") != scope.rstrip("/"):
                add("WARN", "meta", scope, "canonical_mismatch", f"Canonical path {c_path!r} differs from page path {scope!r}")

        # Icons & theme-color (Section 3, check on homepage)
        if scope == "/":
            icons = get_links(ins, "icon")
            apple_icons = get_links(ins, "apple-touch-icon")
            if not icons:
                add("WARN", "icons", scope, "missing_favicon", "Missing <link rel='icon'>")
            else:
                medias = " ".join(lk.get("media", "") for lk in icons)
                if "prefers-color-scheme: dark" not in medias:
                    add("WARN", "icons", scope, "no_dark_favicon", "Only one favicon theme detected; add light & dark SVG icons with media='(prefers-color-scheme: ...)'")
                for lk in icons[:2]:
                    ihref = lk.get("href", "").strip()
                    if ihref and not ihref.startswith("data:"):
                        ires = get(ihref)
                        if ires.status != 200:
                            add("FAIL", "icons", scope, "broken_favicon", f"Icon {ihref} returned HTTP {ires.status}")
            if not apple_icons:
                add("WARN", "icons", scope, "missing_apple_touch_icon", "Missing <link rel='apple-touch-icon'> (180x180 opaque PNG)")
            if not get_meta(ins, name="theme-color"):
                add("WARN", "icons", scope, "missing_theme_color", "Missing <meta name='theme-color'>")

        # Font preload (Section 4)
        font_preloads = [lk for lk in get_links(ins, "preload") if lk.get("as", "").lower() == "font"]
        if len(font_preloads) > 2:
            add("WARN", "perf", scope, "too_many_font_preloads", f"Preloading {len(font_preloads)} fonts competes with LCP; preload only 1–2 primary above-the-fold woff2 weights")
        for fp in font_preloads:
            href = fp.get("href", "")
            if not href.lower().split("?", 1)[0].endswith(".woff2"):
                add("FAIL", "perf", scope, "preload_non_woff2", f"Font preload must use woff2 only: {href}")
            if "crossorigin" not in fp:
                add("FAIL", "perf", scope, "preload_missing_crossorigin", f"Font preload missing `crossorigin` attribute (browser will download twice!): {href}")

        # Open Graph & Twitter Card (Section 6)
        og_type = (get_meta(ins, prop="og:type") or [""])[0]
        og_title = (get_meta(ins, prop="og:title") or [""])[0]
        og_desc = (get_meta(ins, prop="og:description") or [""])[0]
        og_url = (get_meta(ins, prop="og:url") or [""])[0]
        og_img = (get_meta(ins, prop="og:image") or [""])[0]
        og_w = (get_meta(ins, prop="og:image:width") or [""])[0]
        og_h = (get_meta(ins, prop="og:image:height") or [""])[0]
        tw_card = (get_meta(ins, name="twitter:card") or [""])[0]
        missing_og = [k for k, v in [("og:type", og_type), ("og:title", og_title), ("og:description", og_desc), ("og:url", og_url), ("og:image", og_img)] if not v]
        if missing_og:
            add("WARN", "social", scope, "missing_og", f"Missing Open Graph tags: {', '.join(missing_og)}")
        if og_url and canonical and og_url.rstrip("/") != canonical.rstrip("/"):
            add("WARN", "social", scope, "og_url_mismatch", f"og:url ({og_url}) does not match canonical ({canonical})")
        if og_img:
            og_images_seen[og_img] += 1
            if not og_img.startswith("https://") and not base_url.startswith("http://127.0.0.1") and not base_url.startswith("http://localhost"):
                add("FAIL", "social", scope, "og_image_relative", f"og:image must be an absolute HTTPS URL: {og_img}")
            if og_w and og_h and (og_w != "1200" or og_h != "630"):
                add("WARN", "social", scope, "og_image_dims", f"og:image dimensions {og_w}x{og_h} (recommended 1200x630)")
            elif not og_w or not og_h:
                add("WARN", "social", scope, "og_image_no_dims", "Add og:image:width (1200) and og:image:height (630)")
        if tw_card != "summary_large_image":
            add("WARN", "social", scope, "twitter_card", f"twitter:card is {tw_card!r} (recommended 'summary_large_image')")

        # JSON-LD (Section 7)
        schema_types: List[str] = []
        if not ins.jsonld_blocks:
            add("WARN", "schema", scope, "missing_jsonld", "No <script type='application/ld+json'> found in initial HTML")
        else:
            for idx, blk in enumerate(ins.jsonld_blocks):
                try:
                    parsed_ld = json.loads(blk)
                except Exception as e:
                    add("FAIL", "schema", scope, "invalid_jsonld", f"Invalid JSON-LD block #{idx + 1}: {e}")
                    continue
                nodes = flatten_jsonld(parsed_ld)
                for node in nodes:
                    nt = node.get("@type")
                    types = nt if isinstance(nt, list) else ([nt] if isinstance(nt, str) else [])
                    schema_types.extend(types)
                    if "aggregateRating" in node:
                        add("WARN", "schema", scope, "aggregate_rating", "JSON-LD contains `aggregateRating` — ensure it reflects real user reviews (fabricated ratings violate Google policy)")
                    if "FAQPage" in types:
                        main_ent = node.get("mainEntity", [])
                        if isinstance(main_ent, list):
                            vis_low = ins.visible_text.lower()
                            missing_q = []
                            for qobj in main_ent:
                                if isinstance(qobj, dict):
                                    qn = str(qobj.get("name", "")).strip()
                                    if qn and qn.lower() not in vis_low:
                                        missing_q.append(qn[:50])
                            if missing_q:
                                add("FAIL", "schema", scope, "faq_hidden", f"FAQPage JSON-LD questions missing from visible page text: {missing_q[:2]}")

        # Raw HTML H1, visible text & crawlable <a href> (Sections 9–10)
        if len(ins.h1s) == 0:
            add("FAIL", "html", scope, "missing_h1", "No <h1> found in raw initial HTML (possible client-only SPA render)")
        elif len(ins.h1s) > 1:
            add("WARN", "html", scope, "multiple_h1", f"Found {len(ins.h1s)} <h1> tags (prefer 1 clear H1 per page)")
        if len(ins.visible_text) < 120:
            add("FAIL", "html", scope, "thin_raw_html", f"Raw HTML visible text is only {len(ins.visible_text)} chars — crawlers without JS will see an empty shell")

        internal_hrefs: List[str] = []
        hash_routes: List[str] = []
        bad_query_links: List[str] = []
        dummy_onclick_anchors = 0
        for a in ins.anchors:
            href = a.get("href", "").strip()
            if href.startswith("#/") or "/#/" in href:
                hash_routes.append(href)
            if href == "#" and "onclick" in a:
                dummy_onclick_anchors += 1
            if re.search(r"/(blog|help|docs|news)\?(page|category|tab)=", href, re.I):
                bad_query_links.append(href)
            if href.startswith("/") and not href.startswith("//"):
                internal_hrefs.append(href)
            elif base_host and href.startswith("http"):
                if urllib.parse.urlparse(href).hostname == base_host:
                    internal_hrefs.append(urllib.parse.urlparse(href).path or "/")

        if len(internal_hrefs) == 0:
            add("FAIL", "links", scope, "no_internal_links", "0 internal <a href> links in raw HTML — crawlers cannot discover other pages")
        if hash_routes:
            add("FAIL", "links", scope, "hash_route_links", f"Hash-router links found in HTML: {hash_routes[:3]} (use real URL paths)")
        if dummy_onclick_anchors or ins.onclick_navs:
            sample = ins.onclick_navs[:2]
            add("FAIL", "links", scope, "js_only_nav", f"Detected JS-only navigation (onclick/data-href): {dummy_onclick_anchors} `<a href='#'>` + {sample}")
        if bad_query_links:
            add("WARN", "links", scope, "query_nav_links", f"Use clean path URLs instead of query routes: {bad_query_links[:3]}")

        # Script budget & image CLS/LCP hygiene (Section 11)
        if not is_private and len(ins.js_scripts) > 6:
            add("WARN", "perf", scope, "heavy_scripts", f"{len(ins.js_scripts)} non-JSON-LD <script> tags on content page (Astro static pages aim near 0)")
        missing_img_dims = 0
        missing_img_alt = 0
        first_img_lazy = False
        for idx, im in enumerate(ins.imgs):
            if idx == 0 and im.get("loading", "").lower() == "lazy":
                first_img_lazy = True
            if not im.get("width") or not im.get("height"):
                missing_img_dims += 1
            if "alt" not in im:
                missing_img_alt += 1
        if first_img_lazy:
            add("WARN", "perf", scope, "first_img_lazy", "First <img> has loading='lazy' — hurts LCP if above the fold")
        if missing_img_dims:
            add("WARN", "perf", scope, "img_missing_dims", f"{missing_img_dims} <img> tag(s) missing width/height attributes (causes CLS)")
        if missing_img_alt:
            add("WARN", "html", scope, "img_missing_alt", f"{missing_img_alt} <img> tag(s) missing alt attribute")

        # Blog checks (Section 12)
        if is_blog_root:
            post_links = [h for h in internal_hrefs if h.startswith("/blog/") and not re.match(r"^/blog/\d+/?$", h)]
            if not post_links:
                add("FAIL", "blog", scope, "blog_no_post_links", "/blog/ feed has no <a href='/blog/...'> article links in raw HTML")
            rss_links = [lk for lk in get_links(ins, "alternate") if "rss" in lk.get("type", "").lower()]
            if not rss_links:
                add("WARN", "blog", scope, "blog_no_rss_link", "Missing <link rel='alternate' type='application/rss+xml' href='/rss.xml'>")
            elif not rss_checked:
                rss_checked = True
                rhref = rss_links[0].get("href", "/rss.xml")
                rres = get(rhref)
                if rres.status != 200:
                    add("FAIL", "blog", scope, "rss_broken", f"RSS feed {rhref} returned HTTP {rres.status}")
                else:
                    add("PASS", "blog", rhref, "rss_ok", f"RSS feed reachable (HTTP 200)")
        if is_blog_post:
            if og_type != "article":
                add("WARN", "blog", scope, "post_og_type", f"Blog post og:type is {og_type!r} (should be 'article')")
            if not get_meta(ins, prop="article:published_time"):
                add("WARN", "blog", scope, "post_no_published_time", "Blog post missing `article:published_time` meta")
            if not any(t in ("BlogPosting", "Article", "NewsArticle", "TechArticle") for t in schema_types):
                add("WARN", "blog", scope, "post_no_schema", "Blog post missing `BlogPosting` / `Article` JSON-LD")
            if ins.has_canvas and not ins.has_table and not ins.has_svg:
                add("WARN", "blog", scope, "canvas_without_html_data", "Post uses <canvas> chart without readable <table> or inline <svg> fallback")

        # Help checks (Section 13)
        if is_help:
            prefix = "/help/" if scope.startswith("/help") else "/docs/"
            sibling_docs = {h.split("#", 1)[0] for h in internal_hrefs if h.startswith(prefix) and h.rstrip("/") != scope.rstrip("/")}
            if len(sibling_docs) < 3:
                add("WARN", "help", scope, "help_weak_sidebar", f"Only {len(sibling_docs)} sibling `{prefix}` <a href> link(s) in raw HTML — render full Help sidebar tree in initial HTML")
            else:
                add("PASS", "help", scope, "help_sidebar_ok", f"Raw HTML contains {len(sibling_docs)} sibling `{prefix}` sidebar/doc links")
            has_bc_nav = any("breadcrumb" in lbl.lower() for lbl in ins.nav_aria_labels)
            if "BreadcrumbList" not in schema_types and not has_bc_nav:
                add("WARN", "help", scope, "help_no_breadcrumb", "Help page missing Breadcrumb nav and BreadcrumbList JSON-LD")

        audited_summaries.append({
            "path": scope,
            "status": pd.status,
            "title": title,
            "h1Count": len(ins.h1s),
            "internalLinks": len(internal_hrefs),
            "jsScripts": len(ins.js_scripts),
            "jsonLdTypes": sorted(set(schema_types)),
        })

    # Cross-page checks
    for t, scopes in titles_seen.items():
        if len(scopes) > 1:
            add("FAIL", "site", ", ".join(scopes[:4]), "duplicate_title", f"Duplicate <title> across {len(scopes)} pages: {t!r}")
    for d, scopes in descs_seen.items():
        if len(scopes) > 1:
            add("WARN", "site", ", ".join(scopes[:4]), "duplicate_description", f"Duplicate meta description across {len(scopes)} pages")
    if len(audited_summaries) >= 3:
        for img, cnt in og_images_seen.items():
            if cnt == len(audited_summaries):
                add("WARN", "social", "site", "shared_og_image", f"All {cnt} audited pages share the exact same og:image ({img}) — consider unique images for key pages/posts")

    counts = Counter(f.severity for f in findings)
    return {
        "target": target,
        "baseUrl": base_url,
        "mode": "local-dir" if is_local else "live-url",
        "pagesAudited": len(audited_summaries),
        "counts": {"fail": counts["FAIL"], "warn": counts["WARN"], "pass": counts["PASS"]},
        "pages": audited_summaries,
        "findings": [asdict(f) for f in findings],
    }


def print_report(rep: Dict[str, Any]) -> None:
    c = rep["counts"]
    print(f"# Static SEO Audit: {rep['target']} ({rep['mode']}, {rep['pagesAudited']} page(s))")
    print(f"Summary: FAIL={c['fail']} | WARN={c['warn']} | PASS={c['pass']}\n")

    print("## Pages Audited")
    print("path | status | h1 | links | scripts | json-ld | title")
    for p in rep["pages"]:
        ld = ",".join(p["jsonLdTypes"]) or "-"
        print(f"{p['path']} | {p['status']} | {p['h1Count']} | {p['internalLinks']} | {p['jsScripts']} | {ld} | {p['title'][:48]}")

    for sev in ("FAIL", "WARN", "PASS"):
        items = [f for f in rep["findings"] if f["severity"] == sev]
        if not items:
            continue
        print(f"\n## {sev} ({len(items)})")
        for f in items:
            print(f"- [{f['category']}] ({f['scope']}) {f['code']}: {f['message']}")


def main() -> int:
    ap = argparse.ArgumentParser(description="Audit static site HTML against the SiteMoment/CraftSail SEO spec.")
    ap.add_argument("target", help="Live/local URL (https://... or http://127.0.0.1:4321) OR local build dir (./dist)")
    ap.add_argument("--base-url", default="", help="Canonical base URL when auditing a local static directory (e.g. https://example.com)")
    ap.add_argument("--pages", nargs="*", default=[], help="Explicit paths to audit (e.g. / /pricing /blog/ /help/)")
    ap.add_argument("--max-pages", type=int, default=12, help="Maximum pages to audit (default 12)")
    ap.add_argument("--json", action="store_true", help="Output compact JSON instead of Markdown")
    args = ap.parse_args()

    rep = audit_site(args.target, args.base_url, args.pages, max(1, min(args.max_pages, 50)))
    if args.json:
        print(json.dumps(rep, ensure_ascii=False, indent=2))
    else:
        print_report(rep)
    return 1 if rep["counts"]["fail"] > 0 else 0


if __name__ == "__main__":
    sys.exit(main())
