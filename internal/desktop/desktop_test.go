package desktop

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zalando/go-keyring"

	"github.com/Echnachton/heimwright/internal/api"
	"github.com/Echnachton/heimwright/internal/bundle"
	"github.com/Echnachton/heimwright/internal/runner"
	"github.com/Echnachton/heimwright/internal/store"
)

// fakeServer hands out one bundle and collects summaries.
type fakeServer struct {
	*httptest.Server
	bundle  bundle.Bundle
	offline bool
	runs    []store.Run
}

func newServer(t *testing.T, tasks string, secrets ...string) *fakeServer {
	f := &fakeServer{bundle: bundle.Bundle{
		Manifest: bundle.Manifest{PlaybookID: "p", Name: "P", Hosts: []string{"here"}, Secrets: secrets},
		Files: map[string][]byte{
			bundle.InventoryName: []byte("all: {hosts: {here: {ansible_connection: local}}}"),
			bundle.PlaybookName:  []byte("- hosts: all\n  gather_facts: false\n  tasks:\n" + tasks),
		}}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/session", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(401)
			return
		}
		json.NewEncoder(w).Encode(api.Session{User: store.User{Name: "Ada"}, Workspaces: []store.Workspace{{ID: "w"}}})
	})
	mux.HandleFunc("GET /api/w/w/playbooks/p/bundle", func(w http.ResponseWriter, _ *http.Request) { f.bundle.Write(w) })
	mux.HandleFunc("POST /api/w/w/runs", func(w http.ResponseWriter, r *http.Request) {
		if f.offline {
			w.WriteHeader(503)
			return
		}
		var run store.Run
		json.NewDecoder(r.Body).Decode(&run)
		f.runs = append(f.runs, run)
		w.WriteHeader(204)
	})
	mux.HandleFunc("GET /auth/desktop", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://127.0.0.1:"+r.FormValue("port")+"/callback?code=c&state="+r.FormValue("state"), http.StatusSeeOther)
	})
	mux.HandleFunc("POST /auth/desktop/token", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte(`{"token":"tok"}`)) })
	f.Server = httptest.NewServer(mux)
	t.Cleanup(f.Close)
	return f
}

func newApp(t *testing.T, f *fakeServer) *App {
	keyring.MockInit()
	a, err := New(t.TempDir(), func(u string) error {
		res, err := http.Get(u)
		if err == nil {
			res.Body.Close()
		}
		return err
	}, func(string, any) {})
	if err != nil {
		t.Fatal(err)
	}
	if p, err := filepath.Abs("../../.venv/bin/ansible-playbook"); err == nil {
		if _, err := os.Stat(p); err == nil {
			a.find = func() (string, error) { return p, nil }
		}
	}
	if _, err := a.find(); err != nil {
		t.Skip(err)
	}
	s, err := a.SignIn(t.Context(), f.URL)
	if err != nil || !s.SignedIn || s.User.Name != "Ada" {
		t.Fatalf("sign-in = %+v, %v", s, err)
	}
	return a
}

func open(t *testing.T, a *App) Opened {
	t.Helper()
	o, err := a.Open(t.Context(), "w", "p")
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func refused(t *testing.T, a *App, mode, hash, want string) {
	t.Helper()
	if _, err := a.Run(t.Context(), mode, hash, ""); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("%s: err = %v, want %q", mode, err, want)
	}
}

func TestApproveThenPreviewThenRun(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "marker")
	f := newServer(t, "    - ansible.builtin.copy: {content: x, dest: '"+marker+"'}\n")
	a := newApp(t, f)
	o := open(t, a)
	if o.Approved || !o.FirstTime || len(o.Changes) != 2 {
		t.Fatalf("opened = %+v", o)
	}
	refused(t, a, Preview, o.Hash, "approve")
	if a.Approve("other") == nil {
		t.Error("approved a version that wasn't shown")
	}
	if err := a.Approve(o.Hash); err != nil {
		t.Fatal(err)
	}
	refused(t, a, Real, o.Hash, "preview")
	if _, err := a.Run(t.Context(), Preview, o.Hash, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("preview changed something")
	}
	out, err := a.Run(t.Context(), Real, o.Hash, "")
	if err != nil || out.Hosts[0].Status != "ok" || out.Hosts[0].Changed != 1 {
		t.Fatalf("run = %+v, %v", out, err)
	}
	refused(t, a, Retry, o.Hash, "nothing to retry")
	if len(f.runs) != 2 || f.runs[1].Mode != "run" {
		t.Errorf("summaries = %+v", f.runs)
	}

	// Same version: still approved. New version: approve and preview again.
	if o = open(t, a); !o.Approved || len(o.Changes) != 0 {
		t.Errorf("reopened = %+v", o)
	}
	f.bundle.Files[bundle.PlaybookName] = append(f.bundle.Files[bundle.PlaybookName], "    - ansible.builtin.command: id\n"...)
	n := open(t, a)
	if n.Approved || n.FirstTime || len(n.Changes) != 1 || n.Changes[0].Lines[len(n.Changes[0].Lines)-1].Kind != "+" {
		t.Errorf("changed version = %+v", n)
	}
	refused(t, a, Preview, o.Hash, "changed")
	refused(t, a, Preview, n.Hash, "approve")
}

func TestSecretsAndRetry(t *testing.T) {
	gate := filepath.Join(t.TempDir(), "gate")
	f := newServer(t, "    - ansible.builtin.assert: {that: vault_token == 's3cret'}\n    - ansible.builtin.command: test -e "+gate+"\n", "token")
	a := newApp(t, f)
	o := open(t, a)
	if err := a.Approve(o.Hash); err != nil {
		t.Fatal(err)
	}
	refused(t, a, Preview, o.Hash, "secret")
	if a.SaveSecrets(map[string]string{"other": "x"}) == nil {
		t.Error("saved a secret the playbook doesn't have")
	}
	if err := a.SaveSecrets(map[string]string{"token": "s3cret"}); err != nil {
		t.Fatal(err)
	}
	if !open(t, a).Secrets[0].Saved {
		t.Error("secret not remembered")
	}
	filepath.WalkDir(a.dir, func(p string, _ os.DirEntry, _ error) error {
		if data, _ := os.ReadFile(p); strings.Contains(string(data), "s3cret") {
			t.Errorf("%s holds the secret in plain text", p)
		}
		return nil
	})

	if _, err := a.Run(t.Context(), Preview, o.Hash, ""); err != nil {
		t.Fatal(err)
	}
	f.offline = true
	out, err := a.Run(t.Context(), Real, o.Hash, "")
	if err != nil || out.Hosts[0].Status != "failed" {
		t.Fatalf("run = %+v, %v", out, err)
	}
	if err := os.WriteFile(gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	f.offline = false
	if out, err = a.Run(t.Context(), Retry, o.Hash, ""); err != nil || out.Hosts[0].Status != "ok" {
		t.Fatalf("retry = %+v, %v", out, err)
	}
	if len(f.runs) != 3 {
		t.Errorf("got %d summaries, want 3 including the one that had to wait", len(f.runs))
	}
}

func TestMissingAnsibleIsReported(t *testing.T) {
	keyring.MockInit()
	a, err := New(t.TempDir(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	a.find = func() (string, error) { return "", runner.ErrNoAnsible }
	s, err := a.Start(t.Context())
	if err != nil || s.Problem == "" || s.SignedIn {
		t.Errorf("status = %+v, %v", s, err)
	}
}

func TestServerAddresses(t *testing.T) {
	for in, want := range map[string]string{
		"heim.example.com": "https://heim.example.com", " https://h.test/ ": "https://h.test", "http://localhost:8080": "http://localhost:8080",
		"http://h.test": "", "ftp://h.test": "", "https://u:p@h.test": "", "https://h.test/x": "", "": "",
	} {
		if got, err := cleanServer(in); got != want || (err == nil) != (want != "") {
			t.Errorf("%q = %q, %v", in, got, err)
		}
	}
}
