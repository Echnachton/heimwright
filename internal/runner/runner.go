// Package runner runs an unpacked bundle with the local ansible-playbook.
package runner

import (
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/Echnachton/heimwright/internal/bundle"
	"github.com/Echnachton/heimwright/internal/store"
)

//go:embed callback/heimwright.py
var callback []byte

// ErrNoAnsible means ansible-playbook isn't installed.
var ErrNoAnsible = errors.New("Ansible isn't installed on this computer, or it isn't on your PATH")

// Find locates ansible-playbook. Desktop apps often start with a short PATH,
// so the usual per-user folders are searched too.
func Find() (string, error) {
	if p, err := exec.LookPath("ansible-playbook"); err == nil {
		return filepath.Abs(p)
	}
	home, _ := os.UserHomeDir()
	for _, dir := range []string{filepath.Join(home, ".local/bin"), "/opt/homebrew/bin", "/usr/local/bin"} {
		if p, err := exec.LookPath(filepath.Join(dir, "ansible-playbook")); err == nil {
			return p, nil
		}
	}
	return "", ErrNoAnsible
}

// Event is one line of progress. Messages stay on this computer.
type Event struct {
	Event   string `json:"event"` // task, host or diff
	Task    string `json:"task"`
	Host    string `json:"host"`
	Status  string `json:"status"`
	Message string `json:"message"`
}

// Options describe one run.
type Options struct {
	Ansible string // path to ansible-playbook
	Bundle  bundle.Bundle
	Preview bool     // change nothing, and report what would change
	Limit   []string // only these machines; empty means all

	SudoPassword  string
	Vault         []byte // encrypted secrets, may be empty
	VaultPassword string
}

// Run runs the bundle and reports how each machine ended. Machines that fail
// are part of the result; an error means the run itself couldn't be completed.
func Run(ctx context.Context, o Options, report func(Event)) ([]store.HostResult, error) {
	dir, err := os.MkdirTemp("", "hw-") // short, as it holds sockets
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	work, plugins := filepath.Join(dir, "work"), filepath.Join(dir, "plugins")
	for _, d := range []string{work, plugins} {
		if err := os.Mkdir(d, 0o700); err != nil {
			return nil, err
		}
	}
	if err := o.Bundle.Extract(work); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(plugins, "heimwright.py"), callback, 0o600); err != nil {
		return nil, err
	}

	// An empty config, so that neither the user's nor the system's applies.
	config := filepath.Join(plugins, "ansible.cfg")
	if err := os.WriteFile(config, []byte("[defaults]\n"), 0o600); err != nil {
		return nil, err
	}

	args := []string{"-i", bundle.InventoryName, "--diff"}
	if o.Preview {
		args = append(args, "--check")
	}
	if len(o.Limit) > 0 {
		args = append(args, "--limit", strings.Join(o.Limit, ","))
	}

	cmd := exec.CommandContext(ctx, o.Ansible)
	var stops []func()
	defer func() {
		for _, stop := range stops {
			stop()
		}
	}()
	// Passwords go through named pipes: never arguments, environment or disk.
	secret := func(flag, name, value string) error {
		path := filepath.Join(dir, name)
		stop, err := servePipe(path, value)
		if err != nil {
			return err
		}
		stops = append(stops, stop)
		args = append(args, flag, path)
		return nil
	}
	if o.SudoPassword != "" {
		if err := secret("--become-password-file", "sudo", o.SudoPassword); err != nil {
			return nil, err
		}
	}
	if len(o.Vault) > 0 {
		vault := filepath.Join(dir, "vault.yml")
		if err := os.WriteFile(vault, o.Vault, 0o600); err != nil {
			return nil, err
		}
		if err := secret("--vault-password-file", "vault", o.VaultPassword); err != nil {
			return nil, err
		}
		args = append(args, "--extra-vars", "@"+vault)
	}
	cmd.Args = append(append(cmd.Args, args...), bundle.PlaybookName)
	cmd.Dir = work
	cmd.Env = environment(plugins, config, filepath.Join(dir, "ssh"))
	// Its own session: ssh then has no terminal to prompt on, so it fails with
	// a message, and stopping a run reaches every child.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
	cmd.WaitDelay = 5 * time.Second
	stderr := &tail{max: 8 << 10}
	cmd.Stderr = stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}

	var stats map[string]map[string]int
	extra := &tail{max: 8 << 10}
	lines := bufio.NewScanner(stdout)
	lines.Buffer(nil, 4<<20)
	for lines.Scan() {
		var e struct {
			Event
			Hosts map[string]map[string]int `json:"hosts"`
		}
		if json.Unmarshal(lines.Bytes(), &e) != nil || e.Event.Event == "" {
			fmt.Fprintf(extra, "%s\n", lines.Bytes())
		} else if e.Event.Event == "stats" {
			stats = e.Hosts
		} else {
			report(e.Event)
		}
	}
	readErr := lines.Err()
	if readErr != nil {
		io.Copy(io.Discard, stdout) // let it finish instead of blocking
	}
	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if readErr != nil {
		return nil, readErr
	}
	if stats == nil {
		return nil, fmt.Errorf("Ansible stopped before running anything (%v):\n%s", waitErr, strings.TrimSpace(extra.String()+stderr.String()))
	}

	out := []store.HostResult{}
	for _, name := range slices.Sorted(maps.Keys(stats)) {
		s := stats[name]
		h := store.HostResult{Name: name, Status: "ok", OK: s["ok"], Changed: s["changed"], Failed: s["failures"], Unreachable: s["unreachable"]}
		if h.Failed > 0 {
			h.Status = "failed"
		}
		if h.Unreachable > 0 {
			h.Status = "unreachable"
		}
		out = append(out, h)
	}
	return out, nil
}

// servePipe creates a named pipe that gives value to the first reader. stop
// releases the pipe if nothing ever read it.
func servePipe(path, value string) (stop func(), err error) {
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		return nil, err
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		w, err := os.OpenFile(path, os.O_WRONLY, 0) // waits for a reader
		if err != nil {
			return
		}
		defer w.Close()
		io.WriteString(w, value+"\n") // a reader that has gone away needs nothing
	}()
	return func() {
		// Opening the other end without waiting frees a writer nobody came for.
		if r, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0); err == nil {
			<-done
			r.Close()
		}
	}, nil
}

// environment drops the user's ANSIBLE_ settings, so a run behaves the same everywhere.
func environment(plugins, config, sockets string) []string {
	env := slices.DeleteFunc(os.Environ(), func(s string) bool { return strings.HasPrefix(s, "ANSIBLE_") })
	return append(env,
		"ANSIBLE_CONFIG="+config,
		// Reusing an earlier run's open connection would skip the host key check.
		"ANSIBLE_SSH_CONTROL_PATH_DIR="+sockets,
		"ANSIBLE_CALLBACK_PLUGINS="+plugins,
		"ANSIBLE_STDOUT_CALLBACK=heimwright",
		"ANSIBLE_INVENTORY_ENABLED=yaml",
		"ANSIBLE_HOST_KEY_CHECKING=True",
		"ANSIBLE_RETRY_FILES_ENABLED=False",
		"ANSIBLE_NOCOLOR=1",
		"PYTHONUNBUFFERED=1",
	)
}

// tail keeps the last max bytes written to it.
type tail struct {
	bytes.Buffer
	max int
}

func (t *tail) Write(p []byte) (int, error) {
	n, err := t.Buffer.Write(p)
	if over := t.Len() - t.max; over > 0 {
		t.Next(over)
	}
	return n, err
}
