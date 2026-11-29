import { describe, expect, it } from "vitest";
import { keepGoogleSearch, searchPoints, selectSearchSource } from "./search";
import type { GoogleSearchSummary } from "./types";

describe("search source selection", () => {
  const both = { gscProperty: "sc-domain:example.com", bingSite: "https://example.com/" };
  it("defaults to Google, honors a bound preference and falls back after unbinding", () => {
    expect(selectSearchSource(both)).toBe("google");
    expect(selectSearchSource(both, "bing")).toBe("bing");
    expect(selectSearchSource({ ...both, gscProperty: "" })).toBe("bing");
    expect(selectSearchSource({ ...both, bingSite: "" }, "bing")).toBe("google");
    expect(selectSearchSource({ gscProperty: "", bingSite: "" })).toBeNull();
  });
  it("retains failed refreshes only for the same site, GSC resource and period", () => {
    const totals = { clicks: 0, impressions: 0, ctr: 0, position: 0 };
    const summary: GoogleSearchSummary = {
      siteId: 1, property: both.gscProperty, window: { days: 28, from: "", to: "", prevFrom: "", prevTo: "" }, newestDay: "",
      current: totals, previous: totals, daily: [], prevDaily: [], queries: [], pages: [],
    };
    const site = { id: 1, gscProperty: both.gscProperty };
    expect(keepGoogleSearch(summary, site, 28)).toBe(summary);
    expect(keepGoogleSearch(summary, site, 7)).toBeNull();
    expect(keepGoogleSearch(summary, { ...site, id: 2 }, 28)).toBeNull();
    expect(keepGoogleSearch(summary, { ...site, gscProperty: "sc-domain:other.com" }, 28)).toBeNull();
    expect(keepGoogleSearch(summary, { ...site, gscProperty: "" }, 28)).toBeNull();
    expect(keepGoogleSearch(null, site, 28)).toBeNull();
  });
});

it("charts search clicks or impressions without changing dates, zeroes or input data", () => {
  const daily = [{ day: "2026-11-01", clicks: 0, impressions: 10 }, { day: "2026-11-02", clicks: 0, impressions: 0 }];
  expect(searchPoints(daily, "clicks")).toEqual(daily);
  expect(searchPoints(daily, "impressions")).toEqual([
    { day: "2026-11-01", clicks: 10, impressions: 10 }, { day: "2026-11-02", clicks: 0, impressions: 0 },
  ]);
  expect(daily[0].clicks).toBe(0);
  expect(searchPoints([], "impressions")).toEqual([]);
});
