import { createContext, useCallback, useContext, useLayoutEffect, useState, type Dispatch, type RefObject, type SetStateAction } from "react";

/** Owned by App; only query preferences and scroll offsets live here, never fetched data. */
export type QueryStore = Map<string, unknown>;
export const QueryContext = createContext<{ store: QueryStore; scope: string } | null>(null);

export function useQueryState<T>(name: string, initial: T | (() => T), shared = false): [T, Dispatch<SetStateAction<T>>] {
  const context = useContext(QueryContext);
  const key = shared ? name : `${context?.scope}:${name}`;
  const store = context?.store;
  const [value, setValue] = useState<T>(() => store?.has(key) ? store.get(key) as T : typeof initial === "function" ? (initial as () => T)() : initial);
  const save = useCallback<Dispatch<SetStateAction<T>>>((next) => {
    setValue((old) => {
      const value = typeof next === "function" ? (next as (v: T) => T)(old) : next;
      store?.set(key, value);
      return value;
    });
  }, [store, key]);
  return [value, save];
}

/** Wait for async content to grow before restoring a saved scroll position. */
export function useQueryScroll(main: RefObject<HTMLElement>, store: QueryStore, scope: string) {
  useLayoutEffect(() => {
    const root = main.current;
    if (!root) return;
    const key = `${scope}:scroll`;
    const target = Number(store.get(key) ?? 0);
    let restoring = target > 0;
    const restore = () => {
      const el = root.querySelector<HTMLElement>(".content");
      if (!el || !restoring) return;
      el.scrollTop = target;
      if (el.scrollTop >= target) restoring = false;
    };
    const observer = new MutationObserver(restore);
    observer.observe(root, { childList: true, subtree: true });
    const save = (e: Event) => {
      if (!restoring && e.target instanceof HTMLElement && e.target.classList.contains("content")) store.set(key, e.target.scrollTop);
    };
    const interact = () => { restoring = false; };
    root.addEventListener("scroll", save, true);
    root.addEventListener("wheel", interact, { passive: true });
    root.addEventListener("pointerdown", interact);
    root.addEventListener("keydown", interact);
    restore();
    return () => {
      observer.disconnect();
      root.removeEventListener("scroll", save, true);
      root.removeEventListener("wheel", interact);
      root.removeEventListener("pointerdown", interact);
      root.removeEventListener("keydown", interact);
    };
  }, [main, store, scope]);
}
