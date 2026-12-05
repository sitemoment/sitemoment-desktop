// SPDX-License-Identifier: AGPL-3.0-or-later

package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sitemoment/sitemoment-desktop/internal/outreach/core"
	"github.com/sitemoment/sitemoment-desktop/internal/outreach/service"
	"github.com/sitemoment/sitemoment-desktop/internal/outreach/store"
	"github.com/sitemoment/sitemoment-desktop/internal/secret"
)

func TestSiteWorkspacePathSanitization(t *testing.T) {
	a := &App{SitesRoot: "/tmp/sm/sites", Managed: "/tmp/sm/outreach/workspace"}
	if got := a.SiteWorkspaceDir("kition.ai"); got != filepath.Join("/tmp/sm/sites", "kition.ai", "outreach") {
		t.Fatalf("SiteWorkspaceDir(kition.ai) = %q", got)
	}
	if got := a.SiteWorkspaceDir(""); got != "/tmp/sm/outreach/workspace" {
		t.Fatalf("SiteWorkspaceDir('') = %q, want Managed", got)
	}
	if got := SanitizeSiteHost("sub.example.com:8443"); got != "sub.example.com_8443" {
		t.Fatalf("SanitizeSiteHost = %q", got)
	}
}

func TestSharedGlobalSMTPAccountsAcrossDomainWorkspaces(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	legacyRoot := filepath.Join(dir, "outreach", "workspace")
	siteRoot := filepath.Join(dir, "sites", "kition.ai", "outreach")
	if err := os.MkdirAll(legacyRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(siteRoot, 0o755); err != nil {
		t.Fatal(err)
	}

	secrets := secret.NewMemory()
	globalSvc := &service.Service{
		Workspace: &core.Workspace{Root: legacyRoot},
		DB:        db,
		MailRoot:  legacyRoot,
		Mail:      &service.MailState{Secrets: secrets},
	}
	saved, err := globalSvc.SaveSMTPAccount("", map[string]any{
		"name":     "Kition Mail",
		"password": "app-password",
		"settings": map[string]any{
			"host":     "smtp.gmail.com",
			"port":     587.0,
			"username": "hello@kition.ai",
			"from":     "hello@kition.ai",
			"tlsMode":  "starttls",
		},
	})
	if err != nil {
		t.Fatalf("SaveSMTPAccount failed: %v", err)
	}

	// Domain workspace has a different Root, but shares MailRoot so it immediately sees Kition Mail.
	domainSvc := &service.Service{
		Workspace: &core.Workspace{Root: siteRoot},
		DB:        db,
		MailRoot:  legacyRoot,
		Mail:      &service.MailState{Secrets: secrets},
	}
	list, err := domainSvc.SMTPAccounts()
	if err != nil {
		t.Fatalf("domain SMTPAccounts failed: %v", err)
	}
	if len(list) != 1 || list[0].ID != saved.ID {
		t.Fatalf("expected shared SMTP account %q, got %+v", saved.ID, list)
	}
}

func TestCopyFileAndDirIfMissingPreservesExisting(t *testing.T) {
	src := t.TempDir()
	dst := t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "a.md"), []byte("from-src"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dst, "a.md"), []byte("keep-dst"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(src, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "sub", "b.md"), []byte("copied"), 0o644); err != nil {
		t.Fatal(err)
	}
	copyDirIfMissing(src, dst)

	aBytes, _ := os.ReadFile(filepath.Join(dst, "a.md"))
	if string(aBytes) != "keep-dst" {
		t.Fatalf("existing file overwritten: %q", string(aBytes))
	}
	bBytes, err := os.ReadFile(filepath.Join(dst, "sub", "b.md"))
	if err != nil || string(bBytes) != "copied" {
		t.Fatalf("missing copied file: %v %q", err, string(bBytes))
	}
}

func TestCopyLegacyDocumentsBringsMailAndAttachments(t *testing.T) {
	legacy, target := t.TempDir(), t.TempDir()
	write := func(root, rel, body string) {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	msg := "mail/messages/2026/10/Re- Thanks (5f07d09aacc2).md"
	write(legacy, msg, "hi\n\n## Attachments\n\n- [a.pdf](<../../../attachments/5f07d09aacc2/01-a.pdf>)\n- [x](<../../../../../people/secret.md>)\n")
	write(legacy, "mail/attachments/5f07d09aacc2/01-a.pdf", "pdf")
	write(legacy, "people/secret.md", "not an attachment")
	write(legacy, "sources/kept.md", "legacy")
	write(target, "sources/kept.md", "site")

	n := copyLegacyDocuments(legacy, target, []string{msg, "sources/kept.md", "../escape.md", "mail/missing.md", ""})
	if n != 1 {
		t.Fatalf("copied %d documents, want 1", n)
	}
	if b, err := os.ReadFile(filepath.Join(target, filepath.FromSlash(msg))); err != nil || len(b) == 0 {
		t.Fatalf("message not copied: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(target, "mail/attachments/5f07d09aacc2/01-a.pdf")); err != nil || string(b) != "pdf" {
		t.Fatalf("attachment not copied: %v %q", err, b)
	}
	if _, err := os.Stat(filepath.Join(target, "people/secret.md")); err == nil {
		t.Fatal("a link outside mail/attachments was copied")
	}
	if b, _ := os.ReadFile(filepath.Join(target, "sources/kept.md")); string(b) != "site" {
		t.Fatalf("existing document overwritten: %q", b)
	}
}
