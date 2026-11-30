import { createContext, useContext } from "react";
export type BindingSource = "gsc" | "ga" | "bing" | "mxdp";
export const NavigationContext = createContext<{ active: boolean; openBinding: (source: BindingSource) => void }>({
  active: true,
  openBinding: () => {},
});
export const useTabActive = () => useContext(NavigationContext).active;
export function BindingRequired({ source, children }: { source: BindingSource; children?: React.ReactNode }) {
  const { openBinding } = useContext(NavigationContext);
  const name = { gsc: "Search Console", ga: "GA4", bing: "Bing", mxdp: "产品数据（MXDP）" }[source];
  return (
    <div className="empty">
      {children ?? `这个站点还没有绑定 ${name}。`}{" "}
      <button className="btn" onClick={() => openBinding(source)}>
        去站点设置绑定
      </button>
    </div>
  );
}
