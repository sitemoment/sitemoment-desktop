import { useEffect, useId, useMemo, useRef, useState } from "react";
import { hasSources } from "../site-sources";
import type { Site, SiteHealth, SyncStatus } from "../types";
import type { Tab, TabTarget } from "../tabs";
import { sameTarget } from "../tabs";

export function SitePicker({
  mode,
  sites,
  tabs,
  scores,
  statuses,
  onPick,
  onClose,
  onAdd,
  onManage,
}: {
  mode: "open" | "replace";
  sites: Site[];
  tabs: Tab[];
  scores: Record<number, SiteHealth>;
  statuses: Record<number, SyncStatus>;
  onPick: (target: TabTarget) => void;
  onClose: () => void;
  onAdd: () => void;
  onManage: () => void;
}) {
  const [search, setSearch] = useState("");
  const [index, setIndex] = useState(0);
  const input = useRef<HTMLInputElement>(null);
  const root = useRef<HTMLDivElement>(null);
  const id = useId();
  const title = mode === "open" ? "打开站点" : "更换当前标签站点";
  const options = useMemo(
    () =>
      [
        { target: { kind: "all" } as TabTarget, label: "全部站点", site: null },
        ...sites.map((site) => ({ target: { kind: "site", siteId: site.id } as TabTarget, label: site.host, site })),
      ].filter((o) => o.label.toLowerCase().includes(search.trim().toLowerCase())),
    [sites, search],
  );
  useEffect(() => {
    const previous = document.activeElement as HTMLElement | null;
    input.current?.focus();
    return () => {
      if (previous?.isConnected) previous.focus();
    };
  }, []);
  useEffect(() => {
    document.getElementById(`${id}-${index}`)?.scrollIntoView?.({ block: "nearest" });
  }, [id, index]);
  return (
    <div
      className="picker-backdrop"
      onMouseDown={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
    >
      <div
        className={"site-picker " + mode}
        ref={root}
        role="dialog"
        aria-modal="true"
        aria-label={title}
        onKeyDown={(e) => {
          if (e.key === "Escape") {
            e.preventDefault();
            e.stopPropagation();
            onClose();
          }
          if (e.key === "Tab") {
            const focusable = Array.from(root.current?.querySelectorAll<HTMLElement>("input,button") ?? []);
            if (e.shiftKey && document.activeElement === focusable[0]) {
              e.preventDefault();
              focusable[focusable.length - 1]?.focus();
            } else if (!e.shiftKey && document.activeElement === focusable[focusable.length - 1]) {
              e.preventDefault();
              focusable[0]?.focus();
            }
          }
        }}
      >
        <div className="picker-search">
          <input
            ref={input}
            role="combobox"
            aria-label={title}
            placeholder={`${title}…`}
            aria-expanded="true"
            aria-controls={`${id}-list`}
            aria-autocomplete="list"
            aria-activedescendant={options[index] ? `${id}-${index}` : undefined}
            value={search}
            onChange={(e) => {
              setSearch(e.target.value);
              setIndex(0);
            }}
            onKeyDown={(e) => {
              if (e.nativeEvent.isComposing) return;
              if (e.key === "ArrowDown" || e.key === "ArrowUp") {
                e.preventDefault();
                setIndex((n) => (n + (e.key === "ArrowDown" ? 1 : -1) + options.length) % (options.length || 1));
              }
              if (e.key === "Enter" && options[index]) {
                e.preventDefault();
                onPick(options[index].target);
              }
            }}
          />
          <span className="kbd">esc</span>
        </div>
        <div role="listbox" id={`${id}-list`} aria-label="站点" className="picker-list">
          {options.map(({ target, label, site }, i) => (
            <div
              role="option"
              id={`${id}-${i}`}
              aria-selected={index === i}
              key={site?.id ?? "all"}
              className={"picker-option" + (i === index ? " on" : "")}
              onMouseEnter={() => setIndex(i)}
              onMouseDown={(e) => e.preventDefault()}
              onClick={() => onPick(target)}
            >
              <span className="site-fav">{site ? label[0].toUpperCase() : "▦"}</span>
              <span className="grow">
                {label}
                {!site && <small> · 并排看所有站点</small>}
              </span>
              <small>
                {tabs.some((t) => sameTarget(t, target))
                  ? "已打开"
                  : site && statuses[site.id]?.state === "failed"
                    ? "■ 失败"
                    : site && scores[site.id]
                      ? `●${scores[site.id].score}`
                      : site && !hasSources(site)
                        ? "▲ 未绑定"
                        : ""}
              </small>
            </div>
          ))}
          {!options.length && <p className="src-note">没有匹配的站点</p>}
        </div>
        <div className="picker-footer">
          <button onClick={onAdd}>＋ 添加站点</button>
          <button onClick={onManage}>⚙ 管理站点</button>
        </div>
      </div>
    </div>
  );
}
