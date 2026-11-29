import { expect, it } from "vitest";
import { scopeSiteId } from "./scope";
it("uses the tab's site or cross-site scope even without a selected site", () => {
  expect(scopeSiteId({ id: 3 }, "site")).toBe(3);
  expect(scopeSiteId({ id: 3 }, "all")).toBe(0);
  expect(scopeSiteId(null, "all")).toBe(0);
  expect(scopeSiteId(null, "site")).toBeNull();
});
