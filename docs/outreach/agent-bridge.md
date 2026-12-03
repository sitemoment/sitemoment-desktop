# Agent bridge

OutreachDex does not call model APIs. Analysis and drafting are done by the Claude Code or Codex the user already uses. Contact analysis, reply drafting, list preparation and reading the intent of incoming mail all happen in the global **Agent workspace**: like Orca, it runs the user's own CLI interactively in a real **PTY terminal**, keeps the raw terminal output, and the CLI reads and writes the workspace through the OutreachDex MCP server.

The app bundles neither assistant. When one isn't installed, the Agent pane and Settings show the vendor's install command and how to sign in. The assistant runs only in the terminal: there is no background analysis queue, no automatic analysis, and no generation outside a session (see [Table AI fields](#table-ai-fields-hostgenerate)).

User-facing behavior is described in the help center: [Analysis and playbooks](help/04-analysis.md) and [Agent workspace](help/09-agent.md).

## Current context

The desktop app updates the current contact and document serially with `context.set`; MCP exposes only the read-only `context.get`, and contact names come from the actual records. When a new question refers to "this person", the Agent reads the current selection once and pins that slug for the task; a task that names someone explicitly uses that person instead. Tasks already in progress keep their original target. Context is isolated per workspace, and no text is ever typed into a CLI's permission prompt automatically.

## Projects

A workspace can hold several outreach efforts as projects: a contact's `Campaign` is its project (see [data model](data-model.md#projects)). The Agent is told, in its instructions and in every task that is pinned to a person, that the person's `Campaign` is their project; before analysing or drafting for them it reads that project's brief with `campaign.get` when there is one, and it never uses another project's brief, documents, people, lists or business context for them, nor mixes people of different projects in one draft or summary. A business context playbook with `campaign: <project>` applies only to that project's people. `context.get` reports the project scope the person has selected in the sidebar (`project_scope`: `all`, `project` with its name, or `none`) and the current contact's project (`contact_project`); the "Sync & summarize" task follows that scope (one project's people, or all of them grouped by project). These are the code's instructions in `agentInstructions` and the task prompts (`internal/app/terminal.go`); like the other safety rules they can't be overridden by a playbook.

The quick tasks ("Understand", "Draft reply", "Sync & summarize") and the hand-offs from other pages ("Ask Agent", "Agent drafts reply", "Agent reply", list preparation) each start a new CLI session with an initial task passed as a CLI launch argument; nothing is injected into an existing PTY. Replies are only saved as drafts and reference the real incoming Message-ID. `mail.accounts` returns the current workspace's incoming accounts (no credentials) and `mail.sync` reuses the normal incoming sync and contact matching; neither can approve or send. Sync applies to a configured mailbox; with several accounts and no instruction from the user, the Agent asks first.

## Agent workspace

The sidebar button or ⌘ / Ctrl+J opens a fixed right-hand pane that takes part in the layout and never covers the main page. Hiding it does not stop the process. It supports multiple sessions, switching assistants, terminal input and scrollback. The working directory and MCP binding are the current workspace; switching workspaces never rebinds an existing session to the new folder.

Documents open in the central area, the contact list stays on the left and the Agent terminal on the right; in a narrow window the panes stay side by side and the main navigation collapses to icons. The document list can be filtered; the terminal uses the standard xterm.js search add-on to find text in the scrollback. Session names, the chosen assistant and the last selection are stored in per-workspace local UI preferences; PTY output is persisted in SQLite. The connection state only means the CLI process is still running; task progress and permission prompts are shown by the terminal itself.

- `creack/pty` starts the local `codex` / `claude`; the front end renders a real terminal with xterm.js, with IME input, ANSI and resizing. The CLI is found in its configured path or the standard install locations (`PATH`, `~/.local/bin`, `~/.bun/bin`, nvm, Homebrew); when it is not found, the app shows how to install it, or its path can be set in Settings. Extra Claude Code commands, one per account (wrappers such as `claude2` that set `CLAUDE_CONFIG_DIR` and run `claude`), are listed in Settings or found beside it, and each can start its own sessions.
- Codex is configured per process with `-c mcp_servers.outreachdex=…` and `env_vars`; Claude uses `--mcp-config`. Both start `outreachdex mcp --workspace <dir>` (the app's own executable). The bridge address and token (`OUTREACHDEX_MCP_ENDPOINT`, `OUTREACHDEX_MCP_TOKEN`) are passed only through the child process environment, never written to a global MCP config or to command-line arguments; Codex names them in `env_vars`, Claude's MCP server inherits them. `OUTREACHDEX_TERMINAL_SESSION` identifies the terminal session so that each MCP call is attributed to it. Codex runs with `--no-alt-screen` to keep scrollback and `--no-daemon` so the app owns the process lifetime, with the `workspace-write` sandbox and the `on-request` approval mode.
- Output is written to the local SQLite tables `terminals` / `terminal_output` as ordered binary chunks, avoiding UTF-8 splits across frames and duplicate replays. The UI lists the latest 100 sessions and keeps 20,000 lines of screen scrollback; every received chunk stays in the local database. At most 6 terminals run at once. Quitting ends the processes; on the next launch old sessions are read-only logs, not resumed CLI processes. Start a new session and use the CLI's own resume feature if needed.
- Document changes go MCP → the desktop workspace owner, which routes them to an open kit editor, or to the workspace's headless kit when no editor is open. `document.create` / `document.replace` can maintain `notes/` and `campaigns/`; dossiers are still only changed in agent-owned sections, and drafts still go through the draft tools.
- Sign-in, workspace trust and CLI permission prompts are shown in the terminal. The app never confirms on the user's behalf; a plain "New session" waits for user input. Before quitting, the app checks for active terminals in every workspace. Terminal output stays on this computer; no message is ever sent to a real contact.

Codex configuration follows the [official MCP documentation](https://developers.openai.com/codex/mcp/) and the [configuration reference](https://developers.openai.com/codex/config-reference/), checked against the local CLI's options.

## Progress reporting and showing results

- Every MCP call, including refusals, is recorded against its terminal session and shown as readable progress in the Agent pane ("Agent progress").
- The Agent reports status with `task.report` (`working` with optional `done` / `total` for batches, `done`, `needs_input`, `blocked`).
- The Agent shows results with `ui.open` (a contact, a draft, a document or a list). It never takes keyboard focus from the terminal and never replaces something the user is editing; in that case the result is offered as a suggestion instead.
- Every change made for a person (`dossier.write_section`, `contact.update`, `channel.add`, `draft.save`, `list.draft_save`, `contact.follow_up`) is also appended to that person's memory (`memory/<slug>.md`) as a `change` entry.

## Components

```
outreachdex (desktop app, owner of the open workspaces)
  ├─ internal/app/terminal.go  PTY sessions for codex / claude (creack/pty)
  ├─ internal/app/mcp.go       the bridge: 127.0.0.1 on a random port, a random token per terminal
  └─ internal/service/agent.go the tool catalog and execution (business tools + kit tools)
outreachdex mcp --workspace <dir>   (stdio MCP server started by the CLI, cli.go)
  └─ forwards tools/list and tools/call, one connection each, to the desktop app with the
     token; answers initialize and ping itself; no business logic of its own
```

- The MCP server refuses to start unless it was started from one of the app's terminals (`OUTREACHDEX_MCP_ENDPOINT` or `OUTREACHDEX_MCP_TOKEN` missing), and the app answers only requests with a terminal's token (compared in constant time), which is revoked when that terminal exits. The workspace and session come from the token, not from the request, so a terminal can only reach its own workspace. So all writes go through the single workspace owner and its open editors, and the bridge stops when the app quits.
- **Kit tools.** For every kit the app ships, the tools of Kition's agent binding are generated from the kit's manifest (`kits/<kit>/kit.json`, its agent prefix) and the bundle's `schemas/mcp-tools.schema.json`: `table_commands` / `note_commands` (search the kit's commands, with their parameter and output schemas), `table_run` / `note_run` (run commands as steps) and `table_check` / `note_check` (`document.check`). The options OutreachDex doesn't offer (`draft`, `preview`, `target`) are removed from the published input schemas. The table tools work only on `contacts.ktable`, the note tools only on Markdown under `notes/` and `campaigns/` (including each project's folder); dossiers, drafts and memory have their own tools. Writes carry the `agent` origin and go through the open editor when there is one, so they show up live.
- The bundle's `kition-kits-mcp` isn't used: it starts its own kits and writes files itself, so an open editor wouldn't get its writes, and its calls wouldn't be recorded in the session's activity or the person's memory.

## MCP tools

Business tools only do what is specific to this app; generic table and document operations are the kits' own commands, through the kit tools above.

| Tool | Read / write | Purpose |
|---|---|---|
| `context.get` | read | The contact (with its project, `contact_project`) and document currently shown in the UI for this workspace, and the selected project scope (`project_scope`) |
| `workspace.guide` | read | Playbooks (purposes and business contexts; a context's `campaign` limits it to one project), the projects, stages with roles, profile fields, outreach daily limit, writing preferences |
| `memory.read` | read | The person's Agent memory: dated facts, insights, preferences, commitments, questions and earlier changes |
| `memory.append` | write | Add one `fact` / `insight` / `preference` / `commitment` / `question` to the person's memory |
| `preferences.add` | write | Remember a writing preference of the workspace owner (`preferences.md`) |
| `contact.get` | read | One contact: table row, all channels, dossier and drafts |
| `contact.search` | read | Find people by name, affiliation, project (`Campaign`) or stage; each result has its `slug` and `project`; `project` limits the search to one project (`""`: people without one) |
| `timeline.get` | read | A person's latest N interactions, including email bodies and recorded notes |
| `campaign.get` | read | A project's brief (`campaigns/<name>.md`, `exists: false` when there is none) and the paths of its working material in `campaigns/<name>/` (`documents`, and other `files`) |
| `dossier.write_section` | write | Replace an agent-owned dossier section (`analysis` or `channels`), wrapped in `<!-- agent:<section> -->`, through a minimal kit.note edit |
| `contact.update` | write | Only `AI summary`, `Next action` and `Stage` (origin `system:agent`) |
| `contact.follow_up` | write | Set (`date` or `days`) or clear the follow-up reminder; nothing is sent |
| `channel.add` | write | A newly found channel with `Verified = false`; `source` is required |
| `draft.save` | write | Create or edit a draft with `status: draft`; cannot approve or send |
| `source.list` | read | Connected data sources with sync status and match counts; no credentials |
| `source.sync` | write | Pull new people and events from a data source (read-only toward the source) |
| `source.facts` | read | Declared source attributes for a contact, with source name and sync time |
| `source.people` | read | Search all source users, including people who are not contacts yet |
| `source.person` | read | One source person: facts, attribute changes and events with evidence paths |
| `mail.accounts` | read | Connected incoming mailboxes and sync status; no credentials |
| `mail.sync` | write | Sync a connected incoming mailbox and match messages to contacts; never sends |
| `list.all` / `list.get` | read | Outreach lists, their filters, counts and members (with why each was selected) |
| `list.draft_save` | write | Save the draft for one list member (creating the contact from the source if needed) |
| `list.decline` | write | Mark a list member as not worth contacting now, with a reason |
| `task.report` | — | Report task status to the Agent pane |
| `ui.open` | — | Show a contact, draft, document or list in the main area without taking focus |
| `document.list` / `document.read` | read | List workspace Markdown; reading includes live editor contents |
| `document.create` | write | Create Markdown in `notes/` or `campaigns/` (a brief, or a document in a project's folder `campaigns/<name>/`); never overwrites an existing file |
| `document.replace` | write | Replace a unique exact match in `notes/` or `campaigns/`; rejects stale or ambiguous edits |
| `table_commands` / `note_commands` | read | Search a kit's commands and their schemas |
| `table_run` / `note_run` | write | Run kit commands on `contacts.ktable`, or on Markdown in `notes/` / `campaigns/` |
| `table_check` / `note_check` | read | The kit's diagnostics for the document |

**There is no sending tool.** The Agent cannot move a draft to `approved` or `sent`. Approval and sending are page actions only and have no MCP route. Approval stores the file hash; any change to the content invalidates it.

The generic table tools can reorganize the whole contacts table, and the field restrictions on business tools are not a file-system sandbox. Shell and file permissions of the CLI remain the CLI's own permission prompts, decided by the user. Do not give an untrusted agent unrestricted shell access.

## Table AI fields (`host/generate`)

`AI summary` in the `contacts` table is a table AI field. Its "Run" button in the editor needs the host to answer the kit's `host/generate`, which a page using `@kition/embed` 0.5.0 can't do yet ([kition-sdk#9](https://github.com/KitionAI/kition-sdk/issues/9)), so the editor doesn't offer it. Until then the Agent fills `AI summary` (and `Next action`) with `contact.update`, which the "Understand" task asks for. The earlier version's one-shot, tool-free `claude -p` for AI fields wasn't ported.
