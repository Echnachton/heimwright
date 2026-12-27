package store

import (
	"errors"
	"testing"
	"time"

	"github.com/Echnachton/heimwright/internal/playbook"
)

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestNewUserGetsAStarterWorkspace(t *testing.T) {
	s := open(t)
	u, err := s.CreateUser(t.Context(), "oidc", "sub", "Ada", "ada@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.UserByIdentity(t.Context(), "oidc", "sub"); err != nil || got != u {
		t.Errorf("got %+v, %v", got, err)
	}
	ws, err := s.Workspaces(t.Context(), u.ID)
	if err != nil || len(ws) != 1 || ws[0].Role != "owner" {
		t.Fatalf("workspaces = %+v, %v", ws, err)
	}
	c, err := s.Content(ws[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Blocks) != 4 || len(c.Playbooks) != 2 || len(c.Files) != 1 || len(c.ETags) != 8 {
		t.Errorf("content = %+v", c)
	}
}

func TestStaleWritesAreRefused(t *testing.T) {
	s := open(t)
	p := playbook.Playbook{ID: "p", Name: "One"}
	first, err := s.PutPlaybook("w", p, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.PutPlaybook("w", p, ""); !errors.Is(err, ErrConflict) {
		t.Errorf("create over existing: %v", err)
	}
	p.Name = "Two"
	second, err := s.PutPlaybook("w", p, first)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.PutPlaybook("w", p, first); !errors.Is(err, ErrConflict) {
		t.Errorf("stale update: %v", err)
	}
	if err := s.Delete("w", "playbooks", "p", first); !errors.Is(err, ErrConflict) {
		t.Errorf("stale delete: %v", err)
	}
	if err := s.Delete("w", "playbooks", "p", second); err != nil {
		t.Error(err)
	}
}

func TestUnsafeNamesAreRefused(t *testing.T) {
	s := open(t)
	for _, name := range []string{"", ".", "..", "../x", "a/b", ".hidden", "/etc/passwd"} {
		if _, err := s.PutFile("w", name, "x", ""); !errors.Is(err, ErrInvalid) {
			t.Errorf("file %q: %v", name, err)
		}
	}
	if _, err := s.PutFile("../w", "x", "x", ""); !errors.Is(err, ErrInvalid) {
		t.Errorf("workspace: %v", err)
	}
}

func TestSessions(t *testing.T) {
	s := open(t)
	ctx := t.Context()
	u, err := s.CreateUser(ctx, "oidc", "sub", "Ada", "")
	if err != nil {
		t.Fatal(err)
	}
	token, _ := s.NewSession(ctx, u.ID, Web, time.Hour)
	if _, err := s.SessionUser(ctx, token, Web); err != nil {
		t.Error(err)
	}
	if _, err := s.SessionUser(ctx, token, Desktop); !errors.Is(err, ErrNotFound) {
		t.Errorf("wrong kind: %v", err)
	}
	if err := s.EndSession(ctx, token); err != nil {
		t.Error(err)
	}
	if _, err := s.SessionUser(ctx, token, Web); !errors.Is(err, ErrNotFound) {
		t.Errorf("ended: %v", err)
	}
	old, _ := s.NewSession(ctx, u.ID, Web, -time.Second)
	if _, err := s.SessionUser(ctx, old, Web); !errors.Is(err, ErrNotFound) {
		t.Errorf("expired: %v", err)
	}
}
