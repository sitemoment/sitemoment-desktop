import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import wails from "@wailsio/runtime/plugins/vite";
import type { AtRule, Plugin, Rule } from "postcss";

// SiteMoment and the outreach module (src/outreach, written as a page of its own) share class
// names (.btn, .side, .modal, …), so each one's styles stay out of the other's elements:
// - outreach styles apply only inside its root element (.odx): `:root`, `html` and `body` become
//   `.odx`, its theme and density attributes (data-odx-theme / data-odx-density on <html>, set by
//   outreach/app/prefs.ts) stay conditions on <html>, and every other selector gets `.odx `;
// - SiteMoment's theme.css rules skip elements inside .odx, through `:where(:not(.odx *))`,
//   which adds no specificity, so theme.css cascades among itself as before.
const outreachStyles = /[\\/]src[\\/]outreach[\\/]styles[\\/]/;
const siteMomentStyles = /[\\/]src[\\/]theme\.css$/;
const outsideOutreach = ":where(:not(.odx *))";

function excludeOutreach(selector: string): string {
  const s = selector.trim();
  if (/^(:root|html|body|#root)(?![\w-])/.test(s) || s.includes(".odx") || s.includes(".outreach-area")) return s;
  // Before a trailing pseudo-element (::before, ::placeholder, …), which must come last.
  const pseudo = s.match(/::[\w-]+(\([^)]*\))?$/);
  return pseudo ? s.slice(0, pseudo.index) + outsideOutreach + pseudo[0] : s + outsideOutreach;
}

function scopeSelector(selector: string): string {
  let s = selector.trim().replace(/\[data-(theme|density)=/g, "[data-odx-$1=");
  const page = s.match(/^(:root|html|body)(?![\w-])/);
  if (page) return ".odx" + s.slice(page[0].length);
  const attrs = s.match(/^((?:\[data-odx-[a-z]+="[^"]*"\])+)/);
  if (attrs) {
    const rest = s.slice(attrs[0].length);
    return `:root${attrs[0]} .odx${rest}`;
  }
  return ".odx " + s;
}

const scopeOutreach: Plugin = {
  postcssPlugin: "scope-outreach",
  Rule(rule: Rule) {
    const file = rule.source?.input.file ?? "";
    const scope = outreachStyles.test(file) ? scopeSelector : siteMomentStyles.test(file) ? excludeOutreach : null;
    if (!scope || (rule as Rule & { scoped?: boolean }).scoped) return;
    const parent = rule.parent as AtRule | undefined;
    if (parent?.type === "atrule" && /keyframes$/i.test(parent.name)) return;
    rule.selectors = rule.selectors.map(scope);
    (rule as Rule & { scoped?: boolean }).scoped = true;
  },
};

// https://vitejs.dev/config/
export default defineConfig({
  server: {
    host: "127.0.0.1",
    port: Number(process.env.WAILS_VITE_PORT) || 9245,
    strictPort: true,
  },
  css: { postcss: { plugins: [scopeOutreach] } },
  resolve: { dedupe: ["react", "react-dom"] },
  plugins: [react(), wails("./bindings")],
});
