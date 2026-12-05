import { describe, expect, it } from "vitest";
import {
  change, coverageText, fmtBytes, fmtCompact, fmtCredits, fmtDate, fmtDateTime, fmtPct, guessBingSite, guessGAProperty, guessProperty, healthState,
  kdClass, metricNote, niceScale, nextBackfillText, nextHumanRun, humanQueue, noticeTarget, outcomeText, posChange, sliceLabel, sliceStateText, syncStatusLabel,
  codeLocation, expectedCtr, fmtDuration, fmtMs, repoLocation, scopesText, tileDelta, tileSource, tileValue, otherPeriod, cappedCount,
} from "./format";
import type { RunView, SliceProgress, SourceProgress, SyncStatus, Tile } from "./types";

describe("format", () => {
  it("compacts big numbers", () => {
    expect(fmtCompact(486200)).toBe("486.2K");
    expect(fmtCompact(12309)).toBe("12.3K");
    expect(fmtCompact(9876)).toBe("9,876");
    expect(fmtCompact(2_500_000)).toBe("2.5M");
    expect(fmtPct(0.02571)).toBe("2.57%");
  });
  it("compacts numbers near a unit boundary without overflowing the unit", () => {
    expect(fmtCompact(9_999)).toBe("9,999");
    expect(fmtCompact(10_000)).toBe("10.0K");
    expect(fmtCompact(999_949)).toBe("999.9K");
    expect(fmtCompact(999_999)).toBe("1.0M");
  });
  it("formats byte counts below a megabyte as KB", () => {
    expect(fmtBytes(524288)).toBe("512.0 KB");
  });
  it("tells data of another period from the selected one", () => {
    expect(otherPeriod(undefined, 28)).toBe(false);
    expect(otherPeriod(28, 28)).toBe(false);
    expect(otherPeriod(28, 7)).toBe(true);
  });
  it("shows a full capped list as limit+", () => {
    expect(cappedCount(0, 50)).toBe("0");
    expect(cappedCount(49, 50)).toBe("49");
    expect(cappedCount(50, 50)).toBe("50+");
  });
  it("compares periods", () => {
    expect(change(120, 100)).toEqual({ text: "+20.0%", up: true });
    expect(change(90, 100)).toEqual({ text: "-10.0%", up: false });
    expect(change(5, 0)).toBeNull();
  });
  it("treats a lower position as better", () => {
    expect(posChange(11.8, 14.8)).toEqual({ text: "↑3.0", up: true });
    expect(posChange(9.3, 8.5)).toEqual({ text: "↓0.8", up: false });
    expect(posChange(5, null)).toBeNull();
  });
  it("picks round axis ticks", () => {
    expect(niceScale(312, 515)).toEqual({ lo: 300, hi: 600, ticks: [300, 400, 500, 600] });
    expect(niceScale(0, 0)).toEqual({ lo: 0, hi: 1, ticks: [0, 1] });
  });
  it("guesses the Search Console property for a host", () => {
    const props = [
      { siteUrl: "https://blog.example.com/", permissionLevel: "siteOwner" },
      { siteUrl: "sc-domain:example.com", permissionLevel: "siteOwner" },
    ];
    expect(guessProperty(props, "www.example.com")).toBe("sc-domain:example.com");
    expect(guessProperty(props, "blog.example.com")).toBe("https://blog.example.com/");
    expect(guessProperty(props, "other.org")).toBe("");
    expect(guessProperty([], "other.org")).toBe("");
  });
});

describe("M2 formatting", () => {
  it("formats credits without useless decimals", () => {
    expect(fmtCredits(312)).toBe("312");
    expect(fmtCredits(3000)).toBe("3,000");
    expect(fmtCredits(0.5)).toBe("0.5");
    expect(fmtCredits(1234.5)).toBe("1,234.5");
    expect(fmtCredits(0.01)).toBe("0.01");
    expect(fmtCredits(0.04)).toBe("0.04");
    expect(fmtCredits(1234.567)).toBe("1,234.57");
  });
  it("notes where a keyword number came from", () => {
    expect(metricNote({ value: 1900, source: "sitemoment", at: 1790000000 })).toBe("SiteMoment · 2026-09-21");
    expect(metricNote({ value: 180, source: "bing", at: 1790000000 })).toBe("Bing 近 4 周 · 2026-09-21");
    expect(metricNote({ value: null, source: "", at: 0 })).toBe("");
  });
  it("colours KD by difficulty", () => {
    expect(kdClass(12)).toBe("st-good");
    expect(kdClass(45)).toBe("st-warn");
    expect(kdClass(80)).toBe("st-bad");
    expect(kdClass(null)).toBe("");
  });
  it("guesses the GA4 property and Bing site for a host", () => {
    const props = [
      { property: "properties/1", displayName: "Other", account: "accounts/1", accountName: "A" },
      { property: "properties/2", displayName: "example.com - GA4", account: "accounts/1", accountName: "A" },
    ];
    expect(guessGAProperty(props, "www.example.com")).toBe("properties/2");
    expect(guessGAProperty(props, "nothing.org")).toBe("");
    expect(guessGAProperty([], "x.org")).toBe("");
    const sites = [{ url: "https://blog.example.com/", verified: true }, { url: "https://www.example.com/", verified: true }];
    expect(guessBingSite(sites, "example.com")).toBe("https://www.example.com/");
    expect(guessBingSite(sites, "blog.example.com")).toBe("https://blog.example.com/");
    expect(guessBingSite(sites, "other.org")).toBe("");
  });
});

describe("nextHumanRun", () => {
  const run = (id: number, status: RunView["status"]): RunView => ({ id, collector: "google-serp", input: "{}", status, error: "", createdAt: 1, finishedAt: 0 });
  it("shows a run that needs a human", () => {
    expect(nextHumanRun(null, run(1, "need_human"))?.id).toBe(1);
  });
  it("clears it once that run moves on", () => {
    expect(nextHumanRun(run(1, "need_human"), run(1, "ok"))).toBeNull();
    expect(nextHumanRun(run(1, "need_human"), run(1, "error"))).toBeNull();
  });
  it("keeps it when another run changes", () => {
    expect(nextHumanRun(run(1, "need_human"), run(2, "running"))?.id).toBe(1);
  });
});

describe("health, tasks and notices", () => {
  it("grades a health score", () => {
    expect(healthState({ score: 92, p0: 0 })).toBe("good");
    expect(healthState({ score: 78, p0: 0 })).toBe("warn");
    expect(healthState({ score: 90, p0: 1 })).toBe("bad");
  });
  it("describes an outcome", () => {
    expect(outcomeText(undefined)).toBe("待检查");
    expect(outcomeText({ state: "unmet", current: 12.04, baseline: 14, note: "", at: 1 })).toBe("未达标（开始前 14 → 现在 12）");
    expect(outcomeText({ state: "pending", note: "", at: 1 })).toBe("待数据");
  });
  it("routes notices", () => {
    expect(noticeTarget("task:3")).toBe("tasks");
    expect(noticeTarget("report:7")).toBe("reports");
    expect(noticeTarget("crawl:2")).toBe("health");
    expect(noticeTarget("")).toBeNull();
  });
  it("formats local dates", () => {
    const t = new Date(2026, 10, 10, 8, 5).getTime() / 1000;
    expect(fmtDateTime(t)).toBe("11-10 08:05");
    expect(fmtDate(t)).toBe("2026-11-10");
  });
  it("labels the status bar's sync state, paused beating everything else", () => {
    // Built from a local wall-clock time, like fmtDateTime's test above, so
    // the expectation does not depend on the host's time zone.
    const at = Math.floor(new Date(2026, 10, 10, 8, 0).getTime() / 1000);
    const running: SyncStatus = { siteId: 1, state: "running", requests: 0, at };
    const failed: SyncStatus = { siteId: 1, state: "failed", error: "Google 接口限流，稍后自动重试", requests: 0, at };
    const stopped: SyncStatus = { siteId: 1, state: "stopped", requests: 0, at };
    const done: SyncStatus = { siteId: 1, state: "done", requests: 3, at };

    expect(syncStatusLabel(undefined, false, null)).toBe("未同步");
    expect(syncStatusLabel(running, false, null)).toBe("同步中");
    expect(syncStatusLabel(running, false, { siteId: 1, slice: "query", day: "2026-11-09", done: 3, total: 7 })).toBe("同步中 查询词 3/7");
    expect(syncStatusLabel(failed, false, null)).toBe("同步失败：Google 接口限流，稍后自动重试");
    expect(syncStatusLabel(stopped, false, null)).toBe("已停止同步");
    expect(syncStatusLabel(done, false, null)).toBe("● 全部完成 08:00");
    expect(syncStatusLabel({ ...done, remaining: 20, nextBackfillAt: at }, false, null)).toBe("本轮完成，历史回填中 · 下次 08:00");
    // Paused overrides every other state, including a run still "running".
    expect(syncStatusLabel(running, true, null)).toBe("已暂停");
  });
  it("translates a sync slice key to Chinese, passing unknown keys through", () => {
    expect(sliceLabel("date")).toBe("日期");
    expect(sliceLabel("query")).toBe("查询词");
    expect(sliceLabel("page")).toBe("页面");
    expect(sliceLabel("ga:landing")).toBe("着陆页");
    expect(sliceLabel("ga:channel")).toBe("渠道");
    expect(sliceLabel("mystery")).toBe("mystery");
  });
  it("shows a slice's days-covered coverage, or an em dash when unknown", () => {
    const sl: SliceProgress = { slice: "query", label: "查询词", daysCovered: 90, daysInRange: 480, state: "回填中" };
    expect(coverageText(sl)).toBe("90 / 480 天");
    expect(coverageText(null)).toBe("—");
    expect(coverageText({ ...sl, daysInRange: 0 })).toBe("—");
  });
  it("shows a slice's own state, unless the source's own condition overrides it", () => {
    const backfilling: SourceProgress = { source: "gsc", label: "Search Console", state: "回填中" };
    const done: SourceProgress = { source: "gsc", label: "Search Console", state: "已完成" };
    const paused: SourceProgress = { source: "gsc", label: "Search Console", state: "已暂停" };
    const syncing: SourceProgress = { source: "gsc", label: "Search Console", state: "同步中" };
    const failed: SourceProgress = { source: "gsc", label: "Search Console", state: "失败", error: "Google 授权已失效，请在设置里重新连接" };
    const dateSlice: SliceProgress = { slice: "date", label: "按日期", daysCovered: 480, daysInRange: 480, state: "已完成" };
    const querySlice: SliceProgress = { slice: "query", label: "查询词", daysCovered: 90, daysInRange: 480, state: "回填中" };

    // Normally, each slice shows its own coverage state, independent of
    // the source's (so "date" can be done while "query" still lags).
    expect(sliceStateText(backfilling, dateSlice)).toBe("已完成");
    expect(sliceStateText(backfilling, querySlice)).toBe("回填中");
    // But paused, syncing or failed override every slice.
    expect(sliceStateText(paused, dateSlice)).toBe("已暂停");
    expect(sliceStateText(syncing, querySlice)).toBe("同步中");
    expect(sliceStateText(failed, dateSlice)).toBe("失败：Google 授权已失效，请在设置里重新连接");
    // No slice at all (Bing's one-row source): just the source's state.
    expect(sliceStateText(done, null)).toBe("已完成");
  });
  it("shows the backfill loop's next scheduled check, only while backfilling", () => {
    const at = Math.floor(new Date(2026, 10, 10, 8, 0).getTime() / 1000);
    const backfilling: SourceProgress = { source: "gsc", label: "Search Console", state: "回填中", nextBackfillAt: at };
    const noSchedule: SourceProgress = { source: "gsc", label: "Search Console", state: "回填中" };
    const done: SourceProgress = { source: "gsc", label: "Search Console", state: "已完成", nextBackfillAt: at };

    expect(nextBackfillText(backfilling)).toBe("08:00");
    expect(nextBackfillText(noSchedule)).toBe("—");
    expect(nextBackfillText(done)).toBe("—");
  });
});

describe("product data formatting", () => {
  const tile = (t: Partial<Tile>): Tile => ({ source: "mxdp", metric: "newUsers", label: "", from: "", to: "", current: 0, previous: 0, daily: [], ...t });
  it("formats tile values by unit", () => {
    expect(tileValue(tile({ current: 12345 }))).toBe("12.3K");
    expect(tileValue(tile({ current: 0.0099, unit: "pct" }))).toBe("0.99%");
    expect(tileSource(tile({}))).toBe("产品");
    expect(tileSource(tile({ source: "ga" }))).toBe("GA4");
  });
  it("colours a drop in errors as good news", () => {
    expect(tileDelta(tile({ current: 120, previous: 100 }))).toEqual({ text: "+20.0%", up: true });
    expect(tileDelta(tile({ current: 120, previous: 100, lowerBetter: true }))).toEqual({ text: "+20.0%", up: true, good: false });
    expect(tileDelta(tile({ current: 50, previous: 100, lowerBetter: true }))).toEqual({ text: "-50.0%", up: false, good: true });
    expect(tileDelta(tile({ current: 5, previous: 0, lowerBetter: true }))).toBeNull();
  });
  it("compares ratios in percentage points", () => {
    expect(tileDelta(tile({ unit: "pct", lowerBetter: true, current: 0.012, previous: 0.002 }))).toEqual({ text: "1.00 pt", up: true, good: false });
    expect(tileDelta(tile({ unit: "pct", lowerBetter: true, current: 0.001, previous: 0 }))).toEqual({ text: "0.10 pt", up: true, good: false });
    expect(tileDelta(tile({ unit: "pct", current: 0.001, noPrevious: true }))).toBeNull();
  });
  it("formats latencies", () => {
    expect(fmtMs(950)).toBe("950 ms");
    expect(fmtMs(2500)).toBe("2.5 s");
    expect(fmtMs(90000)).toBe("1.5 min");
  });
  it("formats dwell durations and benchmark CTRs", () => {
    expect(fmtDuration(0)).toBe("0s");
    expect(fmtDuration(42.3)).toBe("42s");
    expect(fmtDuration(120)).toBe("2m");
    expect(fmtDuration(84)).toBe("1m 24s");
    expect(fmtDuration(5400)).toBe("1.5h");
    expect(tileValue(tile({ unit: "sec", current: 95 }))).toBe("1m 35s");
    expect(expectedCtr(1)).toBe(0.2);
    expect(expectedCtr(5)).toBe(0.05);
  });
  it("marks the code location as file:line", () => {
    expect(codeLocation("internal/api/usage.go", 203)).toBe("internal/api/usage.go:203");
    expect(codeLocation("app.js", 0)).toBe("app.js");
    expect(codeLocation("", 3)).toBe("—");
    expect(repoLocation("apps/server-go/", "internal/a.go", 12)).toBe("apps/server-go/internal/a.go:12");
    expect(repoLocation("", "internal/a.go", 12)).toBe("internal/a.go:12");
  });
  it("names token scopes", () => {
    expect(scopesText(["people", "ops"])).toBe("用户和事件 · 错误、接口、AI");
    expect(scopesText([])).toBe("—");
  });
});

it("keeps all human checks when the latest one completes", () => {
  const a: RunView = { id: 1, collector: "a", input: "", status: "need_human", error: "", createdAt: 1, finishedAt: 0 };
  const b: RunView = { ...a, id: 2, collector: "b" };
  const queue = humanQueue(humanQueue([], a), b);
  expect(queue.map((r) => r.id)).toEqual([1, 2]);
  expect(humanQueue(queue, { ...b, status: "ok" })).toEqual([a]);
  expect(humanQueue(queue, { ...a, humanDeadline: 123 })).toHaveLength(2);
  expect(humanQueue(queue, { ...a, status: "cancelled" })).toEqual([b]);
});
