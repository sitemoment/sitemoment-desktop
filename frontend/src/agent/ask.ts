export interface AskAgentDetail {
  siteId?: number;
  prompt: string;
  autoSend?: boolean;
  preferCli?: boolean;
}

export const askAgentEvent = "sitemoment:agent-ask";

export function askAgent(detail: AskAgentDetail): void {
  window.dispatchEvent(new CustomEvent<AskAgentDetail>(askAgentEvent, { detail }));
}
