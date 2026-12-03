// SPDX-License-Identifier: AGPL-3.0-or-later

package core

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// ContactsFile is the workspace's contacts workbook.
const ContactsFile = "contacts.ktable"

// Folders every workspace has.
var folders = []string{"people", "intake", "drafts", "mail", "campaigns", PlaybookDir}

// ErrConflict is a write whose expected version is no longer the file's.
var ErrConflict = errors.New("The file was changed elsewhere. Reopen it before editing.")

// Workspace is a folder of the person's files. Every path is relative to its checked root.
type Workspace struct {
	Root string
}

// OpenWorkspace opens an existing workspace folder.
func OpenWorkspace(dir string) (*Workspace, error) {
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, err
	}
	root, err = filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	w := &Workspace{Root: root}
	if err := w.adoptLegacyConfig(); err != nil {
		return nil, err
	}
	if _, err := w.LoadConfig(); err != nil {
		return nil, err
	}
	// Best effort: a folder that can't be written to still opens.
	w.ensureGitignore()
	return w, nil
}

// GitignoreFile lists the files the app leaves in a workspace that must not be committed.
const GitignoreFile = ".gitignore"

// gitignore is a new workspace's .gitignore: the lock that marks a workspace open (and the one of
// 0.1.x), the temporary files of an atomic write (left only if the app stopped mid-write), and the
// Finder's folder settings. Everything else is the person's content and stays committable.
const gitignore = `# Written by OutreachDex. Files the app keeps while a workspace is open, or leaves if it stops
# in the middle of a write; everything else here is your content and can be committed.
.outreachdex.lock
.globalcontact.lock
.write-*
.khp-staging-*
.DS_Store
`

// ensureGitignore writes the workspace's .gitignore when it has none; an existing one, whatever
// it says, is never changed.
func (w *Workspace) ensureGitignore() error {
	p := filepath.Join(w.Root, GitignoreFile)
	if _, err := os.Lstat(p); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	tmp, err := os.CreateTemp(w.Root, ".write-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.WriteString(gitignore); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return err
	}
	tmp.Close()
	// Link fails when the file appeared meanwhile, so one written by someone else is kept.
	if err := os.Link(tmp.Name(), p); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	return nil
}

// LegacyConfigFile is the configuration of workspaces made by OutreachDex 0.1.x. Their files are
// the same otherwise, so such a workspace is adopted by copying it to ConfigFile; the original
// stays, so 0.1.x still opens the folder.
const LegacyConfigFile = "globalcontact.toml"

func (w *Workspace) adoptLegacyConfig() error {
	if _, err := os.Lstat(filepath.Join(w.Root, ConfigFile)); !errors.Is(err, os.ErrNotExist) {
		return nil
	}
	text, err := os.ReadFile(filepath.Join(w.Root, LegacyConfigFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := ParseConfig(text); err != nil {
		return fmt.Errorf("%s: %w", LegacyConfigFile, err)
	}
	return w.writeNew(ConfigFile, text)
}

// CreateWorkspace makes dir a new workspace from a template: its folders, configuration and
// playbooks. The contacts workbook is created by the caller, which owns the table kit.
func CreateWorkspace(dir, templateID string) (*Workspace, error) {
	if _, err := template(templateID); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, err
	}
	w := &Workspace{Root: root}
	if _, err := os.Lstat(filepath.Join(root, ContactsFile)); err == nil {
		return nil, fmt.Errorf("%s already exists. Open the workspace instead.", ContactsFile)
	}
	for _, f := range folders {
		p := filepath.Join(root, f)
		if info, err := os.Lstat(p); err == nil && info.Mode()&fs.ModeSymlink != 0 {
			return nil, fmt.Errorf("Workspace folders can't be symbolic links: %s", f)
		}
		if err := os.MkdirAll(p, 0o755); err != nil {
			return nil, err
		}
	}
	if err := w.installTemplate(templateID); err != nil {
		return nil, err
	}
	if err := w.ensureGitignore(); err != nil {
		return nil, err
	}
	return w, nil
}

// File resolves rel (slash-separated) inside the workspace. Hidden files, `..` and symbolic
// links are refused.
func (w *Workspace) File(rel string) (string, error) {
	if rel == "" || strings.Contains(rel, `\`) || filepath.IsAbs(rel) {
		return "", errors.New("The path must be inside the workspace.")
	}
	target := w.Root
	for _, part := range strings.Split(rel, "/") {
		if part == "" || part == "." || part == ".." || strings.HasPrefix(part, ".") {
			return "", errors.New("The path must be inside the workspace and can't name hidden files.")
		}
		target = filepath.Join(target, part)
		if info, err := os.Lstat(target); err == nil && info.Mode()&fs.ModeSymlink != 0 {
			return "", errors.New("Workspace paths can't contain symbolic links.")
		}
	}
	return target, nil
}

// Version is the content version of the file at path, or nil when it doesn't exist. Hosts and
// kits compare versions only for equality.
func Version(path string) (*string, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	v := version(b)
	return &v, nil
}

func version(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// Stamp is rel's current version, or nil when it doesn't exist.
func (w *Workspace) Stamp(rel string) (*string, error) {
	p, err := w.File(rel)
	if err != nil {
		return nil, err
	}
	return Version(p)
}

// Read reads rel with its version.
func (w *Workspace) Read(rel string) ([]byte, string, error) {
	p, err := w.File(rel)
	if err != nil {
		return nil, "", err
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, "", err
	}
	return b, version(b), nil
}

// MaxDocument is the largest document the editors may write.
const MaxDocument = 64 << 20

// Write replaces rel atomically while its version is still expected; a nil expected creates a
// file that must not exist yet. It answers the new version.
func (w *Workspace) Write(rel string, b []byte, expected *string) (string, error) {
	p, err := w.File(rel)
	if err != nil {
		return "", err
	}
	if len(b) > MaxDocument {
		return "", errors.New("The document is over 64 MB.")
	}
	switch filepath.Ext(p) {
	case ".ktable", ".md":
	default:
		return "", errors.New("Only .ktable and .md documents can be written here.")
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".write-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return "", err
	}
	tmp.Close()
	// Checked right before the rename, after the bytes are on disk.
	current, err := Version(p)
	if err != nil {
		return "", err
	}
	if (expected == nil) != (current == nil) || expected != nil && *expected != *current {
		return "", ErrConflict
	}
	if expected == nil {
		// Link fails when the target appeared meanwhile, so a create never replaces a file.
		if err := os.Link(tmp.Name(), p); err != nil {
			if errors.Is(err, fs.ErrExist) {
				return "", ErrConflict
			}
			return "", err
		}
	} else if err := os.Rename(tmp.Name(), p); err != nil {
		return "", err
	}
	return version(b), nil
}

// writeNew creates rel with text unless it exists (configuration and playbooks).
func (w *Workspace) writeNew(rel string, text []byte) error {
	p, err := w.File(rel)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(p); err == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".write-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(text); err != nil {
		tmp.Close()
		return err
	}
	tmp.Close()
	return os.Link(tmp.Name(), p)
}
