import { describe, expect, it } from "vitest";
import { keepBingTraffic, keepTraffic, trafficDelta, trafficPoints } from "./traffic";
import type { BingTrafficSummary, TrafficSummary } from "./types";

describe("traffic chart and comparisons", () => {
  it("keeps day alignment and zero sessions when adapting chart points", () => {
    const values = [{ day: "2026-11-01", value: 12 }, { day: "2026-11-02", value: 0 }];
    expect(trafficPoints(values)).toEqual([
      { day: "2026-11-01", clicks: 12, impressions: 0 }, { day: "2026-11-02", clicks: 0, impressions: 0 },
    ]);
    expect(values[0].value).toBe(12);
    expect(trafficPoints([])).toEqual([]);
  });
  it("shows gains, losses, unchanged traffic and new traffic without dividing by zero", () => {
    expect(trafficDelta(30, 20)).toEqual({ text: "+50.0%", up: true });
    expect(trafficDelta(0, 20)).toEqual({ text: "-100.0%", up: false });
    expect(trafficDelta(20, 20)).toEqual({ text: "+0.0%", up: true });
    expect(trafficDelta(10, 0)).toEqual({ text: "新增", up: true });
    expect(trafficDelta(0, 0)).toBeNull();
  });
  it("retains a failed refresh only for the same site, property and period", () => {
    const totals = { sessions: 1, users: 1, engagedSessions: 1, engagementRate: 1, keyEvents: 0 };
    const summary: TrafficSummary = {
      siteId: 1, property: "properties/1", window: { days: 28, from: "", to: "", prevFrom: "", prevTo: "" }, newestDay: "",
      current: totals, previous: totals, daily: [], prevDaily: [], landing: [], channels: [],
    };
    const site = { id: 1, gaProperty: "properties/1" };
    expect(keepTraffic(summary, site, 28)).toBe(summary);
    expect(keepTraffic(summary, site, 7)).toBeNull();
    expect(keepTraffic(summary, { ...site, id: 2 }, 28)).toBeNull();
    expect(keepTraffic(summary, { ...site, gaProperty: "properties/2" }, 28)).toBeNull();
    expect(keepTraffic(null, site, 28)).toBeNull();
  });
});

describe("Bing traffic", () => {
  const both = { gaProperty: "properties/1", bingSite: "https://example.com/" };
  it("retains failed refreshes only for the same site, Bing binding and period", () => {
    const totals = { clicks: 0, impressions: 0, ctr: 0 };
    const summary: BingTrafficSummary = {
      siteId: 1, bingSite: both.bingSite, window: { days: 28, from: "", to: "", prevFrom: "", prevTo: "" },
      newestDay: "", earliestDay: "", current: totals, previous: totals, daily: [], prevDaily: [], queries: [], pages: [],
    };
    const site = { id: 1, bingSite: both.bingSite };
    expect(keepBingTraffic(summary, site, 28)).toBe(summary);
    expect(keepBingTraffic(summary, site, 7)).toBeNull();
    expect(keepBingTraffic(summary, { ...site, id: 2 }, 28)).toBeNull();
    expect(keepBingTraffic(summary, { ...site, bingSite: "https://other.com/" }, 28)).toBeNull();
    expect(keepBingTraffic(summary, { ...site, bingSite: "" }, 28)).toBeNull();
    expect(keepBingTraffic(null, site, 28)).toBeNull();
  });
});
