// Package desktop is the logic behind the desktop app's window. The rules
// about approving, previewing and running live here, not in the front end.
package desktop

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/zalando/go-keyring"
	"go.yaml.in/yaml/v3"

	"github.com/Echnachton/heimwright/internal/bundle"
	"github.com/Echnachton/heimwright/internal/playbook"
	"github.com/Echnachton/heimwright/internal/runner"
	"github.com/Echnachton/heimwright/internal/store"
)

const keyringService = "heimwright"

// App is one signed-in desktop app. Its exported methods are what the window can call.
type App struct {
	dir     string
	browser func(url string) error
	emit    func(name string, data any)
	find    func() (string, error)

	mu     sync.Mutex
	client *client
	open   *opened
	cancel context.CancelFunc // set while running
	files  sync.Mutex         // guards the files in dir
}

// opened is the playbook on screen. Everything runs from this copy, so what
// was approved is exactly what runs.
type opened struct {
	workspace string
	bundle    bundle.Bundle
	hash      string
	approved  bool
	previewed bool
	failed    []string // from the last real run
}

// New creates the app. dir is its private folder, browser opens a web page,
// and emit sends progress to the window.
func New(dir string, browser func(string) error, emit func(string, any)) (*App, error) {
	for _, d := range []string{"approved", "secrets", "pending"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o700); err != nil {
			return nil, err
		}
	}
	return &App{dir: dir, browser: browser, emit: emit, find: runner.Find}, nil
}

// Status is what the window needs when it starts.
type Status struct {
	Server     string            `json:"server"`
	SignedIn   bool              `json:"signedIn"`
	User       store.User        `json:"user"`
	Workspaces []store.Workspace `json:"workspaces"`
	Problem    string            `json:"problem"` // such as Ansible not being installed
}

// Start restores the last session.
func (a *App) Start(ctx context.Context) (Status, error) {
	data, err := os.ReadFile(filepath.Join(a.dir, "server"))
	if errors.Is(err, fs.ErrNotExist) {
		return a.status(Status{}), nil
	}
	if err != nil {
		return Status{}, err
	}
	server := string(data)
	token, err := keyring.Get(keyringService, server)
	if errors.Is(err, keyring.ErrNotFound) {
		return a.status(Status{Server: server}), nil
	}
	if err != nil {
		return Status{}, keyringError(err)
	}
	return a.connect(ctx, newClient(server, token))
}

// SignIn signs in through the browser.
func (a *App) SignIn(ctx context.Context, address string) (Status, error) {
	server, err := cleanServer(address)
	if err != nil {
		return Status{}, err
	}
	token, err := newClient(server, "").signIn(ctx, a.browser)
	if err != nil {
		return Status{}, err
	}
	if err := keyring.Set(keyringService, server, token); err != nil {
		return Status{}, keyringError(err)
	}
	if err := a.write("server", []byte(server)); err != nil {
		return Status{}, err
	}
	return a.connect(ctx, newClient(server, token))
}

// SignOut ends the session here and on the server.
func (a *App) SignOut(ctx context.Context) error {
	a.mu.Lock()
	c := a.client
	if a.cancel != nil {
		a.mu.Unlock()
		return errors.New("wait for the run to finish, or stop it first")
	}
	a.client, a.open = nil, nil
	a.mu.Unlock()
	if c == nil {
		return nil
	}
	remote := c.json(ctx, "POST", "/auth/desktop/logout", nil, nil)
	if err := keyring.Delete(keyringService, c.server); err != nil && !errors.Is(err, keyring.ErrNotFound) {
		return keyringError(err)
	}
	if remote != nil {
		return fmt.Errorf("signed out here, but the server wasn't told: %w", remote)
	}
	return nil
}

func (a *App) connect(ctx context.Context, c *client) (Status, error) {
	s, err := c.session(ctx)
	if errors.Is(err, ErrSignedOut) {
		return a.status(Status{Server: c.server}), nil
	}
	if err != nil {
		return Status{}, err
	}
	a.mu.Lock()
	a.client, a.open = c, nil
	a.mu.Unlock()
	go a.upload(context.WithoutCancel(ctx), c)
	return a.status(Status{Server: c.server, SignedIn: true, User: s.User, Workspaces: s.Workspaces}), nil
}

func (a *App) status(s Status) Status {
	if s.Workspaces == nil {
		s.Workspaces = []store.Workspace{}
	}
	if _, err := a.find(); err != nil {
		s.Problem = err.Error()
	}
	return s
}

// PlaybookInfo is one row in the list of playbooks.
type PlaybookInfo struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

// Playbooks lists what a workspace offers.
func (a *App) Playbooks(ctx context.Context, workspace string) ([]PlaybookInfo, error) {
	c, err := a.signedIn()
	if err != nil {
		return nil, err
	}
	content, err := c.content(ctx, workspace)
	if err != nil {
		return nil, err
	}
	out := []PlaybookInfo{}
	for _, p := range content.Playbooks {
		out = append(out, PlaybookInfo{p.ID, p.Name, p.Description})
	}
	return out, nil
}

func (a *App) signedIn() (*client, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.client == nil {
		return nil, ErrSignedOut
	}
	return a.client, nil
}

// Opened is a downloaded playbook and what has to happen before it can run.
type Opened struct {
	Name      string        `json:"name"`
	Hash      string        `json:"hash"`
	Hosts     []string      `json:"hosts"`
	Playbook  string        `json:"playbook"`
	Approved  bool          `json:"approved"`
	FirstTime bool          `json:"firstTime"` // never approved here before
	Changes   []FileChange  `json:"changes"`   // since the last approval
	Secrets   []SecretState `json:"secrets"`
}

// SecretState says whether a secret has a value on this computer.
type SecretState struct {
	Key   string `json:"key"`
	Saved bool   `json:"saved"`
}

// Open downloads the current version of a playbook.
func (a *App) Open(ctx context.Context, workspace, id string) (Opened, error) {
	c, err := a.signedIn()
	if err != nil {
		return Opened{}, err
	}
	b, err := c.bundle(ctx, workspace, id)
	if err != nil {
		return Opened{}, err
	}
	if b.Manifest.PlaybookID != id {
		return Opened{}, errors.New("the server sent a different playbook")
	}
	o := &opened{workspace: workspace, bundle: b, hash: b.Hash()}
	last, err := a.lastApproved(c.server, o)
	if err != nil {
		return Opened{}, err
	}
	o.approved = last.Files != nil && last.Hash() == o.hash
	saved, err := a.loadSecrets(c.server, workspace)
	if err != nil {
		return Opened{}, err
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cancel != nil {
		return Opened{}, errors.New("a run is still in progress")
	}
	if a.client != c {
		return Opened{}, ErrSignedOut
	}
	a.open = o
	out := Opened{Name: b.Manifest.Name, Hash: o.hash, Hosts: b.Manifest.Hosts, Playbook: string(b.Files[bundle.PlaybookName]),
		Approved: o.approved, FirstTime: last.Files == nil, Changes: changes(last, b), Secrets: []SecretState{}}
	for _, key := range b.Manifest.Secrets {
		_, ok := saved[key]
		out.Secrets = append(out.Secrets, SecretState{key, ok})
	}
	return out, nil
}

// Approve records that the user has seen and trusts the open version. hash is
// the one they were shown.
func (a *App) Approve(hash string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.open == nil || a.open.hash != hash {
		return errors.New("this playbook has changed, so open it again")
	}
	var buf bytes.Buffer
	if err := a.open.bundle.Write(&buf); err != nil {
		return err
	}
	if err := a.write(approvedPath(a.client.server, a.open), buf.Bytes()); err != nil {
		return err
	}
	a.open.approved = true
	return nil
}

func approvedPath(server string, o *opened) string {
	return filepath.Join("approved", key(server, o.workspace, o.bundle.Manifest.PlaybookID)+".tar.gz")
}

func (a *App) lastApproved(server string, o *opened) (bundle.Bundle, error) {
	data, err := os.ReadFile(filepath.Join(a.dir, approvedPath(server, o)))
	if errors.Is(err, fs.ErrNotExist) {
		return bundle.Bundle{}, nil
	}
	if err != nil {
		return bundle.Bundle{}, err
	}
	b, err := bundle.Read(bytes.NewReader(data))
	if err != nil {
		slog.Warn("ignoring a damaged approval", "err", err) // so it must be approved again
		return bundle.Bundle{}, nil
	}
	return b, nil
}

// SaveSecrets stores values for the open playbook's secrets, encrypted, on
// this computer only.
func (a *App) SaveSecrets(values map[string]string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.open == nil {
		return errors.New("open a playbook first")
	}
	server, ws := a.client.server, a.open.workspace
	all, err := a.loadSecrets(server, ws)
	if err != nil {
		return err
	}
	for k, v := range values {
		if !slices.Contains(a.open.bundle.Manifest.Secrets, k) {
			return fmt.Errorf("this playbook has no secret called %q", k)
		}
		if v != "" {
			all[k] = v
		}
	}
	account := "vault:" + key(server, ws)
	password, err := keyring.Get(keyringService, account)
	if errors.Is(err, keyring.ErrNotFound) {
		password = rand.Text()
		err = keyring.Set(keyringService, account, password)
	}
	if err != nil {
		return keyringError(err)
	}
	enc, err := runner.EncryptVault(playbook.SecretVars(all), password)
	if err != nil {
		return err
	}
	return a.write(secretsPath(server, ws), enc)
}

func secretsPath(server, ws string) string { return filepath.Join("secrets", key(server, ws)+".yml") }

// vault returns the encrypted secrets and their password, or nothing if none are saved.
func (a *App) vault(server, ws string) ([]byte, string, error) {
	enc, err := os.ReadFile(filepath.Join(a.dir, secretsPath(server, ws)))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", err
	}
	password, err := keyring.Get(keyringService, "vault:"+key(server, ws))
	if err != nil {
		return nil, "", keyringError(err)
	}
	return enc, password, nil
}

func (a *App) loadSecrets(server, ws string) (map[string]string, error) {
	enc, password, err := a.vault(server, ws)
	if err != nil || enc == nil {
		return map[string]string{}, err
	}
	plain, err := runner.DecryptVault(enc, password)
	if err != nil {
		return nil, err
	}
	var vars map[string]string
	if err := yaml.Unmarshal(plain, &vars); err != nil {
		return nil, err
	}
	out := map[string]string{}
	for k, v := range vars {
		out[strings.TrimPrefix(k, "vault_")] = v
	}
	return out, nil
}

// Modes for Run.
const (
	Preview = "preview" // change nothing
	Real    = "run"
	Retry   = "retry" // run for real, only where the last run failed
)

// Outcome is how a run ended.
type Outcome struct {
	Hosts []store.HostResult `json:"hosts"`
	// Stopped is set when the user stopped the run.
	Stopped bool `json:"stopped"`
}

// Run previews or runs the open playbook, emitting "progress" events. hash is
// the version shown to the user.
func (a *App) Run(ctx context.Context, mode, hash, sudoPassword string) (Outcome, error) {
	ansible, err := a.find()
	if err != nil {
		return Outcome{}, err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	a.mu.Lock()
	o, c := a.open, a.client
	opts := runner.Options{Ansible: ansible, Preview: mode == Preview, SudoPassword: sudoPassword}
	switch {
	case a.cancel != nil:
		err = errors.New("a run is already in progress")
	case o == nil || o.hash != hash:
		err = errors.New("this playbook has changed, so open it again")
	case !o.approved:
		err = errors.New("review and approve this version first")
	case mode != Preview && mode != Real && mode != Retry:
		err = fmt.Errorf("unknown mode %q", mode)
	case mode != Preview && !o.previewed:
		err = errors.New("preview this version first")
	case mode == Retry && len(o.failed) == 0:
		err = errors.New("there is nothing to retry")
	}
	if err != nil {
		a.mu.Unlock()
		return Outcome{}, err
	}
	if mode == Retry {
		opts.Limit = slices.Clone(o.failed)
	}
	opts.Bundle = o.bundle
	a.cancel = cancel
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		a.cancel = nil
		a.mu.Unlock()
	}()

	if len(o.bundle.Manifest.Secrets) > 0 {
		saved, err := a.loadSecrets(c.server, o.workspace)
		if err != nil {
			return Outcome{}, err
		}
		for _, k := range o.bundle.Manifest.Secrets {
			if _, ok := saved[k]; !ok {
				return Outcome{}, fmt.Errorf("enter a value for the secret %q first", k)
			}
		}
		if opts.Vault, opts.VaultPassword, err = a.vault(c.server, o.workspace); err != nil {
			return Outcome{}, err
		}
	}

	start := time.Now()
	hosts, err := runner.Run(ctx, opts, func(e runner.Event) { a.emit("progress", e) })
	if errors.Is(err, context.Canceled) {
		return Outcome{Stopped: true, Hosts: []store.HostResult{}}, nil
	}
	if err != nil {
		return Outcome{}, err
	}

	a.mu.Lock()
	if mode == Preview {
		// Failures don't block a real run: some steps can't be previewed until
		// the ones before them have really happened.
		o.previewed = true
	} else {
		o.failed = nil
		for _, h := range hosts {
			if h.Status != "ok" {
				o.failed = append(o.failed, h.Name)
			}
		}
	}
	a.mu.Unlock()

	kind := Real
	if mode == Preview {
		kind = Preview
	}
	summary := pending{Server: c.server, Workspace: o.workspace, Run: store.Run{ID: rand.Text(), PlaybookID: o.bundle.Manifest.PlaybookID,
		PlaybookName: o.bundle.Manifest.Name, Hash: o.hash, Mode: kind, StartedAt: start.UTC(), FinishedAt: time.Now().UTC(), Hosts: hosts}}
	data, err := json.Marshal(summary)
	if err == nil {
		err = a.write(filepath.Join("pending", summary.Run.ID+".json"), data)
	}
	if err != nil {
		slog.Error("saving run summary", "err", err) // the run itself still counts
	}
	a.upload(context.WithoutCancel(ctx), c)
	return Outcome{Hosts: hosts}, nil
}

// Stop ends the current run, if there is one.
func (a *App) Stop() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cancel != nil {
		a.cancel()
	}
}

// pending is a run summary waiting to reach the server.
type pending struct {
	Server    string    `json:"server"`
	Workspace string    `json:"workspace"`
	Run       store.Run `json:"run"`
}

// upload sends waiting summaries. Those that can't be sent wait for next time.
func (a *App) upload(ctx context.Context, c *client) {
	a.files.Lock()
	defer a.files.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	names, err := filepath.Glob(filepath.Join(a.dir, "pending", "*.json"))
	if err != nil {
		return
	}
	for _, name := range names {
		data, err := os.ReadFile(name)
		if err != nil {
			continue
		}
		var p pending
		if json.Unmarshal(data, &p) != nil || p.Server != c.server {
			continue
		}
		if err := c.addRun(ctx, p.Workspace, p.Run); err != nil {
			slog.Warn("run summary not sent yet", "err", err)
			continue
		}
		if err := os.Remove(name); err != nil {
			slog.Warn("removing sent summary", "err", err)
		}
	}
}

func (a *App) write(name string, data []byte) error {
	path := filepath.Join(a.dir, name)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// key makes a file name out of values that a server controls.
func key(parts ...string) string {
	h := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(h[:16])
}

func keyringError(err error) error {
	return fmt.Errorf("couldn't use this computer's password store: %w", err)
}
