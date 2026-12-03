// SPDX-License-Identifier: AGPL-3.0-or-later

package kitpool

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// The host contract's H11: each kit executable is pinned with its package (version and
// SHA-256), and one that differs is refused. A packaged app pins the executables it signed in
// LockFile; a development checkout uses the SDK bundle's SHA256SUMS.

// LockFile is the packaged app's pins, beside the bundle's manifest.json.
const LockFile = "kits.lock.json"

// Lock is the content of LockFile.
type Lock struct {
	Kits []Pin `json:"kits"`
}

// Pin is one shipped kit executable.
type Pin struct {
	ID         string `json:"id"`
	Version    string `json:"version"`
	Executable string `json:"executable"` // relative to the bundle
	SHA256     string `json:"sha256"`
}

// Kits are the kits OutreachDex ships: the bundle's kits/<name>/kit.json.
var Kits = []string{"table", "note"}

// Manifest is what OutreachDex reads of a kit's package manifest.
type Manifest struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version string `json:"version"`
	Agent   struct {
		Prefix string `json:"prefix"`
	} `json:"agent"`
}

// ReadManifest reads kits/<name>/kit.json of bundle.
func ReadManifest(bundle, name string) (Manifest, error) {
	var m Manifest
	b, err := os.ReadFile(filepath.Join(bundle, "kits", name, "kit.json"))
	if err != nil {
		return m, err
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return m, fmt.Errorf("kits/%s/kit.json: %w", name, err)
	}
	return m, nil
}

func digest(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// WriteLock pins the bundle's kit executables as they are now (after signing) in LockFile.
func WriteLock(bundle string) (Lock, error) {
	var lock Lock
	for _, name := range Kits {
		m, err := ReadManifest(bundle, name)
		if err != nil {
			return lock, err
		}
		// Every platform's executable the bundle has (a universal app ships darwin-arm64 and
		// darwin-x64), and at least this computer's.
		exes, err := filepath.Glob(filepath.Join(bundle, "bin", "*", "kition-"+name))
		if err != nil {
			return lock, err
		}
		if len(exes) == 0 {
			exes = []string{Executable(bundle, name)}
		}
		for _, exe := range exes {
			sum, err := digest(exe)
			if err != nil {
				return lock, err
			}
			rel, _ := filepath.Rel(bundle, exe)
			lock.Kits = append(lock.Kits, Pin{ID: m.ID, Version: m.Version, Executable: filepath.ToSlash(rel), SHA256: sum})
		}
	}
	b, _ := json.MarshalIndent(lock, "", "  ")
	return lock, os.WriteFile(filepath.Join(bundle, LockFile), append(b, '\n'), 0o644)
}

// pinned answers the SHA-256 the executable rel of bundle is pinned to.
func pinned(bundle, rel string) (string, error) {
	if b, err := os.ReadFile(filepath.Join(bundle, LockFile)); err == nil {
		var lock Lock
		if err := json.Unmarshal(b, &lock); err != nil {
			return "", fmt.Errorf("%s: %w", LockFile, err)
		}
		for _, p := range lock.Kits {
			if p.Executable == rel {
				return p.SHA256, nil
			}
		}
		return "", nil
	}
	f, err := os.Open(filepath.Join(bundle, "SHA256SUMS"))
	if err != nil {
		return "", nil
	}
	defer f.Close()
	lines := bufio.NewScanner(f)
	for lines.Scan() {
		if sum, file, ok := strings.Cut(lines.Text(), "  "); ok && file == rel {
			return sum, nil
		}
	}
	return "", lines.Err()
}

var verified sync.Map // executable path → its file info when it matched its pin

// Verify checks a kit executable of bundle against its pin.
func Verify(bundle, name string) error {
	m, err := ReadManifest(bundle, name)
	if err != nil {
		return fmt.Errorf("The %s kit isn't installed with this OutreachDex. Reinstall OutreachDex.", name)
	}
	exe := Executable(bundle, name)
	info, err := os.Stat(exe)
	if err != nil {
		return fmt.Errorf("The %s kit isn't installed for this computer. Reinstall OutreachDex.", m.Name)
	}
	if seen, ok := verified.Load(exe); ok {
		if s := seen.(os.FileInfo); s.Size() == info.Size() && s.ModTime().Equal(info.ModTime()) {
			return nil
		}
	}
	rel, _ := filepath.Rel(bundle, exe)
	want, err := pinned(bundle, filepath.ToSlash(rel))
	if err != nil {
		return err
	}
	if want == "" {
		return fmt.Errorf("The %s kit isn't pinned in this OutreachDex. Reinstall OutreachDex.", m.Name)
	}
	got, err := digest(exe)
	if err != nil {
		return err
	}
	if got != want {
		return errors.New("The " + m.Name + " kit doesn't match the one this OutreachDex was released with. Reinstall OutreachDex.")
	}
	verified.Store(exe, info)
	return nil
}
