// SPDX-License-Identifier: AGPL-3.0-or-later

// Package kitserve unpacks the kit packages of a Kition SDK bundle and serves them on an origin
// of their own, as the embed reference (section 3, UI-H3) asks: the page frames them from there.
package kitserve

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// Package is one unpacked kit package.
type Package struct {
	ID      string `json:"id"`      // kit-ui.json kitId, the embed's kit.id
	Version string `json:"version"` // kit-ui.json version
	Folder  string `json:"folder"`  // the package's top folder, e.g. table-ui
	Entry   string `json:"entry"`
	dir     string
}

// Install unpacks every kits/*.tgz of bundle into cache (once per package version) and answers
// the packages.
func Install(bundle, cache string) ([]Package, error) {
	archives, err := filepath.Glob(filepath.Join(bundle, "kits", "*.tgz"))
	if err != nil {
		return nil, err
	}
	if len(archives) == 0 {
		return nil, fmt.Errorf("no kit packages in %s", filepath.Join(bundle, "kits"))
	}
	var packages []Package
	for _, archive := range archives {
		dest := filepath.Join(cache, strings.TrimSuffix(filepath.Base(archive), ".tgz"))
		if _, err := os.Stat(filepath.Join(dest, ".complete")); err != nil {
			os.RemoveAll(dest)
			if err := unpack(archive, dest); err != nil {
				return nil, fmt.Errorf("%s: %w", filepath.Base(archive), err)
			}
			if err := os.WriteFile(filepath.Join(dest, ".complete"), nil, 0o644); err != nil {
				return nil, err
			}
		}
		found, err := filepath.Glob(filepath.Join(dest, "*", "kit-ui.json"))
		if err != nil || len(found) != 1 {
			return nil, fmt.Errorf("%s: expected one folder with kit-ui.json", filepath.Base(archive))
		}
		text, err := os.ReadFile(found[0])
		if err != nil {
			return nil, err
		}
		var ui struct {
			KitID   string `json:"kitId"`
			Version string `json:"version"`
			Entry   string `json:"entry"`
		}
		if err := json.Unmarshal(text, &ui); err != nil {
			return nil, fmt.Errorf("%s: %w", found[0], err)
		}
		dir := filepath.Dir(found[0])
		packages = append(packages, Package{ID: ui.KitID, Version: ui.Version, Folder: filepath.Base(dir), Entry: ui.Entry, dir: dir})
	}
	return packages, nil
}

func unpack(archive, dest string) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	r := tar.NewReader(gz)
	for {
		h, err := r.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		target := filepath.Join(dest, filepath.FromSlash(h.Name))
		if !strings.HasPrefix(target, filepath.Clean(dest)+string(filepath.Separator)) {
			return fmt.Errorf("%q leaves the package", h.Name)
		}
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
			if err != nil {
				return err
			}
			if _, err := io.Copy(out, r); err != nil {
				out.Close()
				return err
			}
			out.Close()
		}
	}
}

// Server serves the packages on 127.0.0.1.
type Server struct {
	URL      string // http://127.0.0.1:<port>
	Packages []Package
	listener net.Listener
}

// Serve starts serving packages; frameAncestors are the page origins allowed to frame them.
func Serve(packages []Package, frameAncestors []string) (*Server, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	mime.AddExtensionType(".wasm", "application/wasm")
	csp := "default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; worker-src 'self' blob:; style-src 'self' 'unsafe-inline'; " +
		"img-src 'self' data: blob:; font-src 'self' data: blob:; connect-src 'self' data: blob:; media-src 'self' data: blob:; " +
		"object-src 'none'; base-uri 'self'; frame-ancestors " + strings.Join(frameAncestors, " ")
	mux := http.NewServeMux()
	for _, p := range packages {
		mux.Handle("/"+p.Folder+"/", http.StripPrefix("/"+p.Folder+"/", http.FileServer(http.Dir(p.dir))))
	}
	s := &Server{URL: "http://" + l.Addr().String(), Packages: packages, listener: l}
	go http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cross-Origin-Resource-Policy", "cross-origin")
		h.Set("Cache-Control", "no-cache")
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "read only", http.StatusMethodNotAllowed)
			return
		}
		if os.Getenv("OUTREACHDEX_DEBUG") != "" {
			log.Printf("kit origin GET %s", r.URL.Path)
		}
		mux.ServeHTTP(w, r)
	}))
	return s, nil
}

func (s *Server) Close() error { return s.listener.Close() }
