// SPDX-License-Identifier: AGPL-3.0-or-later

package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/sitemoment/sitemoment-desktop/internal/outreach/core"
)

// SiteMoment keeps 外联's one workspace in its own data folder (App.Managed): everything of
// outreach lives in SiteMoment. MoveIn brings a workspace the OutreachDex app used there once.

// movedNote is left in a workspace folder MoveIn copied, so nobody keeps working in it.
const movedNote = "已搬到SiteMoment.txt"

// skipOnMove are files a copy leaves behind: the old app's locks and Finder's metadata.
var skipOnMove = map[string]bool{".outreachdex.lock": true, ".globalcontact.lock": true, ".DS_Store": true}

// MoveIn copies the workspace the OutreachDex app used into managed, once: the last workspace
// in the database (it came over from OutreachDex), else the first of candidates that is a
// workspace. The database's mailboxes, sources, terminals and lists follow it, and the old
// folder stays as it was (a backup) with a note saying where it went. It answers the folder it
// copied, "" when there was nothing to do; it fails while another app has the old folder open.
func (a *App) MoveIn(ctx context.Context, managed string, candidates []string) (string, error) {
	if isWorkspace(managed) {
		return "", nil
	}
	var last string
	a.DB.Setting("last_workspace", &last)
	from := ""
	for _, dir := range append([]string{last}, candidates...) {
		if dir != "" && filepath.Clean(dir) != filepath.Clean(managed) && isWorkspace(dir) {
			from = dir
			break
		}
	}
	if from == "" {
		return "", nil
	}
	from, err := filepath.EvalSymlinks(from)
	if err != nil {
		return "", err
	}
	// The old app mustn't write while the copy runs: hold its lock for the copy.
	lock, err := os.OpenFile(filepath.Join(from, ".outreachdex.lock"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return "", err
	}
	defer lock.Close()
	if err := lockFile(lock); err != nil {
		return "", fmt.Errorf("%s 还在 OutreachDex 里打开着。退出 OutreachDex 后重新打开 SiteMoment，外联会把它搬进来。", from)
	}
	if err := os.MkdirAll(filepath.Dir(managed), 0o700); err != nil {
		return "", err
	}
	tmp := managed + ".moving"
	os.RemoveAll(tmp)
	if err := copyTree(ctx, from, tmp); err != nil {
		os.RemoveAll(tmp)
		return "", fmt.Errorf("copy %s: %w", from, err)
	}
	if err := os.Rename(tmp, managed); err != nil {
		os.RemoveAll(tmp)
		return "", err
	}
	to, err := filepath.EvalSymlinks(managed)
	if err != nil {
		return "", err
	}
	if err := a.DB.MoveWorkspace(from, to); err != nil {
		return "", err
	}
	note := fmt.Sprintf("这个工作区已在 %s 复制到 SiteMoment（%s），以后在 SiteMoment 的「外联」里使用。\n这里的文件是搬家前的备份，不会再更新。\n", time.Now().Format("2006-01-02 15:04"), to)
	os.WriteFile(filepath.Join(from, movedNote), []byte(note), 0o644)
	return from, nil
}

// OpenManaged opens the managed workspace, making it (blank) the first time.
func (a *App) OpenManaged(ctx context.Context) (map[string]any, error) {
	if a.Managed == "" {
		return nil, errors.New("no managed workspace")
	}
	if a.ManagedBlocked != nil {
		return nil, a.ManagedBlocked
	}
	return a.Open(ctx, a.Managed, !isWorkspace(a.Managed), "")
}

func isWorkspace(dir string) bool {
	info, err := os.Stat(filepath.Join(dir, core.ContactsFile))
	return err == nil && info.Mode().IsRegular()
}

// copyTree copies the folder from to the new folder to: files with their modes and times,
// folders, symbolic links as links.
func copyTree(ctx context.Context, from, to string) error {
	return filepath.WalkDir(from, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		rel, _ := filepath.Rel(from, path)
		if skipOnMove[d.Name()] {
			return nil
		}
		target := filepath.Join(to, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case d.IsDir():
			return os.MkdirAll(target, info.Mode().Perm()|0o700)
		case info.Mode()&fs.ModeSymlink != 0:
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			return os.Symlink(link, target)
		case info.Mode().IsRegular():
			if err := copyFile(path, target, info.Mode().Perm()); err != nil {
				return err
			}
			return os.Chtimes(target, info.ModTime(), info.ModTime())
		}
		return nil // sockets and the like
	})
}

func copyFile(from, to string, perm fs.FileMode) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_WRONLY|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
