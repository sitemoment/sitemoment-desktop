import { useLayoutEffect, useMemo, useRef, useState, type ReactNode } from "react";
import Markdown from "react-markdown";
import remarkGfm from "remark-gfm";
import { Icon } from "../components/ui";
import { lang, t } from "../app/i18n";

// The help center is the same Markdown as docs/outreach/help/ (English) and docs/outreach/help/<lang>/ (zh, ja, ko),
// bundled at build time. Articles missing in the current language fall back to English.
const source = import.meta.glob("../../../../docs/outreach/help/*.md", { query: "?raw", import: "default", eager: true }) as Record<string, string>;
const translated = import.meta.glob("../../../../docs/outreach/help/{zh,ja,ko}/*.md", { query: "?raw", import: "default", eager: true }) as Record<string, string>;
// Headings get GitHub-style ids, so links like 06-mail.md#connect-a-mailbox land on them. Links
// use the English ids; a translated heading takes the id of the English one in the same place.
const slug = (text: string) =>
  text
    .trim()
    .toLowerCase()
    .replace(/[^\p{L}\p{N}\s-]/gu, "")
    .replace(/\s+/g, "-");
/** The article's headings outside code blocks, by source line (1-based, as remark counts). */
function headings(text: string) {
  const found: { line: number; text: string }[] = [];
  let fence = false;
  text.split("\n").forEach((line, i) => {
    if (/^\s*(```|~~~)/.test(line)) fence = !fence;
    const m = !fence && line.match(/^#{1,6}\s+(.+?)\s*#*\s*$/);
    if (m) found.push({ line: i + 1, text: m[1] });
  });
  return found;
}
const topics = Object.entries(source)
  .map(([path, english]) => {
    const file = path.split("/").pop()!;
    const text = (lang !== "en" && translated[`../../../../docs/outreach/help/${lang}/${file}`]) || english;
    const ids = headings(english).map((h) => slug(h.text));
    const lines = new Map(headings(text).map((h, i) => [h.line, ids[i] || slug(h.text)]));
    return { file, title: text.match(/^#\s+(.+)$/m)?.[1] || file, text, ids: lines };
  })
  .sort((a, b) => a.file.localeCompare(b.file));

/** Articles other pages open directly, e.g. the mailbox setup guide when no mailbox is connected. */
export const helpArticles = { mail: "06-mail.md" };

export function HelpPage({ openUrl, initial = "" }: { openUrl: (url: string) => void; initial?: string }) {
  const [initialFile, initialHash = ""] = initial.split("#");
  // The article and the heading to show; `at` makes the same link scroll again.
  const [place, setPlace] = useState({ file: topics.some((t) => t.file === initialFile) ? initialFile : topics[0]?.file || "", hash: initialHash, at: 0 });
  const current = place.file;
  const go = (file: string, hash = "") => setPlace({ file, hash, at: Date.now() });
  const body = useRef<HTMLElement>(null);
  // A new article starts at its top, or at the heading the link named.
  useLayoutEffect(() => {
    const article = body.current;
    if (!article) return;
    const target = place.hash ? article.querySelector<HTMLElement>(`[id="${CSS.escape(decodeURIComponent(place.hash))}"]`) : null;
    if (target) target.scrollIntoView({ block: "start" });
    else article.scrollTop = 0;
  }, [place]);
  const [query, setQuery] = useState("");
  const shown = useMemo(
    () => topics.filter((t) => !query.trim() || t.text.toLowerCase().includes(query.trim().toLowerCase())),
    [query],
  );
  const topic = topics.find((t) => t.file === current) || topics[0];
  return (
    <div className="help">
      <aside className="help-side">
        <div className="search-inline">
          <Icon name="search" size={14} />
          <input aria-label={t("Search help")} placeholder={t("Search help…")} value={query} onChange={(e) => setQuery(e.target.value)} />
        </div>
        <nav aria-label={t("Help contents")}>
          {shown.map((t) => (
            <button key={t.file} className={`nav ${t.file === topic?.file ? "on" : ""}`} onClick={() => go(t.file)}>
              <span className="nav-label">{t.title}</span>
            </button>
          ))}
          {!shown.length && <p className="faint small pad">{t("Nothing found.")}</p>}
        </nav>
      </aside>
      <article className="help-body markdown" ref={body}>
        {topic && (
          <Markdown
            remarkPlugins={[remarkGfm]}
            components={{
              ...Object.fromEntries(
                (["h1", "h2", "h3", "h4", "h5", "h6"] as const).map((Tag) => [
                  Tag,
                  ({ node, children }: { node?: { position?: { start: { line: number } } }; children?: ReactNode }) => (
                    <Tag id={topic.ids.get(node?.position?.start.line ?? 0)}>{children}</Tag>
                  ),
                ]),
              ),
              a: ({ href = "", children }) => {
                const [file, hash = ""] = href.split("#");
                if (!file && hash) return <button onClick={() => go(topic.file, hash)}>{children}</button>;
                const target = topics.find((t) => file.endsWith(t.file));
                if (target) return <button onClick={() => go(target.file, hash)}>{children}</button>;
                if (/^https?:\/\//.test(href)) return <button onClick={() => openUrl(href)}>{children}</button>;
                return <span>{children}</span>;
              },
              img: () => null,
            }}
          >
            {topic.text}
          </Markdown>
        )}
      </article>
    </div>
  );
}
