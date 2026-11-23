import { describe, expect, it } from "vitest";
import { loadScope, saveScope, scopeSiteId } from "./scope";

describe("agent session scope", () => {
  it("lists the site's sessions or the ones without a site", () => {
    expect(scopeSiteId({ id: 3 }, "site")).toBe(3);
    expect(scopeSiteId({ id: 3 }, "all")).toBe(0);
    expect(scopeSiteId(null, "all")).toBeNull();
    expect(scopeSiteId(null, "site")).toBeNull();
  });
  it("remembers the choice", () => {
    const m = new Map<string, string>();
    expect(loadScope((k) => m.get(k) ?? null)).toBe("site");
    saveScope("all", (k, v) => m.set(k, v));
    expect(loadScope((k) => m.get(k) ?? null)).toBe("all");
    m.set("agentScope", "junk");
    expect(loadScope((k) => m.get(k) ?? null)).toBe("site");
  });
});
