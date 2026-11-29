import { useEffect, useRef, useState } from "react";
import type { Site } from "../types";
import type { Tab } from "../tabs";

export function TabBar({
  tabs,
  activeTab,
  sites,
  onSelect,
  onClose,
  onAdd,
  onMove,
}: {
  tabs: Tab[];
  activeTab: string;
  sites: Site[];
  onSelect: (id: string) => void;
  onClose: (id: string) => void;
  onAdd: () => void;
  onMove: (id: string, to: string) => void;
}) {
  const root = useRef<HTMLDivElement>(null);
  const drag = useRef<string | null>(null);
  const [compact, setCompact] = useState(false);
  useEffect(() => {
    const el = root.current;
    if (!el || typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(() => setCompact((el.clientWidth - 36) / tabs.length < 110));
    observer.observe(el);
    return () => observer.disconnect();
  }, [tabs.length]);
  return (
    <div className={"tabs" + (compact ? " compact" : "")} role="tablist" aria-label="站点标签" ref={root}>
      {tabs.map((tab) => {
        const label = tab.kind === "all" ? "全部站点" : (sites.find((s) => s.id === tab.siteId)?.host ?? "站点");
        return (
          <div
            className={"tab" + (tab.id === activeTab ? " on" : "")}
            key={tab.id}
            draggable
            onDragStart={(e) => {
              drag.current = tab.id;
              e.dataTransfer.setData("text/plain", tab.id);
            }}
            onDragEnd={() => {
              drag.current = null;
            }}
            onDragOver={(e) => e.preventDefault()}
            onDrop={(e) => {
              e.preventDefault();
              if (drag.current) onMove(drag.current, tab.id);
              drag.current = null;
            }}
          >
            <button
              role="tab"
              id={`tab-${tab.id}`}
              aria-selected={tab.id === activeTab}
              aria-controls={`workspace-${tab.id}`}
              tabIndex={tab.id === activeTab ? 0 : -1}
              title={label}
              onClick={() => onSelect(tab.id)}
              onKeyDown={(e) => {
                if (e.key !== "ArrowRight" && e.key !== "ArrowLeft" && e.key !== "Home" && e.key !== "End") return;
                e.preventDefault();
                const i = tabs.findIndex((t) => t.id === tab.id);
                const next =
                  tabs[
                    e.key === "Home"
                      ? 0
                      : e.key === "End"
                        ? tabs.length - 1
                        : (i + (e.key === "ArrowRight" ? 1 : -1) + tabs.length) % tabs.length
                  ];
                onSelect(next.id);
                document.getElementById(`tab-${next.id}`)?.focus();
              }}
            >
              <span className="tab-fav">{tab.kind === "all" ? "▦" : label[0]?.toUpperCase()}</span>
              <span className="tab-label">{label}</span>
            </button>
            <button
              className="tab-close"
              aria-label={`关闭 ${label}`}
              title={`关闭 ${label}`}
              onClick={() => onClose(tab.id)}
            >
              ×
            </button>
          </div>
        );
      })}
      <button className="tab-add" aria-label="打开站点" title="打开站点（⌘T）" onClick={onAdd}>
        ＋
      </button>
    </div>
  );
}
