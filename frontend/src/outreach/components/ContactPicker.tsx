import { useEffect, useRef, useState } from "react";
import { Avatar } from "./ui";
import { matches, type Row } from "../app/domain";
import { t } from "../app/i18n";

/** A button that opens a contact search; picking a person calls `pick` with their slug. Only the
 *  open picker lists contacts, so a long list of rows each with a picker stays light. */
export function ContactPicker({
  rows,
  disabled,
  pick,
  label,
  ariaLabel,
}: {
  rows: Row[];
  disabled?: boolean;
  pick: (slug: string) => void;
  label: string;
  ariaLabel?: string;
}) {
  const [open, setOpen] = useState(false);
  const box = useRef<HTMLSpanElement>(null);
  useEffect(() => {
    if (!open) return;
    const away = (e: MouseEvent) => !box.current?.contains(e.target as Node) && setOpen(false);
    document.addEventListener("mousedown", away);
    return () => document.removeEventListener("mousedown", away);
  }, [open]);
  return (
    <span className="link-picker" ref={box}>
      <button className="btn ghost" aria-label={ariaLabel} aria-expanded={open} disabled={disabled} onClick={() => setOpen(!open)}>
        {label}
      </button>
      {open && (
        <ContactSearch
          rows={rows}
          close={() => setOpen(false)}
          pick={(slug) => {
            setOpen(false);
            pick(slug);
          }}
        />
      )}
    </span>
  );
}

function ContactSearch({ rows, close, pick }: { rows: Row[]; close: () => void; pick: (slug: string) => void }) {
  const [query, setQuery] = useState("");
  const input = useRef<HTMLInputElement>(null);
  const closeRef = useRef(close);
  closeRef.current = close;
  // Escape closes only the picker, not a dialog around it (whose own listener sees the native
  // event before React's handlers would).
  useEffect(() => {
    const field = input.current!;
    const key = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      e.stopPropagation();
      closeRef.current();
    };
    field.addEventListener("keydown", key);
    return () => field.removeEventListener("keydown", key);
  }, []);
  const found = rows.filter((r) => matches(r, query)).slice(0, 8);
  return (
    <span className="menu right">
      <input
        ref={input}
        autoFocus
        aria-label={t("Search contacts")}
        placeholder={t("Search contacts")}
        value={query}
        onChange={(e) => setQuery(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "Enter" && found[0]) {
            e.preventDefault();
            pick(found[0].values.Slug);
          }
        }}
      />
      {found.map((r) => (
        <button key={r.id} onClick={() => pick(r.values.Slug)}>
          <Avatar name={r.values.Name || "?"} />
          <span className="grow">
            {r.values.Name}
            <small className="faint"> {r.values.Email}</small>
          </span>
        </button>
      ))}
      {!found.length && <span className="faint small pad">{t("No matching contacts")}</span>}
    </span>
  );
}
