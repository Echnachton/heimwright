// Package store keeps accounts and run history in SQLite, and workspace
// content (blocks, playbooks, inventory, files) as plain files.
package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	_ "modernc.org/sqlite"

	"github.com/Echnachton/heimwright/internal/playbook"
)

//go:embed schema.sql
var schema string

var (
	ErrNotFound = errors.New("not found")
	ErrConflict = errors.New("someone else changed this first")
	ErrInvalid  = errors.New("invalid name")
)

type Store struct {
	db   *sql.DB
	root *os.Root // data/workspaces
	mu   sync.RWMutex
}

// Open creates the data directory if needed and migrates the database.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(filepath.Join(dir, "workspaces"), 0o700); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(filepath.Join(dir, "workspaces"))
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "heimwright.db")+
		"?_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_txlock=immediate")
	if err != nil {
		return nil, err
	}
	if _, err := db.Exec(schema); err != nil {
		return nil, errors.Join(err, db.Close(), root.Close())
	}
	return &Store{db: db, root: root}, nil
}

func (s *Store) Close() error { return errors.Join(s.db.Close(), s.root.Close()) }

type User struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

type Workspace struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Role string `json:"role"`
}

// UserByIdentity finds the user for a sign-in provider's subject.
func (s *Store) UserByIdentity(ctx context.Context, provider, subject string) (User, error) {
	var u User
	err := s.db.QueryRowContext(ctx, `SELECT u.id, u.name, u.email FROM users u JOIN identities i ON i.user_id = u.id
		WHERE i.provider = ? AND i.subject = ?`, provider, subject).Scan(&u.ID, &u.Name, &u.Email)
	return u, notFound(err)
}

// CreateUser adds a user, their identity and a personal workspace.
func (s *Store) CreateUser(ctx context.Context, provider, subject, name, email string) (User, error) {
	u := User{ID: newID(), Name: name, Email: email}
	ws := newID()
	// Content first: a leftover folder is harmless, an empty workspace is not.
	if err := s.seed(ws); err != nil {
		return u, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return u, err
	}
	defer tx.Rollback()
	now := time.Now().Unix()
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO users (id, name, email, created_at) VALUES (?, ?, ?, ?)`, []any{u.ID, name, email, now}},
		{`INSERT INTO identities (provider, subject, user_id) VALUES (?, ?, ?)`, []any{provider, subject, u.ID}},
		{`INSERT INTO workspaces (id, name, created_at) VALUES (?, ?, ?)`, []any{ws, "Personal", now}},
		{`INSERT INTO members (workspace_id, user_id, role) VALUES (?, ?, 'owner')`, []any{ws, u.ID}},
	} {
		if _, err := tx.ExecContext(ctx, q.sql, q.args...); err != nil {
			return u, err
		}
	}
	return u, tx.Commit()
}

func (s *Store) seed(ws string) error {
	blocks, books, files := playbook.Starter()
	for _, b := range blocks {
		if _, err := s.PutBlock(ws, b, ""); err != nil {
			return err
		}
	}
	for _, p := range books {
		if _, err := s.PutPlaybook(ws, p, ""); err != nil {
			return err
		}
	}
	for name, content := range files {
		if _, err := s.PutFile(ws, name, content, ""); err != nil {
			return err
		}
	}
	_, err := s.PutInventory(ws, playbook.Inventory{Groups: []playbook.Group{}}, "")
	return err
}

// Workspaces lists the workspaces a user belongs to.
func (s *Store) Workspaces(ctx context.Context, userID string) ([]Workspace, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT w.id, w.name, m.role FROM workspaces w
		JOIN members m ON m.workspace_id = w.id WHERE m.user_id = ? ORDER BY w.created_at, w.id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Workspace{}
	for rows.Next() {
		var w Workspace
		if err := rows.Scan(&w.ID, &w.Name, &w.Role); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// Member returns the workspace as seen by the user, or ErrNotFound.
func (s *Store) Member(ctx context.Context, workspaceID, userID string) (Workspace, error) {
	var w Workspace
	err := s.db.QueryRowContext(ctx, `SELECT w.id, w.name, m.role FROM workspaces w
		JOIN members m ON m.workspace_id = w.id WHERE w.id = ? AND m.user_id = ?`, workspaceID, userID).Scan(&w.ID, &w.Name, &w.Role)
	return w, notFound(err)
}

// Kinds of session. A web cookie can't be used as a desktop token or the reverse.
const (
	Web     = "web"
	Desktop = "desktop"
)

// NewSession returns a token. Only its hash is stored.
func (s *Store) NewSession(ctx context.Context, userID, kind string, ttl time.Duration) (string, error) {
	token := rand.Text() + rand.Text()
	now := time.Now()
	if _, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= ?`, now.Unix()); err != nil {
		return "", err
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO sessions (token_hash, user_id, kind, created_at, expires_at) VALUES (?, ?, ?, ?, ?)`,
		hashToken(token), userID, kind, now.Unix(), now.Add(ttl).Unix())
	return token, err
}

// SessionUser returns the user a live token belongs to.
func (s *Store) SessionUser(ctx context.Context, token, kind string) (User, error) {
	var u User
	err := s.db.QueryRowContext(ctx, `SELECT u.id, u.name, u.email FROM users u JOIN sessions s ON s.user_id = u.id
		WHERE s.token_hash = ? AND s.kind = ? AND s.expires_at > ?`, hashToken(token), kind, time.Now().Unix()).Scan(&u.ID, &u.Name, &u.Email)
	return u, notFound(err)
}

// EndSession revokes a token.
func (s *Store) EndSession(ctx context.Context, token string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, hashToken(token))
	return err
}

// HostResult is how a run went on one machine. It never includes task output.
type HostResult struct {
	Name        string `json:"name"`
	Status      string `json:"status"` // ok, failed or unreachable
	OK          int    `json:"ok"`
	Changed     int    `json:"changed"`
	Failed      int    `json:"failed"`
	Unreachable int    `json:"unreachable"`
}

// Run is a summary of a finished desktop run.
type Run struct {
	ID           string       `json:"id"`
	PlaybookID   string       `json:"playbookId"`
	PlaybookName string       `json:"playbookName"`
	Hash         string       `json:"hash"`
	Mode         string       `json:"mode"` // preview or run
	User         string       `json:"user"`
	StartedAt    time.Time    `json:"startedAt"`
	FinishedAt   time.Time    `json:"finishedAt"`
	Hosts        []HostResult `json:"hosts"`
}

// AddRun saves a summary. The caller chooses the ID, so a retried upload is harmless.
func (s *Store) AddRun(ctx context.Context, workspaceID, userID string, r Run) error {
	hosts, err := json.Marshal(r.Hosts)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO runs (id, workspace_id, user_id, playbook_id, playbook_name, hash, mode, started_at, finished_at, hosts)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT DO NOTHING`,
		r.ID, workspaceID, userID, r.PlaybookID, r.PlaybookName, r.Hash, r.Mode, r.StartedAt.UnixMilli(), r.FinishedAt.UnixMilli(), string(hosts))
	return err
}

// Runs lists the latest runs, newest first.
func (s *Store) Runs(ctx context.Context, workspaceID string) ([]Run, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT r.id, r.playbook_id, r.playbook_name, r.hash, r.mode, u.name, r.started_at, r.finished_at, r.hosts
		FROM runs r JOIN users u ON u.id = r.user_id WHERE r.workspace_id = ? ORDER BY r.started_at DESC LIMIT 100`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Run{}
	for rows.Next() {
		var r Run
		var start, end int64
		var hosts string
		if err := rows.Scan(&r.ID, &r.PlaybookID, &r.PlaybookName, &r.Hash, &r.Mode, &r.User, &start, &end, &hosts); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(hosts), &r.Hosts); err != nil {
			return nil, err
		}
		r.StartedAt, r.FinishedAt = time.UnixMilli(start).UTC(), time.UnixMilli(end).UTC()
		out = append(out, r)
	}
	return out, rows.Err()
}

func newID() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func hashToken(t string) string {
	h := sha256.Sum256([]byte(t))
	return hex.EncodeToString(h[:])
}

func notFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}
