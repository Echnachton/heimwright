package bundle

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func sample() Bundle {
	return Bundle{
		Manifest: Manifest{PlaybookID: "p", Name: "P", Hosts: []string{"a"}},
		Files:    map[string][]byte{PlaybookName: []byte("[]"), InventoryName: []byte("all: {}"), "templates/x.j2": []byte("hi")},
	}
}

func TestRoundTrip(t *testing.T) {
	var buf bytes.Buffer
	if err := sample().Write(&buf); err != nil {
		t.Fatal(err)
	}
	got, err := Read(&buf)
	if err != nil {
		t.Fatal(err)
	}
	if got.Hash() != sample().Hash() {
		t.Error("hash changed in transit")
	}
	dir := t.TempDir()
	if err := got.Extract(dir); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "templates/x.j2")); string(data) != "hi" {
		t.Errorf("template = %q", data)
	}
	got.Files["templates/x.j2"] = []byte("changed")
	if got.Hash() == sample().Hash() {
		t.Error("hash ignores a changed template")
	}
}

func TestHostileArchives(t *testing.T) {
	for name, h := range map[string]tar.Header{
		"traversal":     {Name: "../evil", Typeflag: tar.TypeReg},
		"nested":        {Name: "files/../../evil", Typeflag: tar.TypeReg},
		"absolute":      {Name: "/etc/passwd", Typeflag: tar.TypeReg},
		"symlink":       {Name: "files/x", Linkname: "/etc/passwd", Typeflag: tar.TypeSymlink},
		"hard link":     {Name: "files/x", Linkname: "/etc/passwd", Typeflag: tar.TypeLink},
		"ansible.cfg":   {Name: "ansible.cfg", Typeflag: tar.TypeReg},
		"module":        {Name: "library/apt.py", Typeflag: tar.TypeReg},
		"group vars":    {Name: "group_vars/all.yml", Typeflag: tar.TypeReg},
		"declared huge": {Name: "files/x", Size: 1 << 40, Typeflag: tar.TypeReg},
	} {
		t.Run(name, func(t *testing.T) {
			var buf bytes.Buffer
			gz := gzip.NewWriter(&buf)
			tw := tar.NewWriter(gz)
			if err := tw.WriteHeader(&h); err != nil {
				t.Fatal(err)
			}
			tw.Flush()
			gz.Close()
			_, err := Read(&buf)
			if err == nil {
				t.Fatal("accepted")
			}
			if strings.Contains(err.Error(), "manifest") {
				t.Fatalf("rejected for the wrong reason: %v", err)
			}
		})
	}
}
