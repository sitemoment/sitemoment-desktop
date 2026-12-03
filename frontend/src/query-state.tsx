import {
  createContext,
  useCallback,
  useContext,
  useLayoutEffect,
  useRef,
  useSyncExternalStore,
  type Dispatch,
  type RefObject,
  type SetStateAction,
} from "react";

/** Owned by App; only query preferences and scroll offsets live here, never fetched data. */
export type QueryStore = Map<string, unknown>;
export const QueryContext = createContext<{ store: QueryStore; scope: string } | null>(null);

/** One cache per tab; shared keys are shared only inside that tab. */
export class TabQueryStore extends Map<string, unknown> {
  private listeners = new Set<() => void>();
  constructor(
    values: Record<string, unknown>,
    private changed: () => void,
  ) {
    super(Object.entries(values));
  }
  subscribe = (listener: () => void) => {
    this.listeners.add(listener);
    return () => {
      this.listeners.delete(listener);
    };
  };
  set(key: string, value: unknown): this {
    if (this.has(key) && Object.is(this.get(key), value)) return this;
    super.set(key, value);
    this.listeners?.forEach((listener) => listener());
    this.changed?.();
    return this;
  }
}

export function useQueryState<T>(
  name: string,
  initial: T | (() => T),
  shared = false,
): [T, Dispatch<SetStateAction<T>>] {
  const context = useContext(QueryContext);
  const key = shared ? name : `${context?.scope}:${name}`;
  const initialValue = useRef<T>(undefined);
  const initialized = useRef(false);
  if (!initialized.current) {
    initialValue.current = typeof initial === "function" ? (initial as () => T)() : initial;
    initialized.current = true;
  }
  // Standalone pages/tests get their own cache; App always supplies a tab cache.
  const fallback = useRef<TabQueryStore>(undefined);
  if (!fallback.current) fallback.current = new TabQueryStore({}, () => {});
  const store = context?.store ?? fallback.current;
  const localListeners = useRef(new Set<() => void>());
  const subscribe = useCallback(
    (listener: () => void) => {
      if (store instanceof TabQueryStore) return store.subscribe(listener);
      localListeners.current.add(listener);
      return () => {
        localListeners.current.delete(listener);
      };
    },
    [store],
  );
  const snapshot = useCallback(() => (store.has(key) ? store.get(key) : initialValue.current) as T, [store, key]);
  const value = useSyncExternalStore(subscribe, snapshot);
  const save = useCallback<Dispatch<SetStateAction<T>>>(
    (next) => {
      const old = (store.has(key) ? store.get(key) : initialValue.current) as T;
      store.set(key, typeof next === "function" ? (next as (v: T) => T)(old) : next);
      localListeners.current.forEach((listener) => listener());
    },
    [store, key],
  );
  return [value, save];
}

/** Wait for async content to grow before restoring a saved scroll position. */
export function useQueryScroll(main: RefObject<HTMLElement | null>, store: QueryStore, scope: string, active = true) {
  useLayoutEffect(() => {
    const root = main.current;
    if (!root || !active) return;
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
      if (!restoring && e.target instanceof HTMLElement && e.target.classList.contains("content"))
        store.set(key, e.target.scrollTop);
    };
    const interact = () => {
      restoring = false;
    };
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
  }, [main, store, scope, active]);
}
