import type { Site } from "./types";

export interface BridgeSettings { enabled: boolean; sites: number[]; write: boolean }
export interface BridgeCall { id: number; createdAt: number; client: string; tool: string; siteId: number; resultCount: number; isWrite: boolean; error: string }
export interface BridgeView { settings: BridgeSettings; sites: (Site & { repoPath: string })[]; calls: BridgeCall[]; executable: string; platform: string; agents: string }

/** Keep a single executable argument even when the installed path contains shell syntax. */
export function quoteExecutable(path: string, platform: string): string {
  if (platform === "windows") return `'${path.replace(/'/g, "''")}'`;
  return `"${path.replace(/[\\"$`]/g, (c) => `\\${c}`)}"`;
}
export function installCommands(executable: string, platform: string) {
  const exe = quoteExecutable(executable, platform);
  return {
    claude: `claude mcp add sitemoment -- ${exe} mcp`,
    codex: `codex mcp add sitemoment -- ${exe} mcp`,
    cursor: JSON.stringify({ mcpServers: { sitemoment: { command: executable, args: ["mcp"] } } }, null, 2),
  };
}
export function toggleBridgeSite(ids: number[], id: number, on: boolean): number[] {
  return on ? [...new Set([...ids, id])].sort((a, b) => a - b) : ids.filter((v) => v !== id);
}
