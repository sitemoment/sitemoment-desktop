# SEO 落地完整规范（参考手册）

本手册配套 `SKILL.md` 与 `scripts/audit_seo.py`，作为按需查阅的完整模板与细则（来源：craftsail.com 落地实战总结）。

## 1. 哪些页该被收录

| 页面类型 | 产品站 | 聚合 / 数据门户 | 做法 |
| --- | --- | --- | --- |
| 首页 | 品牌 + 品类 | 品牌 + 品类 | 独立 title；Organization / WebSite |
| 定价 | `/pricing` | 通常没有 | 价格写在正文，JSON-LD 和页面上一致 |
| Blog | `/blog/` feed 流 + `/blog/{slug}`，固定更新 | 只有本站数据和观点才发 | 列表倒序分页；文章带图表，结构按类型区分；转载不算 |
| Help | `/help/{path}` + sidebar | `/about/`、来源说明、隐私 | 一篇一个 URL；sidebar 的整棵树都在源码里 |
| App | `/app/`、`/account/`、`/api/` | 同左 | `noindex`，写进 `robots.txt` |
| 导航 | 侧栏、页脚、面包屑 | 筛选控件也要是链接 | 全部 `<a href>` |

## 2. 标准 `<head>` 模板

```html
<meta charset="UTF-8" />
<meta name="viewport" content="width=device-width, initial-scale=1" />
<meta name="theme-color" content="#faf9f5" />
<meta name="application-name" content="Acme" />
<meta name="apple-mobile-web-app-title" content="Acme" />
<title>Acme — invoice API for SaaS</title>
<meta name="description" content="Create, send, and reconcile invoices from your app." />
<meta name="robots" content="index, follow, max-image-preview:large, max-snippet:-1, max-video-preview:-1" />
<link rel="canonical" href="https://example.com/" />
<link rel="icon" href="/favicon.svg?v=2" type="image/svg+xml" media="(prefers-color-scheme: light)" />
<link rel="icon" href="/favicon-dark.svg?v=2" type="image/svg+xml" media="(prefers-color-scheme: dark)" />
<link rel="apple-touch-icon" href="/apple-touch-icon.png" />
<link rel="preload" href="/_astro/font-latin-wght-normal.woff2" as="font" type="font/woff2" crossorigin />
<link rel="alternate" type="application/rss+xml" title="Acme Blog" href="/rss.xml" />
<meta property="og:type" content="website" />
<meta property="og:locale" content="en_US" />
<meta property="og:site_name" content="Acme" />
<meta property="og:title" content="Acme — invoice API for SaaS" />
<meta property="og:description" content="Create, send, and reconcile invoices from your app." />
<meta property="og:url" content="https://example.com/" />
<meta property="og:image" content="https://example.com/og.png" />
<meta property="og:image:width" content="1200" />
<meta property="og:image:height" content="630" />
<meta property="og:image:alt" content="Acme invoice API" />
<meta name="twitter:card" content="summary_large_image" />
```

## 3. JSON-LD `@graph` 模板

```json
{
  "@context": "https://schema.org",
  "@graph": [
    {
      "@type": "Organization",
      "@id": "https://example.com/#organization",
      "name": "Acme",
      "url": "https://example.com",
      "logo": "https://example.com/logo.png",
      "sameAs": ["https://github.com/acme/acme"]
    },
    {
      "@type": "WebSite",
      "@id": "https://example.com/#website",
      "url": "https://example.com/",
      "name": "Acme",
      "publisher": { "@id": "https://example.com/#organization" }
    }
  ]
}
```

每类页面的 JSON-LD 对应：
- `/`：`Organization` + `WebSite` + `SoftwareApplication`（聚合/目录站用 `DataCatalog` / `CollectionPage`）
- `/pricing`：价格写在正文且与 schema 一致
- `/help/{path}`：`TechArticle` / `FAQPage` + `BreadcrumbList`（内页用 `@id` 引用 `#organization`）
- `/blog/{slug}`：`BlogPosting`（`og:type=article` + `article:published_time` + `image`）
- 工具页：`WebApplication`（免费写 `"0"`）
- 聚合列表 `ItemList`：`url` 指向**原文地址**，不做采集薄页；无真实评价不写 `aggregateRating`

## 4. `robots.txt`、`sitemap.xml`、`llms.txt`

### `robots.txt`
```txt
User-agent: *
Allow: /
Disallow: /account/
Disallow: /admin/
Disallow: /auth/
Disallow: /api/

Sitemap: https://example.com/sitemap-index.xml
```

### `llms.txt`（注意带 `s`，遵循 llmstxt.org）
```md
# Acme

> Invoice API for SaaS.

## Start here
- [Home](https://example.com/): what this is
- [Pricing](https://example.com/pricing): plans and limits
- [Help](https://example.com/help/getting-started): install and first request
- [Blog](https://example.com/blog/): data posts and guides

## Optional
- [GitHub](https://github.com/acme/acme)
- [Privacy](https://example.com/privacy)
```

## 5. Astro 架构、Blog Feed 与 Help Sidebar 模板

### `astro.config.mjs`
```js
import { defineConfig } from 'astro/config';
import sitemap from '@astrojs/sitemap';

export default defineConfig({
  site: 'https://example.com',
  prefetch: { prefetchAll: true },
  integrations: [sitemap()],
});
```

### Blog 分页 Feed (`src/pages/blog/[...page].astro`)
```astro
---
import { getPosts } from '../../lib/posts';
import PostCard from '../../components/PostCard.astro';

export async function getStaticPaths({ paginate }) {
  return paginate(await getPosts(), { pageSize: 20 });
}
const { page } = Astro.props;
---
<ol class="feed">
  {page.data.map((post) => <li><PostCard post={post} /></li>)}
</ol>
<nav aria-label="分页">
  {page.url.prev && <a href={page.url.prev} rel="prev">更新的文章</a>}
  {page.url.next && <a href={page.url.next} rel="next">更早的文章</a>}
</nav>
```

### Blog 文章三类结构区分
- **数据 / 日报**：一句话结论 → HTML 图表（内联 `<svg>` 或 `<img>` + `<figure>/<figcaption>`）→ `<table>` 数字表 → 变化对比
- **教程**：每步一个 `<h2>`，命令放 `<pre>`
- **对比**：对照表（每列一个产品、每行一项）

### Help 侧栏 (`src/components/HelpSidebar.astro`)
```astro
---
import { getCollection } from 'astro:content';

const docs = (await getCollection('help')).sort((a, b) => a.data.order - b.data.order);
const groups = Object.groupBy(docs, (doc) => doc.data.group);
const current = Astro.url.pathname;
---
<nav aria-label="Help">
  <a href="/help">Help Center</a>
  {Object.entries(groups).map(([group, items]) => (
    <details open>
      <summary>{group}</summary>
      {items.map((doc) => {
        const href = `/help/${doc.id}`;
        return <a href={href} aria-current={href === current ? 'page' : undefined}>{doc.data.title}</a>;
      })}
    </details>
  ))}
</nav>
```

验收命令：
```bash
curl -s https://example.com/blog/ | grep -c '<script'
curl -sL https://example.com/help/getting-started/install | grep 'href="/help/'
```
