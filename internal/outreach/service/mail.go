// SPDX-License-Identifier: AGPL-3.0-or-later

package service

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/sitemoment/sitemoment-desktop/internal/outreach/core"
	"github.com/sitemoment/sitemoment-desktop/internal/outreach/kitpool"
	"github.com/sitemoment/sitemoment-desktop/internal/outreach/mail"
	"github.com/sitemoment/sitemoment-desktop/internal/outreach/store"
	"github.com/sitemoment/sitemoment-desktop/internal/secret"
)

// Email: incoming mailboxes synced into the workspace (one Markdown document per message in
// mail/messages/, attachments in mail/attachments/, a row per message in mail/email.ktable),
// matched to contacts through their email channels; and SMTP accounts to send approved drafts.
// Passwords live in the secrets store, never in the database or the workspace.

// Where synced mail goes.
const (
	MailTable       = "mail/email.ktable"
	mailMessages    = "mail/messages"
	mailAttachments = "mail/attachments"
	mailTableName   = "email_messages"
	mailOrigin      = "system:emailsync"
)

// MailState is the mail side of a workspace's service: the mailbox reader, the secrets store,
// and the locks that keep one sync per mailbox and one send at a time.
type MailState struct {
	Fetcher mail.Fetcher
	Secrets secret.Store
	mu      sync.Mutex
	syncing map[string]bool
	sending sync.Mutex
}

// userID scopes the app database's mail rows to the workspace.
func (s *Service) userID() int64 { return store.WorkspaceUserID(s.Workspace.Root) }

// smtpUserID scopes SMTP accounts to the shared global mail root when configured, so every
// per-domain outreach workspace can send through the mailboxes configured in global Settings → 邮箱.
func (s *Service) smtpUserID() int64 {
	if s.MailRoot != "" {
		return store.WorkspaceUserID(s.MailRoot)
	}
	return s.userID()
}

func nowMillis() int64 { return time.Now().UnixMilli() }

// MailboxSchedule is how often a mailbox syncs by itself.
type MailboxSchedule struct {
	Enabled         bool  `json:"enabled"`
	IntervalMinutes int64 `json:"interval_minutes"`
}

// mailTarget is where a mailbox's messages go; the app uses the workspace's mail folder.
type mailTarget struct {
	TablePath        string `json:"table_path"`
	ContentFolder    string `json:"content_folder"`
	AttachmentFolder string `json:"attachment_folder"`
}

var defaultTarget = mailTarget{MailTable, mailMessages, mailAttachments}

// Mailbox is an incoming mailbox as the page sees it.
type Mailbox struct {
	ID                 string          `json:"id"`
	Name               string          `json:"name"`
	Connection         mail.IMAPConfig `json:"connection"`
	Target             mailTarget      `json:"target"`
	Schedule           MailboxSchedule `json:"schedule"`
	IncludeAttachments bool            `json:"include_attachments"`
	Status             string          `json:"status"`
	LastSyncAt         *int64          `json:"last_sync_at,omitempty"`
	LastError          string          `json:"last_error,omitempty"`
	SyncedMessages     int64           `json:"synced_messages"`
	CreatedAt          int64           `json:"created_at"`
	UpdatedAt          int64           `json:"updated_at"`
	cursor             mail.Cursor
	nextSyncAt         *int64
}

const mailboxColumns = `id, name, connection_json, schedule_enabled, interval_minutes, include_attachments, status, last_sync_at, next_sync_at,
	COALESCE(last_error, ''), COALESCE(synced_messages, 0), COALESCE(cursor_uid_validity, 0), COALESCE(cursor_uid, 0), created_at, updated_at`

func scanMailbox(row interface{ Scan(...any) error }) (Mailbox, error) {
	var m Mailbox
	var connection string
	if err := row.Scan(&m.ID, &m.Name, &connection, &m.Schedule.Enabled, &m.Schedule.IntervalMinutes, &m.IncludeAttachments, &m.Status, &m.LastSyncAt, &m.nextSyncAt,
		&m.LastError, &m.SyncedMessages, &m.cursor.UIDValidity, &m.cursor.UID, &m.CreatedAt, &m.UpdatedAt); err != nil {
		return m, err
	}
	json.Unmarshal([]byte(connection), &m.Connection)
	m.Target = defaultTarget
	return m, nil
}

func scheduleStatus(enabled bool) string {
	if enabled {
		return "active"
	}
	return "paused"
}

// Mailboxes are the workspace's incoming mailboxes.
func (s *Service) Mailboxes() ([]Mailbox, error) {
	rows, err := s.DB.Query(`SELECT `+mailboxColumns+` FROM outreach_workflows WHERE user_id = ? ORDER BY created_at`, s.userID())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Mailbox{}
	for rows.Next() {
		m, err := scanMailbox(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Service) mailbox(id string) (Mailbox, error) {
	m, err := scanMailbox(s.DB.QueryRow(`SELECT `+mailboxColumns+` FROM outreach_workflows WHERE user_id = ? AND id = ?`, s.userID(), id))
	if errors.Is(err, sql.ErrNoRows) {
		return m, errors.New("No incoming mailbox found for this workspace.")
	}
	return m, err
}

func (s *Service) secret(key string) (string, error) {
	v, err := s.Mail.Secrets.Get(key)
	if errors.Is(err, secret.ErrNotFound) {
		return "", errors.New("This account's password is missing. Enter it again in Settings.")
	}
	return v, err
}

// SaveMailbox adds an incoming mailbox, or changes one (only what `input` names; an empty
// password keeps the stored one). New sign-in details are checked against the server first.
func (s *Service) SaveMailbox(ctx context.Context, id string, input map[string]any) (Mailbox, error) {
	var m Mailbox
	password := ""
	if id != "" {
		if !s.lockMailbox(id) {
			return m, errors.New("email sync is already running")
		}
		defer s.unlockMailbox(id)
		var err error
		if m, err = s.mailbox(id); err != nil {
			return m, err
		}
		if password, err = s.secret("imap/" + id); err != nil {
			return m, err
		}
	} else {
		for _, k := range []string{"name", "connection", "password", "schedule", "include_attachments"} {
			if _, ok := input[k]; !ok {
				return m, errors.New("name, connection, password, schedule, and include_attachments are required")
			}
		}
	}
	test := id == ""
	if name, ok := input["name"].(string); ok {
		m.Name = strings.TrimSpace(name)
	}
	if c, ok := input["connection"]; ok {
		b, _ := json.Marshal(c)
		var connection mail.IMAPConfig
		if err := json.Unmarshal(b, &connection); err != nil {
			return m, fmt.Errorf("Invalid connection: %w", err)
		}
		m.Connection, test = connection.Normalized(), true
	}
	if p, ok := input["password"].(string); ok && strings.TrimSpace(p) != "" {
		password, test = p, true
	}
	if sc, ok := input["schedule"]; ok {
		b, _ := json.Marshal(sc)
		json.Unmarshal(b, &m.Schedule)
	}
	if m.Schedule.IntervalMinutes == 0 {
		m.Schedule.IntervalMinutes = 15
	}
	if v, ok := input["include_attachments"].(bool); ok {
		m.IncludeAttachments = v
	}
	switch {
	case m.Name == "":
		return m, errors.New("Enter a name for the mailbox.")
	case m.Schedule.IntervalMinutes < 5 || m.Schedule.IntervalMinutes > 1440:
		return m, errors.New("The sync interval must be between 5 and 1440 minutes.")
	}
	if err := m.Connection.Validate(password); err != nil {
		return m, err
	}
	if test {
		if err := s.Mail.Fetcher.Test(ctx, m.Connection, password); err != nil {
			return m, err
		}
	}
	now := nowMillis()
	if id == "" {
		m.ID, m.CreatedAt = "mail_"+strings.ReplaceAll(uuid.NewString(), "-", ""), now
	}
	m.UpdatedAt, m.Status, m.Target = now, scheduleStatus(m.Schedule.Enabled), defaultTarget
	var next *int64
	if m.Schedule.Enabled {
		n := now + m.Schedule.IntervalMinutes*60_000
		next = &n
	}
	connection, _ := json.Marshal(m.Connection)
	target, _ := json.Marshal(m.Target)
	if err := s.Mail.Secrets.Set("imap/"+m.ID, password); err != nil {
		return m, fmt.Errorf("Couldn't store the password: %w", err)
	}
	_, err := s.DB.Exec(`INSERT INTO outreach_workflows(id, user_id, name, connection_json, secret_json, target_json, schedule_enabled, interval_minutes, include_attachments,
		status, next_sync_at, last_error, synced_messages, cursor_uid_validity, cursor_uid, created_at, updated_at)
		VALUES(?, ?, ?, ?, '', ?, ?, ?, ?, ?, ?, '', 0, 0, 0, ?, ?)
		ON CONFLICT(id) DO UPDATE SET name = excluded.name, connection_json = excluded.connection_json, schedule_enabled = excluded.schedule_enabled,
		interval_minutes = excluded.interval_minutes, include_attachments = excluded.include_attachments, status = excluded.status,
		next_sync_at = excluded.next_sync_at, updated_at = excluded.updated_at`,
		m.ID, s.userID(), m.Name, string(connection), string(target), m.Schedule.Enabled, m.Schedule.IntervalMinutes, m.IncludeAttachments, m.Status, next, m.CreatedAt, m.UpdatedAt)
	return m, err
}

// TestMailbox signs in to a mailbox and opens it.
func (s *Service) TestMailbox(ctx context.Context, id string) (map[string]any, error) {
	m, err := s.mailbox(id)
	if err != nil {
		return nil, err
	}
	password, err := s.secret("imap/" + id)
	if err != nil {
		return nil, err
	}
	if err := s.Mail.Fetcher.Test(ctx, m.Connection, password); err != nil {
		code := mail.ErrConnection
		var e *mail.SyncError
		if errors.As(err, &e) && e.Code != "" {
			code = e.Code
		}
		return map[string]any{"ok": false, "mailbox": m.Connection.Mailbox, "message": err.Error(), "error_code": code}, nil
	}
	return map[string]any{"ok": true, "mailbox": m.Connection.Mailbox, "message": "Connection verified"}, nil
}

// DeleteMailbox stops syncing a mailbox; what it synced stays in the workspace.
func (s *Service) DeleteMailbox(id string) error {
	if !s.lockMailbox(id) {
		return errors.New("email sync is already running")
	}
	defer s.unlockMailbox(id)
	if _, err := s.mailbox(id); err != nil {
		return err
	}
	if _, err := s.DB.Exec(`DELETE FROM outreach_workflows WHERE user_id = ? AND id = ?`, s.userID(), id); err != nil {
		return err
	}
	if _, err := s.DB.Exec(`DELETE FROM outreach_sync_items WHERE workflow_id = ?`, id); err != nil {
		return err
	}
	return s.Mail.Secrets.Delete("imap/" + id)
}

func (s *Service) lockMailbox(id string) bool {
	s.Mail.mu.Lock()
	defer s.Mail.mu.Unlock()
	if s.Mail.syncing == nil {
		s.Mail.syncing = map[string]bool{}
	}
	if s.Mail.syncing[id] {
		return false
	}
	s.Mail.syncing[id] = true
	return true
}

func (s *Service) unlockMailbox(id string) {
	s.Mail.mu.Lock()
	defer s.Mail.mu.Unlock()
	delete(s.Mail.syncing, id)
}

// SMTPAccount is an account to send through, as the page sees it.
type SMTPAccount struct {
	ID               string         `json:"id"`
	Channel          string         `json:"channel"`
	Name             string         `json:"name"`
	Settings         map[string]any `json:"settings"`
	Status           string         `json:"status"`
	LastVerifiedAt   *int64         `json:"lastVerifiedAt,omitempty"`
	LastErrorCode    string         `json:"lastErrorCode,omitempty"`
	LastErrorMessage string         `json:"lastErrorMessage,omitempty"`
	UsedByCount      int            `json:"usedByCount"`
	CreatedAt        int64          `json:"createdAt"`
	UpdatedAt        int64          `json:"updatedAt"`
}

const smtpColumns = `id, name, settings_json, status, last_verified_at, COALESCE(last_error_code, ''), COALESCE(last_error_message, ''), created_at, updated_at`

func scanSMTP(row interface{ Scan(...any) error }) (SMTPAccount, error) {
	a := SMTPAccount{Channel: "email_smtp"}
	var settings string
	if err := row.Scan(&a.ID, &a.Name, &settings, &a.Status, &a.LastVerifiedAt, &a.LastErrorCode, &a.LastErrorMessage, &a.CreatedAt, &a.UpdatedAt); err != nil {
		return a, err
	}
	json.Unmarshal([]byte(settings), &a.Settings)
	if a.Settings == nil {
		a.Settings = map[string]any{}
	}
	return a, nil
}

// SMTPAccounts are the accounts to send through (shared globally across SiteMoment workspaces).
func (s *Service) SMTPAccounts() ([]SMTPAccount, error) {
	rows, err := s.DB.Query(`SELECT `+smtpColumns+` FROM outreach_connections WHERE user_id = ? AND channel = 'email_smtp' ORDER BY created_at`, s.smtpUserID())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SMTPAccount{}
	for rows.Next() {
		a, err := scanSMTP(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Service) smtpAccount(id string) (SMTPAccount, error) {
	a, err := scanSMTP(s.DB.QueryRow(`SELECT `+smtpColumns+` FROM outreach_connections WHERE user_id = ? AND channel = 'email_smtp' AND id = ?`, s.smtpUserID(), id))
	if errors.Is(err, sql.ErrNoRows) {
		return a, errors.New("Choose an SMTP account")
	}
	return a, err
}

// SaveSMTPAccount adds an account to send through, or changes one; an empty password keeps the
// stored one.
func (s *Service) SaveSMTPAccount(id string, input map[string]any) (SMTPAccount, error) {
	settings, ok := input["settings"].(map[string]any)
	if !ok {
		return SMTPAccount{}, errors.New("SMTP settings required")
	}
	password, _ := input["password"].(string)
	a := SMTPAccount{Channel: "email_smtp", Status: "active", CreatedAt: nowMillis()}
	if id != "" {
		var err error
		if a, err = s.smtpAccount(id); err != nil {
			return a, err
		}
		if strings.TrimSpace(password) == "" {
			if password, err = s.secret("smtp/" + id); err != nil {
				return a, err
			}
		}
	} else {
		a.ID = "conn_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	}
	if err := mail.ValidateSMTP(settings, password); err != nil {
		return a, err
	}
	a.Name, _ = input["name"].(string)
	if a.Name == "" {
		a.Name = "SMTP"
	}
	a.Settings, a.UpdatedAt = settings, nowMillis()
	if err := s.Mail.Secrets.Set("smtp/"+a.ID, password); err != nil {
		return a, fmt.Errorf("Couldn't store the password: %w", err)
	}
	b, _ := json.Marshal(settings)
	_, err := s.DB.Exec(`INSERT INTO outreach_connections(id, user_id, channel, name, settings_json, secret_json, status, created_at, updated_at)
		VALUES(?, ?, 'email_smtp', ?, ?, '', ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET name = excluded.name, settings_json = excluded.settings_json, updated_at = excluded.updated_at`,
		a.ID, s.smtpUserID(), a.Name, string(b), a.Status, a.CreatedAt, a.UpdatedAt)
	return a, err
}

func (s *Service) smtpConfig(id string) (mail.SMTPConfig, error) {
	a, err := s.smtpAccount(id)
	if err != nil {
		return mail.SMTPConfig{}, err
	}
	password, err := s.secret("smtp/" + id)
	if err != nil {
		return mail.SMTPConfig{}, err
	}
	if err := mail.ValidateSMTP(a.Settings, password); err != nil {
		return mail.SMTPConfig{}, err
	}
	return mail.SMTPConfigFrom(a.Settings, password)
}

// TestSMTPAccount signs in to the server and checks it answers.
func (s *Service) TestSMTPAccount(ctx context.Context, id string) (map[string]any, error) {
	config, err := s.smtpConfig(id)
	if err != nil {
		return map[string]any{"ok": false, "message": err.Error(), "errorCode": mail.ErrConnectionInvalid}, nil
	}
	start := time.Now()
	err = mail.VerifySMTP(ctx, config)
	latency := time.Since(start).Milliseconds()
	if err != nil {
		code := mail.ErrDeliveryFailed
		var e *mail.SMTPError
		if errors.As(err, &e) {
			code = e.Code
		}
		return map[string]any{"ok": false, "latencyMs": latency, "message": err.Error(), "errorCode": code}, nil
	}
	return map[string]any{"ok": true, "latencyMs": latency, "message": "SMTP connection verified"}, nil
}

// DeleteSMTPAccount removes an account to send through.
func (s *Service) DeleteSMTPAccount(id string) error {
	if _, err := s.smtpAccount(id); err != nil {
		return err
	}
	if _, err := s.DB.Exec(`DELETE FROM outreach_connections WHERE user_id = ? AND id = ?`, s.smtpUserID(), id); err != nil {
		return err
	}
	return s.Mail.Secrets.Delete("smtp/" + id)
}

// SyncResult is what one sync of a mailbox did.
type SyncResult struct {
	WorkflowID string `json:"workflow_id"`
	Imported   int    `json:"imported"`
	Updated    int    `json:"updated"`
	Skipped    int    `json:"skipped"`
	Failed     int    `json:"failed"`
	TablePath  string `json:"table_path"`
	StartedAt  int64  `json:"started_at"`
	FinishedAt int64  `json:"finished_at"`
}

// SyncMailbox files the next messages of a mailbox (at most mail.FetchLimit; a message filed
// before is skipped, and a document a person edited is kept) and moves its cursor past them.
func (s *Service) SyncMailbox(ctx context.Context, id string) (SyncResult, error) {
	result := SyncResult{WorkflowID: id, TablePath: MailTable, StartedAt: nowMillis()}
	if !s.lockMailbox(id) {
		return result, errors.New("email sync is already running")
	}
	defer s.unlockMailbox(id)
	m, err := s.mailbox(id)
	if err != nil {
		return result, err
	}
	s.DB.Exec(`UPDATE outreach_workflows SET status = 'syncing', updated_at = ? WHERE id = ?`, nowMillis(), id)
	cursor := m.cursor
	finish := func(err error) (SyncResult, error) {
		result.FinishedAt = nowMillis()
		status, message := scheduleStatus(m.Schedule.Enabled), ""
		if err != nil {
			status, message = "error", err.Error()
		}
		var next *int64
		if m.Schedule.Enabled {
			n := result.FinishedAt + m.Schedule.IntervalMinutes*60_000
			next = &n
		}
		s.DB.Exec(`UPDATE outreach_workflows SET status = ?, last_error = ?, last_sync_at = ?, next_sync_at = ?, cursor_uid_validity = ?, cursor_uid = ?,
			synced_messages = (SELECT COUNT(*) FROM outreach_sync_items WHERE workflow_id = ? AND status = 'complete'), updated_at = ? WHERE id = ?`,
			status, message, result.FinishedAt, next, cursor.UIDValidity, cursor.UID, id, result.FinishedAt, id)
		return result, err
	}
	password, err := s.secret("imap/" + id)
	if err != nil {
		return finish(err)
	}
	// Batch after batch until the mailbox is caught up, for at most syncBudget; what is left
	// comes with the next sync.
	deadline := time.Now().Add(syncBudget)
	for {
		more, err := s.syncBatch(ctx, m, password, &cursor, &result)
		if err != nil || !more || time.Now().After(deadline) {
			return finish(err)
		}
	}
}

// syncBudget bounds one sync; a mailbox with more new mail continues at the next one.
var syncBudget = 5 * time.Minute

// syncBatch files the next mail.FetchLimit messages after cursor, moving it past them, and
// reports whether more are waiting.
func (s *Service) syncBatch(ctx context.Context, m Mailbox, password string, cursor *mail.Cursor, result *SyncResult) (bool, error) {
	id := m.ID
	batch, err := s.Mail.Fetcher.Fetch(ctx, m.Connection, password, *cursor)
	if err != nil {
		return false, err
	}
	if cursor.UIDValidity != batch.UIDValidity {
		*cursor = mail.Cursor{UIDValidity: batch.UIDValidity}
	}
	// A first sync leaves out the mail before its window.
	cursor.UID = max(cursor.UID, batch.Floor)
	table, err := s.openMailTable(ctx)
	if err != nil {
		return false, err
	}
	type filed struct {
		uid      uint32
		document string
	}
	var steps []kitpool.Step
	var done []filed
	var failure error
	// The cursor moves past a message once it is settled: filed, skipped, or failed for good.
	// Past a message waiting for the table write only once that write succeeded.
	var last uint32
	waiting := false
	settle := func(uid uint32) {
		last = uid
		if !waiting {
			cursor.UID = uid
		}
	}
	for _, f := range batch.Messages {
		if f.Problem != "" {
			// Too large, or gone: it can't be imported, and must not hold the mailbox back.
			result.Failed++
			s.recordItem(id, m.Connection.Mailbox, batch.UIDValidity, f.UID, "", "failed", f.Problem)
			settle(f.UID)
			continue
		}
		var status string
		s.DB.QueryRow(`SELECT status FROM outreach_sync_items WHERE workflow_id = ? AND mailbox = ? AND uid_validity = ? AND uid = ?`, id, m.Connection.Mailbox, batch.UIDValidity, f.UID).Scan(&status)
		if status == "complete" {
			result.Skipped++
			settle(f.UID)
			continue
		}
		parsed, err := mail.Parse(f.Raw, f.InternalDate)
		if err != nil {
			result.Failed++
			s.recordItem(id, m.Connection.Mailbox, batch.UIDValidity, f.UID, "", "failed", fmt.Sprintf("parse message UID %d: %v", f.UID, err))
			settle(f.UID)
			continue
		}
		document, values, err := s.fileMessage(m, batch.UIDValidity, f.UID, parsed)
		if err != nil {
			result.Failed++
			failure = fmt.Errorf("import message UID %d: %w", f.UID, err)
			s.recordItem(id, m.Connection.Mailbox, batch.UIDValidity, f.UID, "", "failed", failure.Error())
			break
		}
		if row, ok := table.rows[document]; ok {
			steps = append(steps, kitpool.Step{Command: "table.records.update", Params: map[string]any{"tableId": table.id, "recordId": row, "values": values}})
			result.Updated++
		} else {
			steps = append(steps, kitpool.Step{Command: "table.records.create", Params: map[string]any{"tableId": table.id, "values": values}})
			result.Imported++
		}
		done = append(done, filed{f.UID, document})
		waiting = true
		last = f.UID
	}
	if len(steps) > 0 {
		if _, err := s.Docs.Run(ctx, MailTable, steps, mailOrigin); err != nil {
			result.Failed += len(done)
			result.Imported, result.Updated = 0, 0
			return false, fmt.Errorf("write %s: %w", MailTable, err)
		}
	}
	for _, f := range done {
		s.recordItem(id, m.Connection.Mailbox, batch.UIDValidity, f.uid, f.document, "complete", "")
	}
	if last != 0 {
		cursor.UID = last
	}
	return failure == nil && len(batch.Messages) > 0 && len(batch.Messages) < batch.Total, failure
}

func (s *Service) recordItem(workflow, mailbox string, validity, uid uint32, document, status, message string) {
	now := nowMillis()
	var completed *int64
	if status == "complete" {
		completed = &now
	}
	s.DB.Exec(`INSERT INTO outreach_sync_items(workflow_id, mailbox, uid_validity, uid, document_path, status, last_error, completed_at, created_at, updated_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(workflow_id, mailbox, uid_validity, uid) DO UPDATE SET document_path = excluded.document_path,
		status = excluded.status, last_error = excluded.last_error, completed_at = excluded.completed_at, updated_at = excluded.updated_at`,
		workflow, mailbox, validity, uid, document, status, message, completed, now, now)
}

// mailFields are the mail table's fields.
func mailFields() []map[string]any {
	subject := map[string]any{"name": "subject", "title": "Subject", "type": "text", "primary": true, "required": true}
	status := map[string]any{"name": "status", "title": "Status", "type": "single_select", "options": map[string]any{"choices": []string{"Imported"}}}
	document := map[string]any{"name": "document", "title": "Document", "type": "document_link", "readonly": true}
	f := func(name, title, kind string) map[string]any {
		return map[string]any{"name": name, "title": title, "type": kind}
	}
	return []map[string]any{subject, f("from", "From", "text"), f("to", "To", "text"), f("received_at", "Received At", "datetime"), f("mailbox", "Mailbox", "text"),
		f("preview", "Preview", "long_text"), f("has_attachments", "Has Attachments", "checkbox"), status, f("message_id", "Message ID", "text"), document}
}

type mailTable struct {
	id      int64
	rows    map[string]int64 // document path → record id
	records []mailRecord
}

// openMailTable opens mail/email.ktable's message table and its rows by document, making the
// file the first time.
func (s *Service) openMailTable(ctx context.Context) (mailTable, error) {
	if v, err := s.Workspace.Stamp(MailTable); err != nil {
		return mailTable{}, err
	} else if v == nil {
		if _, err := s.Docs.Pool.Create(ctx, MailTable, "ktable", []kitpool.Step{
			{Command: "table.tables.delete", Params: map[string]any{"tableId": 1}},
			{Command: "table.tables.create", Params: map[string]any{"name": mailTableName, "title": mailTableName, "fields": mailFields(), "views": []map[string]any{{"title": "All", "type": "grid"}}}},
		}, mailOrigin); err != nil {
			return mailTable{}, fmt.Errorf("create %s: %w", MailTable, err)
		}
	}
	out, err := s.Docs.Execute(ctx, MailTable, "table.tables.list", map[string]any{}, mailOrigin)
	if err != nil {
		return mailTable{}, err
	}
	var tables wrapped[struct {
		Items []tableInfo `json:"items"`
	}]
	if err := json.Unmarshal(out, &tables); err != nil {
		return mailTable{}, err
	}
	i := slices.IndexFunc(tables.Result.Items, func(t tableInfo) bool { return t.Name == mailTableName })
	if i < 0 {
		return mailTable{}, fmt.Errorf("%s has no %s table", MailTable, mailTableName)
	}
	t := mailTable{id: tables.Result.Items[i].ID, rows: map[string]int64{}}
	records, err := s.mailRecords(ctx, t.id)
	t.records = records
	for _, r := range records {
		if doc, _ := r.values["document"].(string); doc != "" {
			t.rows[doc] = r.id
		}
	}
	return t, err
}

type mailRecord struct {
	id     int64
	values map[string]any
}

func (s *Service) mailRecords(ctx context.Context, table int64) ([]mailRecord, error) {
	var out []mailRecord
	for {
		raw, err := s.Docs.Execute(ctx, MailTable, "table.records.list", map[string]any{"tableId": table, "limit": 500, "offset": len(out)}, mailOrigin)
		if err != nil {
			return nil, err
		}
		var page wrapped[struct {
			Total int `json:"total"`
			Items []struct {
				ID     int64          `json:"id"`
				Values map[string]any `json:"values"`
			} `json:"items"`
		}]
		if err := json.Unmarshal(raw, &page); err != nil {
			return nil, err
		}
		for _, item := range page.Result.Items {
			out = append(out, mailRecord{item.ID, item.Values})
		}
		if len(page.Result.Items) == 0 || len(out) >= page.Result.Total {
			return out, nil
		}
	}
}

// MailRows are the synced messages, each a row of the mail table by field name (subject, from,
// to, received_at, preview, message_id, document, …).
func (s *Service) MailRows(ctx context.Context) ([]map[string]any, error) {
	out := []map[string]any{}
	if v, err := s.Workspace.Stamp(MailTable); err != nil || v == nil {
		return out, err
	}
	table, err := s.openMailTable(ctx)
	if err != nil {
		return nil, err
	}
	for _, r := range table.records {
		out = append(out, r.values)
	}
	return out, nil
}

var unsafeTitle = regexp.MustCompile(`[<>:"/\\|?*\x00-\x1f\x7f]+`)

// documentTitle is a message's file name from its subject.
func documentTitle(subject string) string {
	title := strings.Trim(unsafeTitle.ReplaceAllString(strings.TrimSpace(subject), "-"), " .-")
	if title == "" {
		return "Untitled email"
	}
	if r := []rune(title); len(r) > 120 {
		title = strings.TrimSpace(string(r[:120]))
	}
	return title
}

func escapeCell(v string) string {
	return strings.ReplaceAll(strings.ReplaceAll(strings.TrimSpace(strings.ReplaceAll(v, "\r\n", "\n")), "\n", "<br>"), "|", `\|`)
}

func rfc3339Seconds(t time.Time) string { return t.UTC().Truncate(time.Second).Format(time.RFC3339) }

// RenderMessage is a synced message's document: a table of its headers, its text, and links to
// its attachments.
func RenderMessage(m mail.Message, links []string) string {
	var b strings.Builder
	var rows [][2]string
	for _, r := range [][2]string{{"From", m.From}, {"To", m.To}, {"Cc", m.Cc}, {"Received", rfc3339Seconds(m.ReceivedAt)}, {"Message ID", m.MessageID}} {
		if strings.TrimSpace(r[1]) != "" {
			rows = append(rows, r)
		}
	}
	if len(rows) > 0 {
		b.WriteString("| Field | Details |\n| --- | --- |\n")
		for _, r := range rows {
			fmt.Fprintf(&b, "| **%s** | %s |\n", escapeCell(r[0]), escapeCell(r[1]))
		}
	}
	b.WriteString("\n---\n\n" + strings.TrimSpace(m.Markdown) + "\n")
	if len(links) > 0 {
		b.WriteString("\n## Attachments\n\n")
		for i, link := range links {
			fmt.Fprintf(&b, "- [%s](<%s>)\n", strings.TrimPrefix(path.Base(link), fmt.Sprintf("%02d-", i+1)), link)
		}
	}
	return b.String()
}

// fileMessage writes a message's document (unless it is there already: a person may have
// edited it) and attachments, and answers the document's path and its row's values.
func (s *Service) fileMessage(box Mailbox, validity, uid uint32, m mail.Message) (string, map[string]any, error) {
	sum := sha256.Sum256(fmt.Appendf(nil, "%s:%d:%d", box.ID, validity, uid))
	key := hex.EncodeToString(sum[:6])
	dir := mailMessages + "/" + m.ReceivedAt.UTC().Format("2006/01")
	title := documentTitle(m.Subject)
	document := dir + "/" + title + ".md"
	if taken, err := s.documentTaken(document, m.MessageID); err != nil {
		return "", nil, err
	} else if taken {
		document = dir + "/" + title + " (" + key + ").md"
	}
	var links []string
	if box.IncludeAttachments {
		for i, a := range m.Attachments {
			rel := fmt.Sprintf("%s/%s/%02d-%s", mailAttachments, key, i+1, a.Filename)
			p, err := s.Workspace.File(rel)
			if err != nil {
				return "", nil, err
			}
			if err := core.WriteFileAtomic(p, a.Data); err != nil {
				return "", nil, fmt.Errorf("write email attachment: %w", err)
			}
			links = append(links, relativeLink(path.Dir(document), rel))
		}
	}
	if err := s.putNew(document, RenderMessage(m, links)); err != nil {
		return "", nil, err
	}
	return document, map[string]any{"subject": m.Subject, "from": m.From, "to": m.To, "received_at": rfc3339Seconds(m.ReceivedAt), "mailbox": box.Connection.Mailbox,
		"preview": m.Preview, "has_attachments": len(m.Attachments) > 0, "status": "Imported", "message_id": m.MessageID, "document": document}, nil
}

// documentTaken reports whether rel holds the document of another message (one without this
// message's Message ID). The same message's document is kept as it is: a person may have edited
// it.
func (s *Service) documentTaken(rel, messageID string) (bool, error) {
	if v, err := s.Workspace.Stamp(rel); err != nil || v == nil {
		return false, err
	}
	b, _, err := s.Workspace.Read(rel)
	if err != nil {
		return false, err
	}
	id := strings.TrimSpace(messageID)
	return id == "" || !strings.Contains(string(b), "| **Message ID** | "+escapeCell(id)+" |"), nil
}

// relativeLink is the link from a folder to a workspace path.
func relativeLink(from, to string) string {
	f, t := strings.Split(from, "/"), strings.Split(to, "/")
	shared := 0
	for shared < len(f) && shared < len(t) && f[shared] == t[shared] {
		shared++
	}
	parts := slices.Repeat([]string{".."}, len(f)-shared)
	return strings.Join(append(parts, t[shared:]...), "/")
}

// MatchMail puts synced messages on the timelines of the contacts whose email channels sent or
// received them, once each. A reply clears the follow-up reminder; an automatic reply is a note
// and moves the follow-up past the return date it names; an opt-out and a bounce add the
// address to the do-not-contact list and discard the drafts waiting for it.
func (s *Service) MatchMail(ctx context.Context) error {
	rows, err := s.MailRows(ctx)
	if err != nil || len(rows) == 0 {
		return err
	}
	channels, err := s.Rows(ctx, "channels")
	if err != nil {
		return err
	}
	existing, err := s.Rows(ctx, "interactions")
	if err != nil {
		return err
	}
	type entry struct{ slug, id string }
	seen := map[entry]bool{}
	// Bounces already handled: their report isn't read, nor their address suppressed, again.
	bounced := map[string]bool{}
	for _, r := range existing {
		seen[entry{r.Text("Contact"), r.Text("Message-ID")}] = true
		if id, ok := strings.CutPrefix(r.Text("Message-ID"), "bounce:"); ok {
			bounced[id] = true
		}
	}
	recorded := func(slug, id string) bool { return seen[entry{slug, id}] }
	record := func(slug, id string) { seen[entry{slug, id}] = true }
	config, err := s.config()
	if err != nil {
		return err
	}
	for _, row := range rows {
		text := func(k string) string { v, _ := row[k].(string); return v }
		from, to, subject, document, at := mail.Addresses(text("from")), mail.Addresses(text("to")), text("subject"), text("document"), text("received_at")
		messageID := text("message_id")
		if messageID == "" {
			messageID = document
		}
		signal, failed := mail.Classify(subject, text("from"), text("preview"))
		if signal == mail.Bounce && bounced[messageID] {
			continue
		}
		if signal == mail.Bounce {
			// The failed recipients are in the full report, not the preview.
			if full, err := s.ReadNote(ctx, document); err == nil {
				signal, failed = mail.Classify(subject, text("from"), full)
			}
			if signal == mail.Bounce {
				for _, address := range failed {
					if err := s.Suppress(address, "bounced"); err != nil {
						return err
					}
					if _, err := s.discardPendingDrafts(ctx, "", address); err != nil {
						return err
					}
					for _, c := range channels {
						id := "bounce:" + messageID
						if c.Text("Kind") == "email" && strings.EqualFold(c.Text("Value"), address) && !recorded(c.Text("Contact"), id) {
							if err := s.AddInteraction(ctx, Interaction{Slug: c.Text("Contact"), Channel: "email", Kind: "message", Direction: "note",
								Title: "Bounced: " + address + " is undeliverable and was added to the do-not-contact list", File: document, MessageID: id, At: at}); err != nil {
								return err
							}
							record(c.Text("Contact"), id)
						}
					}
				}
				continue
			}
		}
		for _, c := range channels {
			address := strings.ToLower(c.Text("Value"))
			incoming := slices.Contains(from, address)
			if c.Text("Kind") != "email" || !incoming && !slices.Contains(to, address) {
				continue
			}
			slug := c.Text("Contact")
			if recorded(slug, messageID) {
				continue
			}
			if incoming && signal == mail.AutoReply {
				// Recorded, but an automatic reply isn't the person answering. Follow up after the
				// return date it names, or in a week.
				if err := s.AddInteraction(ctx, Interaction{Slug: slug, Channel: "email", Kind: "message", Direction: "note", Title: "Auto-reply: " + subject, File: document, MessageID: messageID, At: at}); err != nil {
					return err
				}
				today := time.Now().UTC().Truncate(24 * time.Hour)
				back := today.AddDate(0, 0, 7)
				if d, ok := mail.ReturnDate(subject+"\n"+text("preview"), today); ok && !d.Before(today) {
					back = d.AddDate(0, 0, 1)
				}
				if err := s.SetFollowUp(ctx, slug, &back); err != nil {
					return err
				}
				continue
			}
			direction := "out"
			if incoming {
				direction = "in"
			}
			if err := s.AddInteraction(ctx, Interaction{Slug: slug, Channel: "email", Kind: "message", Direction: direction, Title: subject, File: document, MessageID: messageID, At: at}); err != nil {
				return err
			}
			record(slug, messageID)
			switch {
			case incoming && signal == mail.Normal:
				// They answered: the reminder to chase them is no longer needed.
				if err := s.SetFollowUp(ctx, slug, nil); err != nil {
					return err
				}
			case incoming && signal == mail.Unsubscribe:
				for _, a := range from {
					if err := s.Suppress(a, "asked not to be contacted"); err != nil {
						return err
					}
				}
				for _, st := range config.Stages {
					if st.Role == core.RoleSuppressed {
						if err := s.UpdateContact(ctx, slug, map[string]any{"Stage": st.Label}, false); err != nil {
							return err
						}
						break
					}
				}
				discarded, err := s.discardPendingDrafts(ctx, slug, "")
				if err != nil {
					return err
				}
				note := "Asked not to be contacted: added to the do-not-contact list"
				if discarded == 1 {
					note += "; discarded 1 pending draft"
				} else if discarded > 1 {
					note += fmt.Sprintf("; discarded %d pending drafts", discarded)
				}
				if err := s.AddInteraction(ctx, Interaction{Slug: slug, Channel: "email", Kind: "message", Direction: "note", Title: note, File: document, MessageID: "optout:" + messageID, At: at}); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// discardPendingDrafts discards the unsent drafts of a contact (slug) or to an address, so
// nothing queued reaches them, and answers how many.
func (s *Service) discardPendingDrafts(ctx context.Context, slug, address string) (int, error) {
	drafts, err := s.Drafts(ctx, slug)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, d := range drafts {
		status := d.Metadata["status"]
		to, _ := d.Metadata["to"].(string)
		if status != "draft" && status != "approved" || address != "" && !strings.Contains(strings.ToLower(to), address) {
			continue
		}
		if _, err := s.Docs.Execute(ctx, d.Path, "property.set", map[string]any{"key": "status", "value": "discarded"}, "system:signals"); err != nil {
			return n, err
		}
		if err := s.clearApproval(d.Path); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// SendDraft sends an approved email draft through an SMTP account, after every check: the
// approved version, a known recipient (unless confirmed), the do-not-contact list, the daily
// limit, a newer reply (unless acknowledged), placeholders. A draft is sent once: whether or
// not the server confirms, it can't be sent again.
func (s *Service) SendDraft(ctx context.Context, path, connection string, acknowledgeStale, unknownRecipientOK bool) (map[string]any, error) {
	s.Mail.sending.Lock()
	defer s.Mail.sending.Unlock()
	if err := draftPath(path); err != nil {
		return nil, errors.New("Invalid draft.")
	}
	text, err := s.ReadNote(ctx, path)
	if err != nil {
		return nil, err
	}
	meta := Metadata(text)
	if ok, err := s.approved(path); err != nil {
		return nil, err
	} else if meta["status"] != "approved" || !ok {
		return nil, errors.New("Save and approve the current version of the draft first. Edits need approval again.")
	}
	if meta["channel"] != "email" {
		return nil, errors.New("Copy this and send it manually on this channel.")
	}
	to, _ := meta["to"].(string)
	if _, err := mail.ParseAddress(to); err != nil {
		return nil, err
	}
	slug, _ := meta["contact_id"].(string)
	if _, err := s.Contact(ctx, slug); err != nil {
		return nil, err
	}
	if !unknownRecipientOK {
		if err := s.RecipientGuard(ctx, slug, to); err != nil {
			return nil, err
		}
	}
	// The do-not-contact list and the daily limit apply before any connection is opened.
	if err := s.OutreachGuard(ctx, meta); err != nil {
		return nil, err
	}
	if err := s.StaleGuard(ctx, meta, acknowledgeStale); err != nil {
		return nil, err
	}
	if err := PlaceholderGuard(Body(text)); err != nil {
		return nil, err
	}
	config, err := s.smtpConfig(connection)
	if err != nil {
		return nil, err
	}
	subject, _ := meta["subject"].(string)
	inReplyTo, _ := meta["in_reply_to"].(string)
	message := mail.OutgoingMessage{MessageID: "<" + uuid.NewString() + "@outreachdex.local>", InReplyTo: inReplyTo, To: to, Subject: subject, Body: Body(text)}
	if _, err := s.DB.Exec(`INSERT INTO outreach_sent_receipts(workspace, path, message_id, status, at) VALUES(?, ?, ?, 'sending', ?)`, s.Workspace.Root, path, message.MessageID, nowMillis()); err != nil {
		return nil, errors.New("This draft already has a send record and can't be sent again.")
	}
	// Until the message goes to the server nothing was sent: a failure here takes the record back,
	// so the draft can be approved and sent again.
	unrecord := func(err error) (map[string]any, error) {
		s.DB.Exec(`DELETE FROM outreach_sent_receipts WHERE workspace = ? AND path = ? AND message_id = ? AND status = 'sending'`, s.Workspace.Root, path, message.MessageID)
		return nil, err
	}
	if err := s.clearApproval(path); err != nil {
		return unrecord(err)
	}
	if _, err := s.Docs.Execute(ctx, path, "property.set", map[string]any{"key": "status", "value": "sending"}, "system:smtp"); err != nil {
		return unrecord(err)
	}
	delivered := mail.Send(ctx, config, message)
	status := "sent"
	if delivered != nil {
		status = "uncertain"
	}
	if _, err := s.DB.Exec(`UPDATE outreach_sent_receipts SET status = ? WHERE workspace = ? AND path = ?`, status, s.Workspace.Root, path); err != nil {
		return nil, err
	}
	if _, err := s.Docs.Execute(ctx, path, "property.set", map[string]any{"key": "status", "value": status}, "system:smtp"); err != nil {
		return nil, err
	}
	if delivered != nil {
		return nil, fmt.Errorf("Sending wasn't confirmed: %v. Check your mailbox; this draft is locked to avoid sending it twice.", delivered)
	}
	if err := s.recordOutreach(path, meta); err != nil {
		return nil, err
	}
	if err := s.AddInteraction(ctx, Interaction{Slug: slug, Channel: "email", Kind: "message", Direction: "out", Title: subject, File: path, MessageID: message.MessageID, At: Now()}); err != nil {
		return nil, err
	}
	if err := s.scheduleFollowUp(ctx, slug); err != nil {
		return nil, err
	}
	return map[string]any{"message_id": message.MessageID, "status": "sent"}, nil
}

// RecoverInterrupted settles the runs an app that ended mid-sync left behind: a mailbox still
// marked syncing would never be due again, and a source run still running would show forever.
// The caller owns the workspace (its lock), so nothing of it runs elsewhere.
func (s *Service) RecoverInterrupted() error {
	if _, err := s.DB.Exec(`UPDATE outreach_workflows SET status = CASE WHEN schedule_enabled = 1 THEN 'active' ELSE 'paused' END WHERE user_id = ? AND status = 'syncing'`, s.userID()); err != nil {
		return err
	}
	_, err := s.DB.Exec(`UPDATE outreach_source_runs SET status = 'failed', error = 'OutreachDex closed during this sync.', finished_at = ? WHERE status = 'running' AND source IN (SELECT id FROM outreach_sources WHERE workspace = ?)`,
		nowMillis(), s.Workspace.Root)
	return err
}

// DueMailboxes are the mailboxes whose scheduled sync is due.
func (s *Service) DueMailboxes() ([]string, error) {
	rows, err := s.DB.Query(`SELECT id FROM outreach_workflows WHERE user_id = ? AND schedule_enabled = 1 AND next_sync_at IS NOT NULL AND next_sync_at <= ? AND status != 'syncing'`, s.userID(), nowMillis())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
