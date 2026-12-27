// Package bundle packs a compiled playbook for the desktop app and unpacks it
// safely. The desktop treats bundles as untrusted input.
package bundle

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const (
	maxFiles = 500
	maxBytes = 32 << 20

	manifestName  = "manifest.json"
	PlaybookName  = "playbook.yml"
	InventoryName = "inventory.yml"
)

// Manifest describes what is in a bundle.
type Manifest struct {
	PlaybookID string   `json:"playbookId"`
	Name       string   `json:"name"`
	Hosts      []string `json:"hosts"`
	Secrets    []string `json:"secrets"`
}

// Bundle is a playbook with everything needed to run it, keyed by path.
type Bundle struct {
	Manifest Manifest
	Files    map[string][]byte
}

// Hash identifies the bundle's exact content, manifest included.
func (b Bundle) Hash() string {
	h := sha256.New()
	add := func(name string, data []byte) {
		for _, part := range [][]byte{[]byte(name), data} {
			binary.Write(h, binary.BigEndian, uint64(len(part)))
			h.Write(part)
		}
	}
	add(manifestName, b.manifest())
	for _, name := range slices.Sorted(maps.Keys(b.Files)) {
		add(name, b.Files[name])
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (b Bundle) manifest() []byte {
	data, err := json.Marshal(b.Manifest)
	if err != nil {
		panic(err) // plain strings always marshal
	}
	return data
}

// Write packs the bundle as a gzipped tar.
func (b Bundle) Write(w io.Writer) error {
	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)
	add := func(name string, data []byte) error {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(data)), Typeflag: tar.TypeReg}); err != nil {
			return err
		}
		_, err := tw.Write(data)
		return err
	}
	if err := add(manifestName, b.manifest()); err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(b.Files)) {
		if err := add(name, b.Files[name]); err != nil {
			return err
		}
	}
	return errors.Join(tw.Close(), gz.Close())
}

// Read unpacks a bundle into memory, refusing anything but plain files at the
// paths a bundle is expected to use.
func Read(r io.Reader) (Bundle, error) {
	b := Bundle{Files: map[string][]byte{}}
	gz, err := gzip.NewReader(r)
	if err != nil {
		return b, fmt.Errorf("bundle: %w", err)
	}
	limited := &io.LimitedReader{R: gz, N: maxBytes}
	tr := tar.NewReader(limited)
	var manifest []byte
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if limited.N <= 0 {
			return b, errors.New("bundle: too large")
		}
		if err != nil {
			return b, fmt.Errorf("bundle: %w", err)
		}
		if h.Typeflag != tar.TypeReg {
			return b, fmt.Errorf("bundle: %q is not a plain file", h.Name)
		}
		if !allowed(h.Name) {
			return b, fmt.Errorf("bundle: unexpected path %q", h.Name)
		}
		if _, dup := b.Files[h.Name]; dup || (h.Name == manifestName && manifest != nil) {
			return b, fmt.Errorf("bundle: %q appears twice", h.Name)
		}
		if len(b.Files) >= maxFiles || h.Size > maxBytes {
			return b, errors.New("bundle: too large")
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			return b, fmt.Errorf("bundle: %w", err)
		}
		if h.Name == manifestName {
			manifest = data
		} else {
			b.Files[h.Name] = data
		}
	}
	if err := json.Unmarshal(manifest, &b.Manifest); err != nil {
		return b, fmt.Errorf("bundle: bad manifest: %w", err)
	}
	for _, name := range []string{PlaybookName, InventoryName} {
		if b.Files[name] == nil {
			return b, fmt.Errorf("bundle: %s is missing", name)
		}
	}
	return b, nil
}

// allowed keeps out paths that Ansible would load by itself, such as
// ansible.cfg, library/ and group_vars/, as well as path traversal.
func allowed(name string) bool {
	if name == manifestName || name == PlaybookName || name == InventoryName {
		return true
	}
	dir, file, ok := strings.Cut(name, "/")
	return ok && (dir == "templates" || dir == "files") && fs.ValidPath(name) &&
		!strings.ContainsAny(file, "/\\\x00") && !strings.HasPrefix(file, ".")
}

// Extract writes the files into dir, which should be new and private.
func (b Bundle) Extract(dir string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	for name, data := range b.Files {
		if d := filepath.Dir(name); d != "." {
			if err := root.Mkdir(d, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
				return err
			}
		}
		if err := root.WriteFile(name, data, 0o600); err != nil {
			return err
		}
	}
	return nil
}
