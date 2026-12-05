// SPDX-License-Identifier: AGPL-3.0-or-later

// Package backlinks provides the curated cold-start high-DR directory catalog
// (Top 20 directories for new zero-DR sites), per-site submission kit, progress
// tracking, and live HTML backlink verification (dofollow/nofollow detection).
package backlinks

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"

	"golang.org/x/net/html"
)

// Status tracks a directory submission lifecycle for one site.
type Status string

const (
	StatusTodo      Status = "todo"
	StatusSubmitted Status = "submitted"
	StatusLive      Status = "live"
	StatusSkipped   Status = "skipped"
)

// DirectoryEntry represents one target backlink directory or custom link item.
type DirectoryEntry struct {
	ID          string `json:"id"`
	Rank        int    `json:"rank"`
	Name        string `json:"name"`
	Domain      string `json:"domain"`
	DR          int    `json:"dr"`
	Tier        int    `json:"tier"`        // 1=权威底座, 2=SaaS/AI主力, 3=高通过率独立目录
	LinkType    string `json:"linkType"`    // "dofollow" | "nofollow" | "mixed"
	Cost        string `json:"cost"`        // "free" | "freemium"
	Category    string `json:"category"`    // e.g. "评价平台", "SaaS目录", "AI工具"
	SubmitURL   string `json:"submitUrl"`   // direct submission or claim page
	Tip         string `json:"tip"`         // practical submission tip
	Custom      bool   `json:"custom"`      // true when added by user
	Status      Status `json:"status"`      // todo | submitted | live | skipped
	ListingURL  string `json:"listingUrl"`  // live profile / listing URL after submission
	SubmittedAt int64  `json:"submittedAt"` // unix seconds
	UpdatedAt   int64  `json:"updatedAt"`   // unix seconds
	Notes       string `json:"notes"`
	// Live verification metadata
	CheckHTTP   int    `json:"checkHttp"`
	CheckFound  bool   `json:"checkFound"`
	CheckRel    string `json:"checkRel"`    // "dofollow" | "nofollow" | ""
	CheckAnchor string `json:"checkAnchor"` // matched anchor text
	CheckError  string `json:"checkError"`
	CheckedAt   int64  `json:"checkedAt"`
}

// SubmissionKit stores reusable product copy for a site so founders can copy-paste
// across all 20 directories in minutes instead of retyping each form.
type SubmissionKit struct {
	ProductName      string `json:"productName"`
	SiteURL          string `json:"siteUrl"`
	Tagline          string `json:"tagline"`
	ShortDescription string `json:"shortDescription"`
	LongDescription  string `json:"longDescription"`
	Categories       string `json:"categories"`
	ContactEmail     string `json:"contactEmail"`
	Pricing          string `json:"pricing"`
	LogoURL          string `json:"logoUrl"`
}

// SiteBacklinks is the full per-site backlink workspace snapshot.
type SiteBacklinks struct {
	SiteID  int64            `json:"siteId"`
	Host    string           `json:"host"`
	Kit     SubmissionKit    `json:"kit"`
	Items   []DirectoryEntry `json:"items"`
	Summary Summary          `json:"summary"`
}

// Summary aggregates progress counters for quick display.
type Summary struct {
	Total          int `json:"total"`
	BuiltinTotal   int `json:"builtinTotal"`
	Todo           int `json:"todo"`
	Submitted      int `json:"submitted"`
	Live           int `json:"live"`
	Skipped        int `json:"skipped"`
	VerifiedLive   int `json:"verifiedLive"`
	VerifiedFollow int `json:"verifiedFollow"`
}

// Top20Directories returns the ordered cold-start catalog of the 20 highest-value
// directories to submit first when a new site has DR 0 and zero traffic.
func Top20Directories() []DirectoryEntry {
	return []DirectoryEntry{
		{
			ID: "trustpilot", Rank: 1, Name: "Trustpilot", Domain: "trustpilot.com", DR: 93, Tier: 1,
			LinkType: "nofollow", Cost: "free", Category: "评价平台",
			SubmitURL: "https://business.trustpilot.com/signup",
			Tip:       "注册免费 Business 账号认领域名，补全官网链接与简介，建立品牌实体信任信号。",
			Status:    StatusTodo,
		},
		{
			ID: "sourceforge", Rank: 2, Name: "SourceForge", Domain: "sourceforge.net", DR: 92, Tier: 1,
			LinkType: "dofollow", Cost: "free", Category: "软件目录",
			SubmitURL: "https://sourceforge.net/software/vendors/new/",
			Tip:       "走 SaaS / Software 目录提交流程（不限于开源），通过后带高权重官网外链与分类页曝光。",
			Status:    StatusTodo,
		},
		{
			ID: "crunchbase", Rank: 3, Name: "Crunchbase", Domain: "crunchbase.com", DR: 91, Tier: 1,
			LinkType: "nofollow", Cost: "free", Category: "商业数据库",
			SubmitURL: "https://www.crunchbase.com/add-new",
			Tip:       "创建 Organization 公司/产品档案，填入官网 URL、社交链接与定位，Google 知识图谱强信号。",
			Status:    StatusTodo,
		},
		{
			ID: "g2", Rank: 4, Name: "G2", Domain: "g2.com", DR: 91, Tier: 1,
			LinkType: "nofollow", Cost: "free", Category: "软件评测",
			SubmitURL: "https://sell.g2.com/create-a-profile",
			Tip:       "免费创建厂商/产品主页，尽量邀请 2–3 位早期用户留真实评价，词库容易排进 Google 首页。",
			Status:    StatusTodo,
		},
		{
			ID: "indiehackers", Rank: 5, Name: "Indie Hackers", Domain: "indiehackers.com", DR: 82, Tier: 1,
			LinkType: "mixed", Cost: "free", Category: "独立开发者",
			SubmitURL: "https://www.indiehackers.com/products/new",
			Tip:       "先建 Product Page 挂官网链接，再发一篇透明的冷启动复盘帖引流并拿自然索引。",
			Status:    StatusTodo,
		},
		{
			ID: "saashub", Rank: 6, Name: "SaaSHub", Domain: "saashub.com", DR: 76, Tier: 2,
			LinkType: "dofollow", Cost: "free", Category: "SaaS 目录",
			SubmitURL: "https://www.saashub.com/services/submit",
			Tip:       "提交时填 3–5 个准确竞品（Alternatives），审核快，经常被 Google 收录到竞品替代词页面。",
			Status:    StatusTodo,
		},
		{
			ID: "stackshare", Rank: 7, Name: "StackShare", Domain: "stackshare.io", DR: 77, Tier: 2,
			LinkType: "dofollow", Cost: "free", Category: "技术栈目录",
			SubmitURL: "https://stackshare.io/submit",
			Tip:       "适合开发者/效率/AI 工具，顺手建一个自家产品的 Tech Stack 关联工具页提升内链权重。",
			Status:    StatusTodo,
		},
		{
			ID: "startupranking", Rank: 8, Name: "Startup Ranking", Domain: "startupranking.com", DR: 76, Tier: 2,
			LinkType: "dofollow", Cost: "free", Category: "创业榜单",
			SubmitURL: "https://www.startupranking.com/login",
			Tip:       "免费提交创业项目档案（需注册后点 Add Startup），过审周期通常 1–2 周，带权重外链。",
			Status:    StatusTodo,
		},
		{
			ID: "peerlist", Rank: 9, Name: "Peerlist", Domain: "peerlist.io", DR: 68, Tier: 2,
			LinkType: "dofollow", Cost: "free", Category: "创作者发布",
			SubmitURL: "https://peerlist.io/launchpad",
			Tip:       "每周 Launchpad 免费发布项目，页面权重高、谷歌收录极快，还能带第一批开发者种子用户。",
			Status:    StatusTodo,
		},
		{
			ID: "futuretools", Rank: 10, Name: "FutureTools", Domain: "futuretools.io", DR: 74, Tier: 2,
			LinkType: "dofollow", Cost: "free", Category: "AI 工具目录",
			SubmitURL: "https://www.futuretools.io/submit-a-tool",
			Tip:       "知名 AI/效率工具导航站，免费提交，选准标签与清晰英文一句话简介通过率更高。",
			Status:    StatusTodo,
		},
		{
			ID: "getlatka", Rank: 11, Name: "GetLatka", Domain: "getlatka.com", DR: 72, Tier: 2,
			LinkType: "dofollow", Cost: "free", Category: "SaaS 数据库",
			SubmitURL: "https://getlatka.com/add-company",
			Tip:       "提交 SaaS 公司档案页，结构化字段丰富，容易被搜索引擎抓取并增加品牌词曝光。",
			Status:    StatusTodo,
		},
		{
			ID: "foundrlist", Rank: 12, Name: "FoundrList", Domain: "foundrlist.com", DR: 45, Tier: 3,
			LinkType: "dofollow", Cost: "freemium", Category: "独立产品目录",
			SubmitURL: "https://foundrlist.com/submit",
			Tip:       "独立创始人产品目录，提交简单，适合新站快速铺第一批自然 Dofollow 外链。",
			Status:    StatusTodo,
		},
		{
			ID: "sideprojectors", Rank: 13, Name: "SideProjectors", Domain: "sideprojectors.com", DR: 58, Tier: 3,
			LinkType: "dofollow", Cost: "free", Category: "副业项目社区",
			SubmitURL: "https://www.sideprojectors.com/project/submit",
			Tip:       "选择 Showcase（仅展示不出售），附上高清首屏截图与官网链接，老牌站点权重稳定。",
			Status:    StatusTodo,
		},
		{
			ID: "crowdreviews", Rank: 14, Name: "CrowdReviews", Domain: "crowdreviews.com", DR: 67, Tier: 3,
			LinkType: "dofollow", Cost: "free", Category: "评测目录",
			SubmitURL: "https://www.crowdreviews.com/add-product",
			Tip:       "免费提交软件/在线服务档案，选对细分行业榜单可获得稳定的分类页外链。",
			Status:    StatusTodo,
		},
		{
			ID: "sitelike", Rank: 15, Name: "SiteLike", Domain: "sitelike.org", DR: 64, Tier: 3,
			LinkType: "nofollow", Cost: "free", Category: "相似网站目录",
			SubmitURL: "https://www.sitelike.org/add.aspx",
			Tip:       "输入域名快速提交，自动关联同类竞品网站，帮助新站加快爬虫发现与关联语境。",
			Status:    StatusTodo,
		},
		{
			ID: "promoteproject", Rank: 16, Name: "PromoteProject", Domain: "promoteproject.com", DR: 52, Tier: 3,
			LinkType: "dofollow", Cost: "free", Category: "项目推广",
			SubmitURL: "https://www.promoteproject.com/submit",
			Tip:       "专门面向独立开发者的免费推广站，支持写较长介绍并嵌入目标着陆页链接。",
			Status:    StatusTodo,
		},
		{
			ID: "indielaunch", Rank: 17, Name: "IndieLaunch", Domain: "indielaunch.io", DR: 42, Tier: 3,
			LinkType: "dofollow", Cost: "freemium", Category: "新品发布",
			SubmitURL: "https://indielaunch.io/submit",
			Tip:       "独立产品发布清单，准备一张 1200×630 OG 封面图和英文短介绍即可快速提交。",
			Status:    StatusTodo,
		},
		{
			ID: "saasbrowser", Rank: 18, Name: "SaaS Browser", Domain: "saasbrowser.com", DR: 48, Tier: 3,
			LinkType: "dofollow", Cost: "freemium", Category: "SaaS 目录",
			SubmitURL: "https://saasbrowser.com/en/submit-your-saas/",
			Tip:       "免费档即可入库，按使用场景和目标受众填写功能亮点，方便长尾词检索。",
			Status:    StatusTodo,
		},
		{
			ID: "scoutforge", Rank: 19, Name: "ScoutForge", Domain: "scoutforge.net", DR: 44, Tier: 3,
			LinkType: "dofollow", Cost: "freemium", Category: "工具测评目录",
			SubmitURL: "https://scoutforge.net/submit/",
			Tip:       "专注新锐工具和独立 SaaS 测评，提供清晰的官网链接与核心卖点容易过审。",
			Status:    StatusTodo,
		},
		{
			ID: "toolradar", Rank: 20, Name: "Toolradar", Domain: "toolradar.com", DR: 54, Tier: 3,
			LinkType: "dofollow", Cost: "free", Category: "软件发现",
			SubmitURL: "https://toolradar.com/submit-tool",
			Tip:       "欧洲/英文市场软件发现平台，支持免费提交，补充定价和替代竞品信息效果更好。",
			Status:    StatusTodo,
		},
	}
}

// ComputeSummary calculates progress stats across entries.
func ComputeSummary(items []DirectoryEntry) Summary {
	var s Summary
	s.Total = len(items)
	for _, it := range items {
		if !it.Custom {
			s.BuiltinTotal++
		}
		switch it.Status {
		case StatusSubmitted:
			s.Submitted++
		case StatusLive:
			s.Live++
		case StatusSkipped:
			s.Skipped++
		default:
			s.Todo++
		}
		if it.CheckFound {
			s.VerifiedLive++
			if it.CheckRel == "dofollow" {
				s.VerifiedFollow++
			}
		}
	}
	return s
}

// VerifyResult captures a live HTTP/HTML inspection of a directory listing page.
type VerifyResult struct {
	HTTPStatus int
	Found      bool
	Rel        string // "dofollow" | "nofollow" | ""
	Anchor     string
	Error      string
}

// VerifyBacklink fetches listingURL and inspects all <a href> links to see if
// any link points to targetHost (ignoring www.) and whether it is dofollow or nofollow.
func VerifyBacklink(ctx context.Context, client *http.Client, listingURL, targetHost string) VerifyResult {
	listingURL = strings.TrimSpace(listingURL)
	if listingURL == "" {
		return VerifyResult{Error: "请先填写已上线的目录页面链接"}
	}
	if !strings.HasPrefix(listingURL, "http://") && !strings.HasPrefix(listingURL, "https://") {
		listingURL = "https://" + listingURL
	}
	if client == nil {
		client = http.DefaultClient
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, listingURL, nil)
	if err != nil {
		return VerifyResult{Error: err.Error()}
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36")
	req.Header.Set("Accept", "text/html,application/xhtml+xml")

	resp, err := client.Do(req)
	if err != nil {
		return VerifyResult{Error: err.Error()}
	}
	defer resp.Body.Close()

	res := VerifyResult{HTTPStatus: resp.StatusCode}
	if resp.StatusCode < 200 || resp.StatusCode >= 400 {
		res.Error = "页面返回 HTTP " + resp.Status
		return res
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		res.Error = err.Error()
		return res
	}
	found, rel, anchor := InspectHTMLBacklink(string(body), targetHost)
	res.Found = found
	res.Rel = rel
	res.Anchor = anchor
	if !found {
		res.Error = "页面可访问，但未在 HTML 中检测到指向 " + targetHost + " 的外链（可能为 JS 渲染或尚未通过审核）"
	}
	return res
}

// InspectHTMLBacklink parses HTML and checks for any <a href> pointing to targetHost.
// If multiple matching links exist, it prefers a dofollow link over a nofollow one.
func InspectHTMLBacklink(htmlBody, targetHost string) (found bool, rel string, anchor string) {
	want := bareHost(targetHost)
	if want == "" {
		return false, "", ""
	}
	doc, err := html.Parse(strings.NewReader(htmlBody))
	if err != nil {
		return false, "", ""
	}
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "a" {
			var href, relAttr string
			for _, a := range n.Attr {
				switch strings.ToLower(a.Key) {
				case "href":
					href = strings.TrimSpace(a.Val)
				case "rel":
					relAttr = strings.ToLower(a.Val)
				}
			}
			if hrefMatchesHost(href, want) {
				isNoFollow := strings.Contains(relAttr, "nofollow") || strings.Contains(relAttr, "ugc") || strings.Contains(relAttr, "sponsored")
				linkRel := "dofollow"
				if isNoFollow {
					linkRel = "nofollow"
				}
				txt := strings.Join(strings.Fields(extractText(n)), " ")
				if !found || (rel == "nofollow" && linkRel == "dofollow") {
					found = true
					rel = linkRel
					anchor = txt
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return found, rel, anchor
}

func bareHost(h string) string {
	h = strings.TrimSpace(strings.ToLower(h))
	h = strings.TrimPrefix(h, "https://")
	h = strings.TrimPrefix(h, "http://")
	h = strings.Split(h, "/")[0]
	h = strings.Split(h, ":")[0]
	return strings.TrimPrefix(h, "www.")
}

func hrefMatchesHost(href, wantBare string) bool {
	if href == "" {
		return false
	}
	u, err := url.Parse(href)
	if err != nil {
		return false
	}
	h := bareHost(u.Hostname())
	if h == wantBare || strings.HasSuffix(h, "."+wantBare) {
		return true
	}
	// Some directories wrap outbound links in redirect query params (?url=https://...).
	for _, vals := range u.Query() {
		for _, v := range vals {
			if strings.Contains(strings.ToLower(v), wantBare) {
				if inner, err := url.Parse(v); err == nil && bareHost(inner.Hostname()) == wantBare {
					return true
				}
			}
		}
	}
	return false
}

func extractText(n *html.Node) string {
	if n.Type == html.TextNode {
		return n.Data
	}
	var b strings.Builder
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		b.WriteString(extractText(c))
		b.WriteByte(' ')
	}
	return b.String()
}
