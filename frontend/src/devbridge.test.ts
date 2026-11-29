import { describe, expect, it } from "vitest";
import { installCommands, quoteExecutable, toggleBridgeSite } from "./devbridge";

describe("AI 编程助手安装与授权", () => {
  it("uses the real executable as one argument and escapes shell syntax", () => {
    const p = '/Applications/Site Moment "$x`cmd`\\.app/Contents/MacOS/sitemoment';
    const c = installCommands(p, "darwin");
    expect(c.claude).toBe(`claude mcp add sitemoment -- ${quoteExecutable(p, "darwin")} mcp`);
    expect(c.codex).toContain('\\$x\\`cmd\\`');
    expect(JSON.parse(c.cursor)).toEqual({ mcpServers: { sitemoment: { command: p, args: ["mcp"] } } });
  });
  it("quotes PowerShell paths including apostrophes", () => {
    expect(quoteExecutable("C:\\User's App\\sm.exe", "windows")).toBe("'C:\\User''s App\\sm.exe'");
  });
  it("updates a single authorization without duplicates or mutation", () => {
    const ids = [2, 1];
    expect(toggleBridgeSite(ids, 1, true)).toEqual([1, 2]);
    expect(toggleBridgeSite(ids, 1, false)).toEqual([2]);
    expect(ids).toEqual([2, 1]);
  });
});
