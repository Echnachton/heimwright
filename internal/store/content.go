package store

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/Echnachton/heimwright/internal/playbook"
)

var (
	idPattern   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)
	filePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
)

// Content is everything in a workspace. ETags are keyed by "blocks/<id>",
// "playbooks/<id>", "files/<name>" and "inventory".
type Content struct {
	Blocks    []playbook.Block    `json:"blocks"`
	Playbooks []playbook.Playbook `json:"playbooks"`
	Inventory playbook.Inventory  `json:"inventory"`
	Files     map[string]string   `json:"files"`
	ETags     map[string]string   `json:"etags"`
}

// Compiler returns the content in the form the compiler needs.
func (c Content) Compiler() playbook.Workspace {
	ws := playbook.Workspace{Blocks: map[string]playbook.Block{}, Inventory: c.Inventory, Files: c.Files}
	for _, b := range c.Blocks {
		ws.Blocks[b.ID] = b
	}
	return ws
}

// Content reads a whole workspace as one consistent snapshot.
func (s *Store) Content(ws string) (Content, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	c := Content{
		Blocks: []playbook.Block{}, Playbooks: []playbook.Playbook{},
		Inventory: playbook.Inventory{Groups: []playbook.Group{}}, Files: map[string]string{}, ETags: map[string]string{},
	}
	if !idPattern.MatchString(ws) {
		return c, ErrNotFound
	}

	err := s.each(ws+"/blocks", func(id string) error {
		dir := ws + "/blocks/" + id
		meta, err := s.root.ReadFile(dir + "/meta.yml")
		if errors.Is(err, fs.ErrNotExist) {
			return nil // a create that was interrupted
		}
		if err != nil {
			return err
		}
		tasks, err := s.root.ReadFile(dir + "/tasks.yml")
		if err != nil {
			return err
		}
		var b playbook.Block
		if err := yaml.Unmarshal(meta, &b); err != nil {
			return fmt.Errorf("%s: %w", dir, err)
		}
		b.ID, b.Tasks = id, string(tasks)
		c.Blocks = append(c.Blocks, b.Normal())
		c.ETags["blocks/"+id] = etag(meta, tasks)
		return nil
	})
	if err != nil {
		return c, err
	}

	err = s.each(ws+"/playbooks", func(name string) error {
		data, err := s.root.ReadFile(ws + "/playbooks/" + name)
		if err != nil {
			return err
		}
		var p playbook.Playbook
		if err := yaml.Unmarshal(data, &p); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		p.ID = strings.TrimSuffix(name, ".yml")
		c.Playbooks = append(c.Playbooks, p.Normal())
		c.ETags["playbooks/"+p.ID] = etag(data)
		return nil
	})
	if err != nil {
		return c, err
	}

	err = s.each(ws+"/files", func(name string) error {
		data, err := s.root.ReadFile(ws + "/files/" + name)
		if err != nil {
			return err
		}
		c.Files[name] = string(data)
		c.ETags["files/"+name] = etag(data)
		return nil
	})
	if err != nil {
		return c, err
	}

	data, err := s.root.ReadFile(ws + "/inventory.yml")
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return c, err
	}
	if err == nil {
		if err := yaml.Unmarshal(data, &c.Inventory); err != nil {
			return c, err
		}
		for i := range c.Inventory.Groups {
			if c.Inventory.Groups[i].Hosts == nil {
				c.Inventory.Groups[i].Hosts = []playbook.Host{}
			}
		}
		c.ETags["inventory"] = etag(data)
	}
	return c, nil
}

func (s *Store) each(dir string, f func(name string) error) error {
	entries, err := fs.ReadDir(s.root.FS(), dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.Name()[0] == '.' {
			continue // temporary files
		}
		if err := f(e.Name()); err != nil {
			return err
		}
	}
	return nil
}

// The Put and Delete methods take the ETag the caller last saw, or "" to
// create. They return ErrConflict if the stored item is different.

func (s *Store) PutBlock(ws string, b playbook.Block, match string) (string, error) {
	// The ID is the folder name and the tasks have their own file.
	id, tasks := b.ID, b.Tasks
	b.ID, b.Tasks = "", ""
	meta, err := yaml.Marshal(b)
	if err != nil {
		return "", err
	}
	// Tasks go first: meta.yml is what makes a block exist.
	return s.put(ws, "blocks", id, match, []part{{"/tasks.yml", []byte(tasks)}, {"/meta.yml", meta}})
}

func (s *Store) PutPlaybook(ws string, p playbook.Playbook, match string) (string, error) {
	id := p.ID // the file name
	p.ID = ""
	data, err := yaml.Marshal(p)
	if err != nil {
		return "", err
	}
	return s.put(ws, "playbooks", id, match, []part{{".yml", data}})
}

func (s *Store) PutFile(ws, name, content, match string) (string, error) {
	return s.put(ws, "files", name, match, []part{{"", []byte(content)}})
}

func (s *Store) PutInventory(ws string, inv playbook.Inventory, match string) (string, error) {
	data, err := yaml.Marshal(inv)
	if err != nil {
		return "", err
	}
	return s.put(ws, "inventory", "", match, []part{{".yml", data}})
}

// Delete removes "blocks", "playbooks" or "files" items.
func (s *Store) Delete(ws, kind, id, match string) error {
	base, suffixes, err := locate(ws, kind, id)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current, err := s.current(base, suffixes)
	if err != nil {
		return err
	}
	if current == "" {
		return ErrNotFound
	}
	if current != match {
		return ErrConflict
	}
	if kind == "blocks" {
		return s.root.RemoveAll(base)
	}
	return s.root.Remove(base + suffixes[0])
}

type part struct {
	suffix string
	data   []byte
}

func locate(ws, kind, id string) (base string, suffixes []string, err error) {
	ok := idPattern.MatchString(id)
	switch kind {
	case "blocks":
		suffixes = []string{"/meta.yml", "/tasks.yml"}
	case "playbooks":
		suffixes = []string{".yml"}
	case "files":
		suffixes, ok = []string{""}, filePattern.MatchString(id)
	case "inventory":
		suffixes, ok = []string{".yml"}, id == ""
	default:
		ok = false
	}
	if !ok || !idPattern.MatchString(ws) {
		return "", nil, ErrInvalid
	}
	return path.Join(ws, kind, id), suffixes, nil
}

func (s *Store) put(ws, kind, id, match string, parts []part) (string, error) {
	base, suffixes, err := locate(ws, kind, id)
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current, err := s.current(base, suffixes)
	if err != nil {
		return "", err
	}
	if current != match {
		return "", ErrConflict
	}
	for _, p := range parts {
		if err := s.writeAtomic(base+p.suffix, p.data); err != nil {
			return "", err
		}
	}
	return s.current(base, suffixes)
}

// current returns the ETag of what is stored, or "" if there is nothing.
func (s *Store) current(base string, suffixes []string) (string, error) {
	var all [][]byte
	for _, suffix := range suffixes {
		data, err := s.root.ReadFile(base + suffix)
		if errors.Is(err, fs.ErrNotExist) {
			return "", nil
		}
		if err != nil {
			return "", err
		}
		all = append(all, data)
	}
	return etag(all...), nil
}

func (s *Store) writeAtomic(name string, data []byte) error {
	dir := path.Dir(name)
	if err := s.root.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp := path.Join(dir, ".tmp-"+rand.Text())
	if err := s.root.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := s.root.Rename(tmp, name); err != nil {
		return errors.Join(err, s.root.Remove(tmp))
	}
	return nil
}

func etag(parts ...[]byte) string {
	h := sha256.New()
	for _, p := range parts {
		fmt.Fprintf(h, "%d:", len(p))
		h.Write(p)
	}
	return hex.EncodeToString(h.Sum(nil))[:32]
}
