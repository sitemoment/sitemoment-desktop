import { useCallback, useEffect, useId, useRef, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { errText } from "../api";

type Confirmation = { title: string; description: ReactNode; confirmLabel: string; action: () => Promise<unknown> };

/** Native modal dialogs isolate keyboard focus and make the rest of the window inert. */
export function ConfirmDialog({ title, description, confirmLabel, action, onClose }: Confirmation & { onClose: () => void }) {
  const id = useId();
  const dialog = useRef<HTMLDialogElement>(null);
  const safe = useRef<HTMLButtonElement>(null);
  const submitting = useRef(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  useEffect(() => {
    const trigger = document.activeElement as HTMLElement | null;
    const node = dialog.current!;
    node.showModal();
    safe.current?.focus();
    return () => { node.close(); if (trigger?.isConnected) trigger.focus(); };
  }, []);
  const submit = async () => {
    if (submitting.current) return;
    submitting.current = true;
    setBusy(true);
    setError("");
    try { await action(); onClose(); }
    catch (e) { setError(errText(e)); }
    finally { submitting.current = false; setBusy(false); }
  };
  return createPortal(
    <dialog ref={dialog} className="confirm-dialog" role="dialog" aria-modal="true" aria-labelledby={id}
      onCancel={(e) => { e.preventDefault(); onClose(); }}>
      <h3 id={id}>{title}</h3>
      <div className="confirm-description">{description}</div>
      {error && <p className="error" role="alert">{error}</p>}
      <div className="row">
        <button ref={safe} className="btn" onClick={onClose}>取消</button>
        <button className="btn danger" disabled={busy} onClick={submit}>{busy ? "处理中…" : confirmLabel}</button>
      </div>
    </dialog>, document.body,
  );
}

export function useConfirmation() {
  const [request, setRequest] = useState<Confirmation | null>(null);
  const pending = useRef(false);
  const confirm = useCallback((next: Confirmation) => {
    if (pending.current) return;
    const guarded = { ...next, action: async () => {
      if (pending.current) return;
      pending.current = true;
      try { await next.action(); } finally { pending.current = false; }
    } };
    setRequest(guarded);
  }, []);
  return [confirm, request ? <ConfirmDialog {...request} onClose={() => setRequest((current) => current === request ? null : current)} /> : null] as const;
}
