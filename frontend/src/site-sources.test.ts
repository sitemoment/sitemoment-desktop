import { describe, expect, it } from "vitest";
import { hasSources, sourceNote } from "./site-sources";

describe("site sources", () => {
  const empty = { gscProperty: "", gaProperty: "", bingSite: "", mxdpBase: "" };
  it("shows unconnected only if all four bindings are missing", () => {
    expect(sourceNote(empty)).toBe("未连接数据源");
    expect(hasSources(empty)).toBe(false);
    for (const key of Object.keys(empty)) expect(hasSources({ ...empty, [key]: "bound" })).toBe(true);
  });
  it("includes product data and other bindings without Search Console", () => {
    expect(sourceNote({ ...empty, gaProperty: "properties/1", mxdpBase: "https://example.com/mxdp/v1" })).toBe("GA4 · 产品数据");
    expect(sourceNote({ ...empty, bingSite: "https://example.com" })).toBe("Bing");
    expect(sourceNote({ ...empty, mxdpBase: "https://example.com/mxdp/v1" })).toBe("产品数据");
  });
  it("keeps the Search Console property and lists all bound sources", () => {
    expect(sourceNote({ gscProperty: "sc-domain:example.com", gaProperty: "1", bingSite: "url", mxdpBase: "base" })).toBe("sc-domain:example.com · GA4 · Bing · 产品数据");
  });
});
