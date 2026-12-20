package main

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const (
	maxStaticBytes   = 512 << 20 // Uncompressed tar stream, including headers.
	maxStaticEntries = 20000
)

// staticSite extracts the verified archive into a private staging directory,
// or compares a previously extracted site against that same signed archive.
// Never serve the entire release directory: it also contains the archive and signature.
func staticSite(dir string, extract bool) error {
	root := filepath.Join(dir, "site")
	if extract {
		if err := os.Mkdir(root, 0755); err != nil {
			return err
		}
	}
	// Validate the existing tree before opening any files (including symlinks
	// in ancestor directories), and detect extra files during verification.
	files := make(map[string]bool)
	if !extract {
		if err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			if !info.Mode().IsRegular() || p == root {
				return fmt.Errorf("unsafe static site entry %q", p)
			}
			files[p] = true
			if len(files) > maxStaticEntries {
				return fmt.Errorf("too many static site files")
			}
			return nil
		}); err != nil {
			return err
		}
	}
	f, err := os.Open(filepath.Join(dir, "site.tar.gz"))
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	limited := &io.LimitedReader{R: gz, N: maxStaticBytes + 1}
	tr := tar.NewReader(limited)
	seen := make(map[string]bool)
	paths := make(map[string]bool)
	hasIndex := false
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("static tar: %w", err)
		}
		name := path.Clean(h.Name)
		if len(seen) >= maxStaticEntries || seen[name] {
			return fmt.Errorf("too many or duplicate tar entries: %q", name)
		}
		seen[name] = true
		if h.Name == "" || path.IsAbs(h.Name) || strings.Contains(h.Name, "\\") || strings.ContainsRune(h.Name, 0) {
			return fmt.Errorf("unsafe tar path %q", h.Name)
		}
		for _, part := range strings.Split(h.Name, "/") {
			if part == ".." {
				return fmt.Errorf("unsafe tar path %q", h.Name)
			}
		}
		// Count implied directories too, so deeply nested file names cannot
		// create an unbounded number of filesystem entries.
		for p := name; p != "."; p = path.Dir(p) {
			if paths[p] {
				break
			}
			paths[p] = true
			if len(paths) > maxStaticEntries {
				return fmt.Errorf("too many static site paths")
			}
		}
		dst := filepath.Join(root, filepath.FromSlash(name))
		switch h.Typeflag {
		case tar.TypeDir:
			if extract {
				if err := os.MkdirAll(dst, 0755); err != nil {
					return err
				}
			} else if info, err := os.Lstat(dst); err != nil || !info.IsDir() {
				return fmt.Errorf("missing static directory %q", name)
			}
		case tar.TypeReg:
			if name == "." || h.Size < 0 || h.Size > limited.N || h.Size > maxStaticBytes {
				return fmt.Errorf("invalid static file %q", name)
			}
			if name == "index.html" && h.Size > 0 {
				hasIndex = true
			}
			if extract {
				if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
					return err
				}
				out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
				if err != nil {
					return err
				}
				_, err = io.Copy(out, tr)
				if err == nil {
					err = out.Chmod(0644)
				}
				closeErr := out.Close()
				if err != nil {
					return err
				}
				if closeErr != nil {
					return closeErr
				}
			} else {
				if !files[dst] {
					return fmt.Errorf("missing static file %q", name)
				}
				if err := compareStaticFile(dst, tr, h.Size); err != nil {
					return err
				}
				delete(files, dst)
			}
		default:
			return fmt.Errorf("unsupported tar entry type for %q", h.Name)
		}
	}
	// Read through the gzip trailer to check its checksum and enforce the
	// decompression limit even for padding after the tar end marker.
	if _, err := io.Copy(io.Discard, limited); err != nil {
		return err
	}
	if limited.N == 0 {
		return fmt.Errorf("static tar exceeds uncompressed size limit")
	}
	if !hasIndex || len(files) != 0 {
		return fmt.Errorf("static site requires a nonempty index.html and no unexpected files")
	}
	if extract {
		return filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				return os.Chmod(p, 0755)
			}
			return nil
		})
	}
	return nil
}

func compareStaticFile(dst string, expected io.Reader, size int64) error {
	f, err := os.Open(dst)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() != size {
		return fmt.Errorf("static file differs from signed archive: %q", dst)
	}
	actualHash, expectedHash := sha256.New(), sha256.New()
	if _, err := io.Copy(actualHash, f); err != nil {
		return err
	}
	if _, err := io.Copy(expectedHash, expected); err != nil {
		return err
	}
	if string(actualHash.Sum(nil)) != string(expectedHash.Sum(nil)) {
		return fmt.Errorf("static file differs from signed archive: %q", dst)
	}
	return nil
}
