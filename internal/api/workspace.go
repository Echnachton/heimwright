package api

import (
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Echnachton/heimwright/internal/bundle"
	"github.com/Echnachton/heimwright/internal/playbook"
	"github.com/Echnachton/heimwright/internal/store"
)

// member is a caller who has been checked against the workspace in the URL.
type member struct {
	user      store.User
	workspace store.Workspace
}

type memberHandler func(w http.ResponseWriter, r *http.Request, m member)

// workspaceRoutes is the only place workspace endpoints are registered, so
// none of them can skip the membership check.
func (s *server) workspaceRoutes() http.Handler {
	mux := http.NewServeMux()
	for pattern, h := range map[string]memberHandler{
		"GET /api/w/{ws}/content":               s.content,
		"PUT /api/w/{ws}/blocks/{id}":           s.putBlock,
		"PUT /api/w/{ws}/playbooks/{id}":        s.putPlaybook,
		"PUT /api/w/{ws}/files/{id}":            s.putFile,
		"PUT /api/w/{ws}/inventory":             s.putInventory,
		"DELETE /api/w/{ws}/{kind}/{id}":        s.remove,
		"POST /api/w/{ws}/compile/block":        s.compileBlock,
		"POST /api/w/{ws}/compile/playbook":     s.compilePlaybook,
		"GET /api/w/{ws}/playbooks/{id}/bundle": s.bundle,
		"GET /api/w/{ws}/runs":                  s.runs,
		"POST /api/w/{ws}/runs":                 s.addRun,
	} {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			user, ok := s.user(w, r)
			if !ok {
				return
			}
			ws, err := s.store.Member(r.Context(), r.PathValue("ws"), user.ID)
			if err != nil {
				failErr(w, err) // not found, so outsiders can't tell if it exists
				return
			}
			h(w, r, member{user, ws})
		})
	}
	return mux
}

func (s *server) content(w http.ResponseWriter, _ *http.Request, m member) {
	c, err := s.store.Content(m.workspace.ID)
	if err != nil {
		failErr(w, err)
		return
	}
	reply(w, c)
}

// match reads the caller's expected version: If-Match to update, or
// If-None-Match: * to create.
func match(w http.ResponseWriter, r *http.Request) (string, bool) {
	if tag := strings.Trim(r.Header.Get("If-Match"), `"`); tag != "" && tag != "*" {
		return tag, true
	}
	if r.Header.Get("If-None-Match") == "*" {
		return "", true
	}
	fail(w, http.StatusPreconditionRequired, "Send If-Match, or If-None-Match: * to create.")
	return "", false
}

func save[T any](w http.ResponseWriter, r *http.Request, put func(v T, match string) (string, error)) {
	tag, ok := match(w, r)
	if !ok {
		return
	}
	var v T
	if !read(w, r, &v) {
		return
	}
	next, err := put(v, tag)
	if err != nil {
		failErr(w, err)
		return
	}
	reply(w, Saved{next})
}

func (s *server) putBlock(w http.ResponseWriter, r *http.Request, m member) {
	save(w, r, func(b playbook.Block, tag string) (string, error) {
		b.ID = r.PathValue("id")
		if !b.Raw {
			// Generated tasks always match the form.
			c, err := s.store.Content(m.workspace.ID)
			if err != nil {
				return "", err
			}
			b.Tasks = s.compiler.Block(b, c.Files).Tasks
		}
		return s.store.PutBlock(m.workspace.ID, b, tag)
	})
}

func (s *server) putPlaybook(w http.ResponseWriter, r *http.Request, m member) {
	save(w, r, func(p playbook.Playbook, tag string) (string, error) {
		p.ID = r.PathValue("id")
		return s.store.PutPlaybook(m.workspace.ID, p, tag)
	})
}

func (s *server) putFile(w http.ResponseWriter, r *http.Request, m member) {
	save(w, r, func(content string, tag string) (string, error) {
		if !utf8.ValidString(content) {
			return "", store.ErrInvalid
		}
		return s.store.PutFile(m.workspace.ID, r.PathValue("id"), content, tag)
	})
}

func (s *server) putInventory(w http.ResponseWriter, r *http.Request, m member) {
	tag, ok := match(w, r)
	if !ok {
		return
	}
	var inv playbook.Inventory
	if !read(w, r, &inv) {
		return
	}
	if err := inv.Validate(); err != nil {
		fail(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	next, err := s.store.PutInventory(m.workspace.ID, inv, tag)
	if err != nil {
		failErr(w, err)
		return
	}
	reply(w, Saved{next})
}

func (s *server) remove(w http.ResponseWriter, r *http.Request, m member) {
	tag, ok := match(w, r)
	if !ok {
		return
	}
	kind, id := r.PathValue("kind"), r.PathValue("id")
	if kind == "blocks" {
		c, err := s.store.Content(m.workspace.ID)
		if err != nil {
			failErr(w, err)
			return
		}
		for _, p := range c.Playbooks {
			if slices.ContainsFunc(p.Steps, func(st playbook.Step) bool { return st.Block == id }) {
				fail(w, http.StatusConflict, "The playbook \""+p.Name+"\" still uses this block.")
				return
			}
		}
	}
	if err := s.store.Delete(m.workspace.ID, kind, id, tag); err != nil {
		failErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) compileBlock(w http.ResponseWriter, r *http.Request, m member) {
	var b playbook.Block
	if !read(w, r, &b) {
		return
	}
	c, err := s.store.Content(m.workspace.ID)
	if err != nil {
		failErr(w, err)
		return
	}
	reply(w, s.compiler.Block(b, c.Files))
}

func (s *server) compilePlaybook(w http.ResponseWriter, r *http.Request, m member) {
	var p playbook.Playbook
	if !read(w, r, &p) {
		return
	}
	c, err := s.store.Content(m.workspace.ID)
	if err != nil {
		failErr(w, err)
		return
	}
	reply(w, s.compiler.Playbook(p, c.Compiler()))
}

func (s *server) bundle(w http.ResponseWriter, r *http.Request, m member) {
	c, err := s.store.Content(m.workspace.ID)
	if err != nil {
		failErr(w, err)
		return
	}
	i := slices.IndexFunc(c.Playbooks, func(p playbook.Playbook) bool { return p.ID == r.PathValue("id") })
	if i < 0 {
		failErr(w, store.ErrNotFound)
		return
	}
	p := c.Playbooks[i]
	res := s.compiler.Playbook(p, c.Compiler())
	if len(res.Problems) > 0 {
		fail(w, http.StatusUnprocessableEntity, "This playbook isn't ready to run. "+res.Problems[0].Message)
		return
	}
	b := bundle.Bundle{
		Manifest: bundle.Manifest{PlaybookID: p.ID, Name: p.Name, Hosts: res.Hosts, Secrets: res.Secrets},
		Files: map[string][]byte{
			bundle.PlaybookName:  []byte(res.YAML),
			bundle.InventoryName: []byte(c.Inventory.YAML()),
		},
	}
	for dest, src := range res.Files {
		b.Files[dest] = []byte(c.Files[src])
	}
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Cache-Control", "no-store")
	if err := b.Write(w); err != nil {
		panic(http.ErrAbortHandler) // the client must not see a short bundle as complete
	}
}

func (s *server) runs(w http.ResponseWriter, r *http.Request, m member) {
	runs, err := s.store.Runs(r.Context(), m.workspace.ID)
	if err != nil {
		failErr(w, err)
		return
	}
	reply(w, runs)
}

var (
	runID   = regexp.MustCompile(`^[A-Za-z0-9-]{16,64}$`)
	hashHex = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

func (s *server) addRun(w http.ResponseWriter, r *http.Request, m member) {
	var run store.Run
	if !read(w, r, &run) {
		return
	}
	valid := runID.MatchString(run.ID) && hashHex.MatchString(run.Hash) &&
		(run.Mode == "preview" || run.Mode == "run") && len(run.PlaybookName) <= 200 && len(run.PlaybookID) <= 64 &&
		!run.FinishedAt.Before(run.StartedAt) && run.StartedAt.Before(time.Now().Add(24*time.Hour))
	for _, h := range run.Hosts {
		valid = valid && len(h.Name) <= 255 && slices.Contains([]string{"ok", "failed", "unreachable"}, h.Status)
	}
	if !valid {
		fail(w, http.StatusBadRequest, "That run summary isn't valid.")
		return
	}
	if run.Hosts == nil {
		run.Hosts = []store.HostResult{}
	}
	if err := s.store.AddRun(r.Context(), m.workspace.ID, m.user.ID, run); err != nil {
		failErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
