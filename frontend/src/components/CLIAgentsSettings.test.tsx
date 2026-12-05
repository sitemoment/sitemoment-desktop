// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { CLIAgentState } from "../types";
import { CLIAgentsSettings } from "./CLIAgentsSettings";

const { api } = vi.hoisted(() => ({
  api: {
    cliAgentState: vi.fn(),
    saveCLIAgentSettings: vi.fn(),
    refreshCLIAgents: vi.fn(),
    devbridge: vi.fn(),
    enableAllDevbridgeSites: vi.fn(),
  },
}));
vi.mock("../api", () => ({ api, errText: String }));

const baseState: CLIAgentState = {
  settings: {
    defaultAgent: "auto",
    permissionMode: "yolo",
    injectContext: true,
    autoInjectMcp: true,
    statusDetection: true,
    agents: {},
  },
  defaultResolved: "claude",
  sessions: [],
  agents: [
    {
      id: "claude",
      name: "Claude",
      detectCmd: "claude",
      description: "Anthropic Claude Code CLI",
      installed: true,
      binaryPath: "/usr/local/bin/claude",
      enabled: true,
      isDefault: true,
      commandOverride: "",
      extraArgs: "",
      previewCommand: "claude --dangerously-skip-permissions",
      yoloArgs: "--dangerously-skip-permissions",
      autoArgs: "--permission-mode auto",
      supportsAutoMcp: true,
      promptMode: "argv-sep",
    },
    {
      id: "antigravity",
      name: "Antigravity",
      detectCmd: "agy",
      description: "Google Antigravity CLI",
      installed: true,
      binaryPath: "/Users/me/.local/bin/agy",
      enabled: true,
      isDefault: false,
      commandOverride: "",
      extraArgs: "",
      previewCommand: "agy --dangerously-skip-permissions",
      yoloArgs: "--dangerously-skip-permissions",
      autoArgs: "--mode auto",
      supportsAutoMcp: false,
      promptMode: "flag-prompt-interactive",
    },
  ],
};

let root: Root;
let container: HTMLDivElement;

beforeEach(() => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.resetAllMocks();
  api.cliAgentState.mockResolvedValue(baseState);
  api.devbridge.mockResolvedValue({ settings: { enabled: true, write: false, sites: [1] }, sites: [], calls: [] });
  api.saveCLIAgentSettings.mockImplementation(async (s) => ({ ...baseState, settings: s }));
  container = document.createElement("div");
  document.body.append(container);
  root = createRoot(container);
});

afterEach(async () => {
  await act(async () => root.unmount());
  container.remove();
  vi.unstubAllGlobals();
});

it("renders detected CLI agents with command previews and switches permission mode", async () => {
  await act(async () => root.render(<CLIAgentsSettings />));
  expect(container.textContent).toContain("2 个已检测");
  expect(container.textContent).toContain("claude --dangerously-skip-permissions");
  expect(container.textContent).toContain("agy --dangerously-skip-permissions");
  expect(container.textContent).toContain("sitemoment brief");
  expect(container.textContent).toContain("自动注入 SiteMoment 极简上下文提示");

  const manualBtn = Array.from(container.querySelectorAll("button")).find((b) => b.textContent === "Manual")!;
  await act(async () => manualBtn.click());
  expect(api.saveCLIAgentSettings).toHaveBeenCalledWith(
    expect.objectContaining({ permissionMode: "manual" }),
  );
});
