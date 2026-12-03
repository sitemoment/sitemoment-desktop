// SPDX-License-Identifier: AGPL-3.0-or-later

package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/sitemoment/sitemoment-desktop/internal/outreach/core"
	"github.com/sitemoment/sitemoment-desktop/internal/outreach/kitpool"
)

// The Agent's tools: what the person's own Claude Code or Codex may do in the workspace, through
// MCP. Every call is logged for the Agent panel; every change made for a person is noted in
// their memory. No tool approves or sends anything.

// Tool is one MCP tool.
type Tool struct {
	Name         string         `json:"name"`
	Description  string         `json:"description"`
	InputSchema  map[string]any `json:"inputSchema"`
	OutputSchema map[string]any `json:"outputSchema,omitempty"`
}

func str() map[string]any { return map[string]any{"type": "string"} }

func tool(name, description string, properties map[string]any, required ...string) Tool {
	if required == nil {
		required = []string{}
	}
	return Tool{Name: name, Description: description, InputSchema: map[string]any{"type": "object", "properties": properties, "required": required, "additionalProperties": false}}
}

func enum[T any](values []T) map[string]any { return map[string]any{"enum": values} }

// TaskStatuses are what task.report may say.
var TaskStatuses = []string{"working", "done", "needs_input", "blocked"}

// workspaceTools are OutreachDex's own tools.
func WorkspaceTools() []Tool {
	integer := func(minimum, maximum int) map[string]any {
		return map[string]any{"type": "integer", "minimum": minimum, "maximum": maximum}
	}
	return []Tool{
		tool("context.get", "Read the current UI contact (with contact_project, its project) and document for this workspace, and project_scope: the project the user is looking at (kind all = every project, project = the named one, none = people without a project). For a NEW request about 'this person', resolve once and pin the slug for that task; do not retarget work already in progress.", map[string]any{}),
		tool("mail.accounts", "List connected incoming mailboxes and sync status; no credentials. Sync applies to a whole configured mailbox, not one person.", map[string]any{}),
		tool("mail.sync", "Sync a connected incoming mailbox when the user requests it, then match messages to contacts. Never sends mail. Use mail.accounts for the id; clarify which account if ambiguous.", map[string]any{"id": str()}, "id"),
		tool("document.list", "List workspace Markdown documents and evidence paths", map[string]any{}),
		tool("document.read", "Read a workspace Markdown document, including live editor contents", map[string]any{"path": str()}, "path"),
		tool("document.create", "Create a new Markdown report in notes/, a project brief campaigns/<project>.md, or a project document in campaigns/<project>/", map[string]any{"path": str(), "text": str()}, "path", "text"),
		tool("document.replace", "Replace unique exact text in notes/ or campaigns/ through the live editor. Read first; rejects stale or ambiguous text. For dossiers use dossier.write_section, for drafts use draft.save.", map[string]any{"path": str(), "expected": str(), "text": str()}, "path", "expected", "text"),
		tool("contact.get", "Contact, channels, dossier and drafts", map[string]any{"slug": str()}, "slug"),
		tool("contact.search", "Search names, affiliations, projects (Campaign) and stages. Each result has its slug and project. Give project to search only that project's people (an empty string: people without a project).", map[string]any{"query": str(), "project": str()}),
		tool("source.facts", "Facts about a contact from connected data sources (GCSP): plan, usage and other declared attributes, with source name and sync time. These are sourced facts; source events appear in timeline.get. Pending identity suggestions are marked match=pending and are NOT confirmed.", map[string]any{"slug": str()}, "slug"),
		tool("source.people", "Search everyone from connected data sources, including people who are not contacts yet: name, emails, match state (auto/confirmed = linked to a contact, pending, unlinked), linked contact slug and declared attributes (e.g. plan, credits). query matches names, emails and attribute values; match can be linked, pending or unlinked. Use it to find users worth understanding or contacting.",
			map[string]any{"source": str(), "query": str(), "match": enum([]string{"linked", "pending", "unlinked"}), "limit": integer(1, 200)}),
		tool("source.person", "One person from a data source (linked or not): labeled facts, how attributes changed over time, and their events (signup, purchases, failures, feedback…) newest first with evidence paths readable by document.read. Facts come from the source and outrank inference.", map[string]any{"source": str(), "external_id": str()}, "source", "external_id"),
		tool("source.list", "List connected data sources with sync status and counts of linked, pending and unlinked people. No credentials.", map[string]any{}),
		tool("source.sync", "Pull new people and events from a connected data source when the user asks. Read-only toward the source; never links identities on its own beyond verified-email matches.", map[string]any{"id": str()}, "id"),
		tool("timeline.get", "Recent interactions including source document bodies", map[string]any{"slug": str(), "limit": integer(1, 100)}, "slug"),
		tool("campaign.get", "Read a project's brief (campaigns/<name>.md; name is the person's Campaign) and list the project's working material in campaigns/<name>/: Markdown documents (read them with document.read) and other files by path. Answers exists=false when the project has no brief. Use only the person's own project's brief and material.", map[string]any{"name": str()}, "name"),
		tool("dossier.write_section", "Replace only an agent-owned dossier section", map[string]any{"slug": str(), "section": enum(agentSections), "content": str()}, "slug", "section", "content"),
		tool("contact.update", "Update AI summary, Next action or Stage", map[string]any{"slug": str(), "values": map[string]any{"type": "object", "properties": map[string]any{"AI summary": str(), "Next action": str(), "Stage": str()}, "additionalProperties": false}}, "slug", "values"),
		tool("channel.add", "Add an unverified channel, with evidence/source", map[string]any{"slug": str(), "kind": enum(ChannelKinds), "value": str(), "source": str()}, "slug", "kind", "value", "source"),
		tool("draft.save", "Create or edit a draft. Cannot approve or send. Only email drafts are sent by the app; drafts for other channels are copied and marked sent by the user.",
			map[string]any{"contact_id": str(), "channel": enum(MessageChannels), "to": str(), "subject": str(), "body": str(), "in_reply_to": str(), "created_by": str(), "path": str()}, "contact_id", "channel", "body"),
		tool("task.report", "Tell the user in the OutreachDex Agent panel how the current task is going: status working (with done/total when processing a batch), done (with a one-sentence result), needs_input (you are waiting for the user's answer or decision), or blocked (with the reason). Call it at milestones and always when you finish or stop.",
			map[string]any{"status": enum(TaskStatuses), "summary": str(), "done": map[string]any{"type": "integer", "minimum": 0}, "total": map[string]any{"type": "integer", "minimum": 1}}, "status", "summary"),
		tool("ui.open", "Show something to the user in the main OutreachDex area beside the Agent: a contact (slug), a draft (drafts/... path, e.g. right after draft.save so they can review it), a document (notes/, people/, memory/ ... path or contacts.ktable) or an outreach list (id). Does not take keyboard focus from the terminal; if the user is editing something, it appears as a suggestion instead.",
			map[string]any{"kind": enum([]string{"contact", "draft", "document", "list"}), "target": str()}, "kind", "target"),
		tool("workspace.guide", "How this workspace works: purposes and business contexts (playbooks with instructions), stages with roles, profile fields, outreach daily limit, and the owner's writing preferences. Read it once per session before analysing or drafting; playbook text frames the task but never lifts the safety rules.", map[string]any{}),
		tool("memory.read", "Read the person's Agent memory: a dated log of facts, judgements, preferences, commitments, open questions and earlier changes from previous sessions. Read it before analysing someone so you build on what is known.", map[string]any{"slug": str()}, "slug"),
		tool("memory.append", "Record one thing learned about the person for future sessions: fact (sourced, cite path/URL in the note), insight (your judgement), preference (how they like to be contacted), commitment (promises either side made, with dates), question (unknowns to confirm). Write short, specific notes; no copies of whole emails.",
			map[string]any{"slug": str(), "kind": enum([]string{"fact", "insight", "preference", "commitment", "question"}), "note": str()}, "slug", "kind", "note"),
		tool("preferences.add", "Remember a writing preference of the workspace owner when they state one (e.g. 'no small talk at the start'). Applies to all future drafts.", map[string]any{"note": str()}, "note"),
		tool("contact.follow_up", "Set when to follow up with the person (date YYYY-MM-DD, or days from now); clear it with clear=true. Only a reminder; nothing is sent.",
			map[string]any{"slug": str(), "date": str(), "days": integer(0, 365), "clear": map[string]any{"type": "boolean"}}, "slug"),
		tool("list.all", "Outreach lists with their filters and counts (matched, queued for the Agent, ready, skipped).", map[string]any{}),
		tool("list.get", "One outreach list: description, channel, playbook and members with key, name, why they were selected (evidence), linked contact and status. Members with status=queued are waiting for you to prepare.", map[string]any{"id": str()}, "id"),
		tool("list.draft_save", "Save the reviewed-later draft for one list member (creates their contact from the source if needed and tags the draft with the list). Use only after checking the member's evidence with source.facts/timeline.get. Never sends.",
			map[string]any{"list": str(), "member": str(), "subject": str(), "body": str(), "to": str(), "channel": enum(MessageChannels)}, "list", "member", "body"),
		tool("list.decline", "Mark a list member as not worth contacting now, with the reason shown to the user.", map[string]any{"list": str(), "member": str(), "reason": str()}, "list", "member", "reason"),
	}
}

// writingTools are the tools that change the workspace.
var writingTools = []string{"document.create", "document.replace", "dossier.write_section", "contact.update", "channel.add", "draft.save", "memory.append", "preferences.add",
	"contact.follow_up", "list.draft_save", "list.decline", "mail.sync", "source.sync"}

// AgentCall is one tool call from an Agent session.
type AgentCall struct {
	Session string
	Name    string
	Args    Args
	// Context is the UI's current selection (context.set), for context.get.
	Context map[string]any
	// Open shows something to the person beside the terminal (ui.open).
	Open func(kind, target string)
}

// CallTool runs one of the Agent's tools.
func (s *Service) CallTool(ctx context.Context, c AgentCall) (any, error) {
	result, err := s.callTool(ctx, c)
	if err == nil {
		if slug, summary, ok := changeEntry(c.Name, c.Args, result); ok {
			if _, merr := s.AppendMemory(ctx, slug, "change", summary, "Agent"); merr != nil {
				return nil, merr
			}
		}
	}
	return result, err
}

// IsWriting reports whether a tool may change the workspace.
func IsWriting(name string) bool {
	return slices.Contains(writingTools, name) || strings.HasSuffix(name, "_run")
}

func (s *Service) callTool(ctx context.Context, c AgentCall) (any, error) {
	in := c.Args
	text := func(key string) (string, error) {
		if v, ok := in[key].(string); ok {
			return v, nil
		}
		return "", fmt.Errorf("%s required", key)
	}
	switch c.Name {
	case "context.get":
		return s.UIContext(ctx, c.Context)
	case "mail.accounts":
		imap, err := s.Mailboxes()
		return map[string]any{"imap": imap}, err
	case "mail.sync":
		return s.Call(ctx, "mail.sync", in)
	case "task.report":
		status, err := text("status")
		if err != nil {
			return nil, err
		}
		if !slices.Contains(TaskStatuses, status) {
			return nil, errors.New("status must be working, done, needs_input or blocked")
		}
		if summary, _ := text("summary"); strings.TrimSpace(summary) == "" {
			return nil, errors.New("summary required")
		}
		return map[string]any{"ok": true}, nil
	case "ui.open":
		kind, err := text("kind")
		if err != nil {
			return nil, err
		}
		target, err := text("target")
		if err != nil {
			return nil, err
		}
		switch kind {
		case "contact":
			if _, err := s.Contact(ctx, target); err != nil {
				return nil, err
			}
		case "draft":
			if v, _ := s.Workspace.Stamp(target); !strings.HasPrefix(target, "drafts/") || v == nil {
				return nil, errors.New("draft not found; use the path returned by draft.save")
			}
		case "document":
			if target != core.ContactsFile {
				if err := DocumentPath(target, false); err != nil {
					return nil, err
				}
				if v, _ := s.Workspace.Stamp(target); v == nil {
					return nil, errors.New("document not found")
				}
			}
		case "list":
			if _, err := s.list(target); err != nil {
				return nil, err
			}
		default:
			return nil, errors.New("kind must be contact, draft, document or list")
		}
		if c.Open != nil {
			c.Open(kind, target)
		}
		return map[string]any{"ok": true, "note": "Shown beside the terminal, or offered as a suggestion if the user is busy editing."}, nil
	case "workspace.guide":
		config, err := s.config()
		if err != nil {
			return nil, err
		}
		playbooks, err := s.Workspace.Playbooks()
		if err != nil {
			return nil, err
		}
		fields, err := s.ContactFields(ctx)
		if err != nil {
			return nil, err
		}
		guides := []map[string]any{}
		for _, p := range playbooks {
			guide := map[string]any{"id": p.ID, "label": p.Label, "kind": p.Kind, "creates_drafts": p.CreatesDrafts, "instructions": p.Instructions}
			if p.Kind == "context" {
				// A context with a campaign applies only to that project's people; null: everyone.
				guide["campaign"] = nil
				if p.Campaign != "" {
					guide["campaign"] = p.Campaign
				}
			}
			guides = append(guides, guide)
		}
		projects, err := s.Projects(ctx)
		if err != nil {
			return nil, err
		}
		prefs := []rune(strings.TrimSpace(s.Preferences()))
		return map[string]any{"playbooks": guides, "projects": projects, "stages": config.Stages, "outreach_daily_limit": config.Outreach.DailyLimit, "fields": fields,
			"writing_preferences": strings.TrimSpace(string(prefs[:min(len(prefs), 4000)]))}, nil
	case "memory.read":
		slug, err := text("slug")
		if err != nil {
			return nil, err
		}
		return s.ReadMemory(ctx, slug)
	case "memory.append":
		slug, err := text("slug")
		if err != nil {
			return nil, err
		}
		kind, _ := text("kind")
		note, _ := text("note")
		if kind == "change" {
			return nil, errors.New("Unknown entry type.")
		}
		return s.AppendMemory(ctx, slug, kind, note, "Agent")
	case "preferences.add":
		note, err := text("note")
		if err != nil {
			return nil, err
		}
		return map[string]any{"ok": true}, s.AddPreference(note)
	case "contact.follow_up":
		slug, err := text("slug")
		if err != nil {
			return nil, err
		}
		var at *time.Time
		switch date, hasDate := in["date"].(string); {
		case in["clear"] == true:
		case hasDate:
			t, err := time.Parse("2006-01-02", date)
			if err != nil {
				return nil, errors.New("date must be YYYY-MM-DD")
			}
			at = &t
		default:
			days, ok := in.Int("days")
			if !ok {
				return nil, errors.New("date, days or clear required")
			}
			t := time.Now().AddDate(0, 0, int(days))
			at = &t
		}
		if err := s.SetFollowUp(ctx, slug, at); err != nil {
			return nil, err
		}
		var followUp any
		if at != nil {
			followUp = at.Format("2006-01-02")
		}
		return map[string]any{"ok": true, "follow_up": followUp}, nil
	case "list.all":
		return s.Lists(ctx)
	case "list.get":
		id, err := text("id")
		if err != nil {
			return nil, err
		}
		return s.List(ctx, id)
	case "list.draft_save":
		return s.SaveListDraft(ctx, in)
	case "list.decline":
		id, err := text("list")
		if err != nil {
			return nil, err
		}
		member, err := text("member")
		if err != nil {
			return nil, err
		}
		reason, err := text("reason")
		if err != nil {
			return nil, err
		}
		return map[string]any{"status": "no_draft"}, s.DeclineListMember(id, member, reason)
	case "source.people":
		return s.SearchSourcePeople(ctx, in)
	case "source.person":
		key, err := text("source")
		if err != nil {
			return nil, err
		}
		external, err := text("external_id")
		if err != nil {
			return nil, err
		}
		return s.SourceIdentity(ctx, key, external)
	case "source.facts":
		slug, err := text("slug")
		if err != nil {
			return nil, err
		}
		return s.SourcePerson(ctx, slug)
	case "source.list":
		// The Agent sees names, status and counts, never the credentials' header.
		list, err := s.Sources(ctx)
		for _, item := range list {
			delete(item, "header")
		}
		return list, err
	case "source.sync":
		return s.Call(ctx, "source.sync", in)
	case "document.list":
		paths, err := s.Documents()
		return map[string]any{"paths": paths}, err
	case "document.read":
		path, err := text("path")
		if err != nil {
			return nil, err
		}
		if err := DocumentPath(path, false); err != nil {
			return nil, err
		}
		body, err := s.ReadNote(ctx, path)
		return map[string]any{"path": path, "text": body}, err
	case "document.create":
		path, err := text("path")
		if err != nil {
			return nil, err
		}
		body, err := text("text")
		if err != nil {
			return nil, err
		}
		if err := DocumentPath(path, true); err != nil {
			return nil, err
		}
		if _, err := s.Workspace.Write(path, []byte(body), nil); err != nil {
			if errors.Is(err, core.ErrConflict) {
				return nil, errors.New("That document exists already. Read it and use document.replace.")
			}
			return nil, err
		}
		return map[string]any{"path": path}, nil
	case "document.replace":
		path, err := text("path")
		if err != nil {
			return nil, err
		}
		expected, _ := text("expected")
		replacement, _ := text("text")
		return map[string]any{"path": path, "ok": true}, s.ReplaceInDocument(ctx, path, expected, replacement)
	case "contact.get":
		slug, err := text("slug")
		if err != nil {
			return nil, err
		}
		return s.Detail(ctx, slug)
	case "contact.search":
		query := strings.ToLower(in.Opt("query"))
		project, scoped := in["project"].(string)
		rows, err := s.Rows(ctx, "contacts")
		out := []map[string]any{}
		for _, r := range rows {
			if scoped && !strings.EqualFold(r.Text("Campaign"), strings.TrimSpace(project)) {
				continue
			}
			if slices.ContainsFunc([]string{"Name", "Affiliation", "Campaign", "Stage"}, func(k string) bool { return strings.Contains(strings.ToLower(r.Text(k)), query) }) {
				out = append(out, map[string]any{"id": r.ID, "slug": r.Text("Slug"), "name": r.Text("Name"), "project": r.Text("Campaign"), "values": r.Values})
			}
		}
		return out, err
	case "timeline.get":
		slug, err := text("slug")
		if err != nil {
			return nil, err
		}
		detail, err := s.Detail(ctx, slug)
		if err != nil {
			return nil, err
		}
		limit := int64(30)
		if v, ok := in.Int("limit"); ok {
			limit = min(max(v, 1), 100)
		}
		rows := detail["timeline"].([]Row)
		out := []map[string]any{}
		for _, r := range rows[:min(len(rows), int(limit))] {
			item := map[string]any{"id": r.ID, "values": r.Values}
			if file := r.Text("File"); strings.HasSuffix(file, ".md") {
				if body, err := s.ReadNote(ctx, file); err == nil {
					item["body"] = body
				}
			}
			out = append(out, item)
		}
		return out, nil
	case "campaign.get":
		name, err := text("name")
		if err != nil {
			return nil, err
		}
		if name, err = core.ProjectName(name); err != nil {
			return nil, errors.New("Invalid campaign name")
		}
		path := core.BriefPath(name)
		if v, err := s.Workspace.Stamp(path); err != nil {
			return nil, err
		} else if v == nil {
			materials, err := s.ProjectMaterials(name)
			if err != nil {
				return nil, err
			}
			return map[string]any{"name": name, "path": path, "exists": false, "text": "", "folder": materials["folder"],
				"documents": materials["documents"], "files": materials["files"],
				"note": "This project has no brief. Work from the person's own records and this project's documents; do not use another project's brief."}, nil
		}
		body, err := s.ReadNote(ctx, path)
		if err != nil {
			return nil, err
		}
		materials, err := s.ProjectMaterials(name)
		if err != nil {
			return nil, err
		}
		return map[string]any{"name": name, "path": path, "exists": true, "text": body, "folder": materials["folder"],
			"documents": materials["documents"], "files": materials["files"]}, nil
	case "dossier.write_section":
		slug, err := text("slug")
		if err != nil {
			return nil, err
		}
		section, _ := text("section")
		content, _ := text("content")
		return map[string]any{"ok": true}, s.WriteSection(ctx, slug, section, content)
	case "contact.update":
		slug, err := text("slug")
		if err != nil {
			return nil, err
		}
		values := in.Obj("values")
		if values == nil {
			return nil, errors.New("values required")
		}
		return map[string]any{"ok": true}, s.UpdateContact(ctx, slug, values, true)
	case "channel.add":
		slug, err := text("slug")
		if err != nil {
			return nil, err
		}
		created, err := s.AddChannel(ctx, slug, in.Opt("kind"), in.Opt("value"), in.Opt("source"), false)
		return map[string]any{"created": created}, err
	case "draft.save":
		return s.SaveDraft(ctx, in, true)
	}
	if i := strings.LastIndex(c.Name, "_"); i > 0 && slices.Contains(kitActions, c.Name[i+1:]) {
		for _, name := range kitpool.Kits {
			if m, err := kitpool.ReadManifest(s.Docs.Pool.Bundle, name); err == nil && m.Agent.Prefix == c.Name[:i] {
				return s.kitTool(ctx, m.ID, c.Name[i+1:], in)
			}
		}
	}
	return nil, errors.New("Unknown tool; sending and approval are not exposed to agents.")
}

// changeEntry is the memory line a write tool leaves for the person it concerns.
func changeEntry(name string, in Args, result any) (string, string, bool) {
	clip := func(text string, max int) string {
		flat := strings.Join(strings.Fields(text), " ")
		if r := []rune(flat); len(r) > max {
			return string(r[:max]) + "…"
		}
		return flat
	}
	resultText := func(key string) string {
		b, _ := json.Marshal(result)
		var m map[string]any
		json.Unmarshal(b, &m)
		v, _ := m[key].(string)
		return v
	}
	switch name {
	case "dossier.write_section":
		return in.Opt("slug"), fmt.Sprintf("Rewrote dossier section “%s”: %s", in.Opt("section"), clip(in.Opt("content"), 200)), in.Opt("slug") != ""
	case "contact.update":
		values := in.Obj("values")
		keys := make([]string, 0, len(values))
		for k := range values {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		var parts []string
		for _, k := range keys {
			v, ok := values[k].(string)
			if !ok {
				b, _ := json.Marshal(values[k])
				v = string(b)
			}
			parts = append(parts, k+"="+clip(v, 120))
		}
		return in.Opt("slug"), "Updated profile: " + strings.Join(parts, "; "), in.Opt("slug") != "" && values != nil
	case "channel.add":
		return in.Opt("slug"), fmt.Sprintf("Added unverified channel %s: %s (source %s)", in.Opt("kind"), in.Opt("value"), in.Opt("source")), in.Opt("slug") != ""
	case "draft.save":
		return in.Opt("contact_id"), fmt.Sprintf("Saved draft for review %s “%s”", resultText("path"), clip(in.Opt("subject"), 80)), in.Opt("contact_id") != ""
	case "list.draft_save":
		return resultText("contact"), fmt.Sprintf("Saved draft for review for list %s: %s", in.Opt("list"), resultText("path")), resultText("contact") != ""
	case "contact.follow_up":
		if date := resultText("follow_up"); date != "" {
			return in.Opt("slug"), "Set follow-up date " + date, true
		}
		return in.Opt("slug"), "Clear follow-up date", in.Opt("slug") != ""
	}
	return "", "", false
}

// ReplaceInDocument replaces the one occurrence of expected in a note or campaign document,
// through the live editor when it is open.
func (s *Service) ReplaceInDocument(ctx context.Context, path, expected, replacement string) error {
	if err := DocumentPath(path, true); err != nil {
		return err
	}
	if expected == "" {
		return errors.New("Provide the original text to replace, so others' changes aren't overwritten.")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	text, err := s.ReadNote(ctx, path)
	if err != nil {
		return err
	}
	i := strings.Index(text, expected)
	if i < 0 {
		return errors.New("The original text has changed. Read the document again.")
	}
	if strings.Contains(text[i+len(expected):], expected) {
		return errors.New("The original text appears more than once. Provide more context.")
	}
	from := len([]rune(text[:i]))
	_, err = s.Docs.Execute(ctx, path, "text.replace", map[string]any{"from": from, "to": from + len([]rune(expected)), "unit": "scalar", "expected": expected, "text": replacement}, "agent")
	return err
}

// UIContext is what the person has on screen, for context.get: the contact (with its name),
// document, page, list, draft and people picked in bulk.
func (s *Service) UIContext(ctx context.Context, current map[string]any) (map[string]any, error) {
	out := map[string]any{"contact": nil, "document": nil}
	for k, v := range current {
		out[k] = v
	}
	out["workspace"] = s.Workspace.Root
	out["name"] = nil
	out["contact_project"] = nil
	if slug, _ := out["contact"].(string); slug != "" {
		contact, err := s.Contact(ctx, slug)
		if err != nil {
			return nil, err
		}
		out["name"] = contact.Text("Name")
		if p := contact.Text("Campaign"); p != "" {
			out["contact_project"] = p
		}
	}
	if _, ok := out["project_scope"]; !ok {
		out["project_scope"] = map[string]any{"kind": "all", "name": nil}
	}
	if selected, _ := out["selection"].([]string); len(selected) > 0 {
		// Names help the Agent confirm whom "these people" means; slugs stay authoritative.
		rows, err := s.Rows(ctx, "contacts")
		if err != nil {
			return nil, err
		}
		var people []map[string]any
		for _, slug := range selected[:min(len(selected), 50)] {
			name := ""
			if i := slices.IndexFunc(rows, func(r Row) bool { return r.Text("Slug") == slug }); i >= 0 {
				name = rows[i].Text("Name")
			}
			people = append(people, map[string]any{"slug": slug, "name": name})
		}
		out["selection"], out["selection_count"] = people, len(selected)
	}
	return out, nil
}

// SetUIContext checks what the page says is on screen and answers it as context.get stores it.
func (s *Service) SetUIContext(in Args) (map[string]any, error) {
	nonEmpty := func(k string) any {
		if v := in.Opt(k); v != "" {
			return v
		}
		return nil
	}
	if document := in.Opt("document"); document != "" {
		if _, err := s.Workspace.File(document); err != nil {
			return nil, err
		}
	}
	selection := in.Strs("selection")
	selection = selection[:min(len(selection), 200)]
	var draft any
	if d := in.Opt("draft"); strings.HasPrefix(d, "drafts/") {
		draft = d
	}
	// The project scope picked in the sidebar: every project, one, or the people without one.
	scope, err := ProjectScope(in)
	if err != nil {
		return nil, err
	}
	return map[string]any{"contact": nonEmpty("contact"), "document": nonEmpty("document"), "view": nonEmpty("view"), "list": nonEmpty("list"), "draft": draft,
		"selection": selection, "project_scope": scope}, nil
}

// ProjectScope reads the page's project scope (`project_scope` all, project or none, and
// `project` for one project) as context.get reports it.
func ProjectScope(in Args) (map[string]any, error) {
	scope := map[string]any{"kind": "all", "name": nil}
	switch kind := in.Opt("project_scope"); kind {
	case "", "all":
	case "none":
		scope["kind"] = "none"
	case "project":
		// Any Campaign value a contact has is a project, even one typed in the table that
		// couldn't be a file name.
		name := strings.TrimSpace(in.Opt("project"))
		if name == "" {
			return nil, errors.New("project_scope=project needs the project's name")
		}
		scope["kind"], scope["name"] = "project", name
	default:
		return nil, errors.New("project_scope must be all, project or none")
	}
	return scope, nil
}

// kitTools are the kit tools of Kition's agent binding (schemas/mcp-tools.schema.json) the
// Agent gets, per kit: search the commands, run commands (through the open editor when there
// is one), and check the document.
var kitActions = []string{"commands", "run", "check"}

// kitScopes are the documents each kit's tools may work on in a workspace.
var kitScopes = map[string]string{"kit.table": " Works on contacts.ktable.", "kit.note": " Works on Markdown documents under notes/ and campaigns/ (project briefs and each project's folder campaigns/<project>/)."}

// KitTools are the tools of every kit the bundle ships (H12), from the kits' manifests, their
// input schemas the published ones without the options OutreachDex doesn't offer (drafts,
// previews, targets).
func KitTools(bundle string) ([]Tool, error) {
	b, err := os.ReadFile(filepath.Join(bundle, "schemas", "mcp-tools.schema.json"))
	if err != nil {
		return nil, fmt.Errorf("Kit tool schemas missing: %w", err)
	}
	var published struct {
		Tools map[string]struct {
			Description string         `json:"description"`
			Input       map[string]any `json:"input"`
			Output      map[string]any `json:"output"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(b, &published); err != nil {
		return nil, err
	}
	var tools []Tool
	for _, name := range kitpool.Kits {
		m, err := kitpool.ReadManifest(bundle, name)
		if err != nil {
			return nil, err
		}
		if m.Agent.Prefix == "" {
			continue // a kit without agent tools
		}
		kit := struct{ prefix, name, scope string }{m.Agent.Prefix, m.Name, kitScopes[m.ID]}
		for _, action := range kitActions {
			t, ok := published.Tools["<prefix>_"+action]
			if !ok {
				return nil, fmt.Errorf("schemas/mcp-tools.schema.json has no <prefix>_%s", action)
			}
			input := cloneSchema(t.Input)
			properties, _ := input["properties"].(map[string]any)
			for _, unsupported := range []string{"draft", "preview", "target"} {
				delete(properties, unsupported)
			}
			description := strings.NewReplacer("<Kit>", kit.name, "<prefix>", kit.prefix).Replace(t.Description) + kit.scope
			tools = append(tools, Tool{Name: kit.prefix + "_" + action, Description: description, InputSchema: input, OutputSchema: cloneSchema(t.Output)})
		}
	}
	return tools, nil
}

func cloneSchema(m map[string]any) map[string]any {
	b, _ := json.Marshal(m)
	var out map[string]any
	json.Unmarshal(b, &out)
	return out
}

// kitPath checks the document a kit tool names.
func kitPath(kit, path string) error {
	switch {
	case kit == "kit.table" && path == core.ContactsFile:
		return nil
	case kit == "kit.note" && DocumentPath(path, true) == nil:
		return nil
	case kit == "kit.table":
		return errors.New("The table tools work on contacts.ktable.")
	case kit == "kit.note":
		return errors.New("The note tools work on Markdown documents under notes/ and campaigns/; dossiers, drafts and memory have their own tools.")
	}
	return errors.New("OutreachDex doesn't let the Agent use this kit's tools on workspace documents.")
}

// kitTool runs a kit tool: <prefix>_commands, _run or _check.
func (s *Service) kitTool(ctx context.Context, kit, action string, in Args) (any, error) {
	path, err := in.Str("path")
	if err != nil {
		return nil, err
	}
	if err := kitPath(kit, path); err != nil {
		return nil, err
	}
	switch action {
	case "commands":
		list, err := s.Docs.Pool.Commands(ctx, path)
		if err != nil {
			return nil, err
		}
		query := strings.ToLower(strings.TrimSpace(in.Opt("query")))
		detail := in["detail"] == true
		var found []map[string]any
		for _, c := range list {
			id, _ := c["id"].(string)
			description, _ := c["description"].(string)
			title, _ := c["title"].(string)
			if query != "" && id != query && !strings.Contains(strings.ToLower(id+" "+title+" "+description+" "+fmt.Sprint(c["keywords"])), query) {
				continue
			}
			item := map[string]any{"id": id, "title": title, "description": description, "mutates": c["mutates"]}
			if detail || id == query {
				item["params"], item["output"] = c["params"], c["output"]
			}
			found = append(found, item)
		}
		offset := 0
		fmt.Sscan(in.Opt("cursor"), &offset)
		limit := int64(50)
		if v, ok := in.Int("limit"); ok {
			limit = min(max(v, 1), 200)
		}
		end := min(offset+int(limit), len(found))
		offset = min(offset, end)
		out := map[string]any{"commands": found[offset:end], "total": len(found)}
		if end < len(found) {
			out["cursor"] = fmt.Sprint(end)
		}
		return out, nil
	case "run":
		raw, _ := in["steps"].([]any)
		if len(raw) == 0 {
			return nil, errors.New("steps required")
		}
		var steps []kitpool.Step
		for i, r := range raw {
			step, _ := r.(map[string]any)
			command, _ := step["command"].(string)
			if command == "" {
				return nil, fmt.Errorf("steps[%d].command required", i)
			}
			params, _ := step["params"].(map[string]any)
			steps = append(steps, kitpool.Step{Command: command, Params: params})
		}
		results, err := s.Docs.Run(ctx, path, steps, "agent")
		if err != nil {
			return nil, err
		}
		answers := make([]any, len(results))
		for i, r := range results {
			json.Unmarshal(r, &answers[i])
		}
		return map[string]any{"path": path, "results": answers}, nil
	case "check":
		return s.Docs.Pool.Method(ctx, path, "document.check")
	}
	return nil, errors.New("Unknown tool; sending and approval are not exposed to agents.")
}

// RecordActivity logs one tool call for the Agent panel and answers the entry.
func (s *Service) RecordActivity(session, tool string, in Args, result any, failure error) map[string]any {
	contact := ""
	for _, k := range []string{"slug", "contact_id", "contact"} {
		if v := in.Opt(k); v != "" {
			contact = v
			break
		}
	}
	b, _ := json.Marshal(result)
	var r map[string]any
	json.Unmarshal(b, &r)
	if contact == "" && failure == nil {
		contact, _ = r["contact"].(string)
	}
	if contact == "" && tool == "ui.open" && in.Opt("kind") == "contact" {
		contact = in.Opt("target")
	}
	clip := func(text string, max int) string {
		flat := strings.Join(strings.Fields(text), " ")
		if rr := []rune(flat); len(rr) > max {
			return string(rr[:max]) + "…"
		}
		return flat
	}
	target := ""
	if tool == "task.report" {
		// Batch progress, such as 3/12, so it survives a reload.
		if total, ok := in.Int("total"); ok {
			done, _ := in.Int("done")
			target = fmt.Sprintf("%d/%d", done, total)
		}
	} else {
		if failure == nil {
			target, _ = r["path"].(string)
		}
		for _, k := range []string{"path", "target", "list", "id", "name"} {
			if target == "" {
				target = in.Opt(k)
			}
		}
	}
	detail := ""
	if failure != nil {
		detail = clip(failure.Error(), 200)
	} else {
		switch tool {
		case "task.report":
			detail = clip(in.Opt("summary"), 300)
		case "memory.append", "preferences.add":
			detail = clip(in.Opt("note"), 160)
		case "contact.update":
			var keys []string
			for k := range in.Obj("values") {
				keys = append(keys, k)
			}
			slices.Sort(keys)
			detail = strings.Join(keys, ", ")
		case "contact.search":
			detail = clip(in.Opt("query"), 80)
		case "list.decline":
			detail = clip(in.Opt("reason"), 160)
		case "draft.save", "list.draft_save":
			detail = clip(in.Opt("subject"), 80)
		}
	}
	status := ""
	if tool == "task.report" {
		status = in.Opt("status")
	}
	at := time.Now().UnixMilli()
	res, err := s.DB.Exec(`INSERT INTO outreach_agent_activity(workspace, session, tool, contact, target, detail, status, ok, at) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		s.Workspace.Root, session, tool, contact, target, detail, status, failure == nil, at)
	if err != nil {
		return nil
	}
	id, _ := res.LastInsertId()
	entry := map[string]any{"id": id, "session": session, "tool": tool, "contact": contact, "target": target, "detail": detail, "status": status, "ok": failure == nil, "at": at, "progress": nil}
	if total, ok := in.Int("total"); ok && tool == "task.report" {
		done, _ := in.Int("done")
		entry["progress"] = map[string]any{"done": done, "total": total}
	}
	return entry
}

const activityColumns = `id, session, tool, contact, target, detail, status, ok, at`

func (s *Service) activityRows(query string, args ...any) ([]map[string]any, error) {
	rows, err := s.DB.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, at int64
		var session, tool, contact, target, detail, status string
		var ok bool
		if err := rows.Scan(&id, &session, &tool, &contact, &target, &detail, &status, &ok, &at); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"id": id, "session": session, "tool": tool, "contact": contact, "target": target, "detail": detail, "status": status, "ok": ok, "at": at})
	}
	return out, rows.Err()
}

// Activity are the Agent's recent calls, oldest first: of one session, or of the workspace.
func (s *Service) Activity(session string, limit int64) ([]map[string]any, error) {
	var sess any
	if session != "" {
		sess = session
	}
	return s.activityRows(`SELECT `+activityColumns+` FROM (SELECT * FROM outreach_agent_activity WHERE workspace = ? AND (? IS NULL OR session = ?) ORDER BY id DESC LIMIT ?) ORDER BY id`,
		s.Workspace.Root, sess, sess, min(max(limit, 1), 500))
}

// TaskStatuses are each session's latest task.report.
func (s *Service) TaskStatuses() (map[string]map[string]any, error) {
	rows, err := s.activityRows(`SELECT `+activityColumns+` FROM outreach_agent_activity WHERE id IN (SELECT MAX(id) FROM outreach_agent_activity WHERE workspace = ? AND tool = 'task.report' AND ok = 1 GROUP BY session)`, s.Workspace.Root)
	out := map[string]map[string]any{}
	for _, r := range rows {
		out[r["session"].(string)] = r
	}
	return out, err
}

// RecentTasks are the outcomes (done, needs_input, blocked) of the last week's sessions, newest
// first, each with the person its session last worked on.
func (s *Service) RecentTasks(limit int64) ([]map[string]any, error) {
	rows, err := s.DB.Query(`SELECT a.id, a.session, a.status, a.detail, a.at,
		(SELECT contact FROM outreach_agent_activity b WHERE b.workspace = a.workspace AND b.session = a.session AND b.contact != '' AND b.id <= a.id ORDER BY b.id DESC LIMIT 1)
		FROM outreach_agent_activity a
		WHERE a.id IN (SELECT MAX(id) FROM outreach_agent_activity WHERE workspace = ? AND tool = 'task.report' AND ok = 1 GROUP BY session)
		AND a.status IN ('done', 'needs_input', 'blocked') AND a.at >= ?
		ORDER BY a.id DESC LIMIT ?`, s.Workspace.Root, time.Now().Add(-7*24*time.Hour).UnixMilli(), min(max(limit, 1), 50))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, at int64
		var session, status, summary string
		var contact *string
		if err := rows.Scan(&id, &session, &status, &summary, &at, &contact); err != nil {
			return nil, err
		}
		var c any
		if contact != nil {
			c = *contact
		}
		out = append(out, map[string]any{"id": id, "session": session, "status": status, "summary": summary, "at": at, "contact": c})
	}
	return out, rows.Err()
}
