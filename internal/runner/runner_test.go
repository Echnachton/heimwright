package runner

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Echnachton/heimwright/internal/bundle"
	"github.com/Echnachton/heimwright/internal/playbook"
)

func ansible(t *testing.T) string {
	t.Helper()
	if p, err := filepath.Abs("../../.venv/bin/ansible-playbook"); err == nil {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	p, err := Find()
	if err != nil {
		t.Skip(err)
	}
	return p
}

func local(tasks string) bundle.Bundle {
	return bundle.Bundle{Files: map[string][]byte{
		bundle.InventoryName: []byte("all: {hosts: {here: {ansible_connection: local}, gone: {ansible_host: 127.0.0.1, ansible_port: 1}}}"),
		bundle.PlaybookName:  []byte("- hosts: all\n  gather_facts: false\n  tasks:\n" + tasks),
	}}
}

func TestVaultMatchesAnsible(t *testing.T) {
	t.Parallel()
	bin := filepath.Join(filepath.Dir(ansible(t)), "ansible-vault")
	dir := t.TempDir()
	write := func(name string, data []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	secret := []byte("vault_x: sixteen bytes!\n")
	enc, err := EncryptVault(secret, "pässword")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecryptVault(enc, "wrong"); !errors.Is(err, ErrVault) {
		t.Errorf("wrong password: %v", err)
	}
	pw := write("pw", []byte("pässword"))
	out, err := exec.Command(bin, "view", "--vault-password-file", pw, write("ours", enc)).Output()
	if err != nil || strings.TrimSpace(string(out)) != strings.TrimSpace(string(secret)) {
		t.Errorf("ansible-vault read %q, %v", out, err)
	}
	theirs := write("theirs", secret)
	if out, err := exec.Command(bin, "encrypt", "--vault-password-file", pw, theirs).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	data, _ := os.ReadFile(theirs)
	if got, err := DecryptVault(data, "pässword"); err != nil || string(got) != string(secret) {
		t.Errorf("we read %q, %v", got, err)
	}
}

func TestRunReportsEachHostAndHidesSecrets(t *testing.T) {
	t.Parallel()
	bin := ansible(t)
	const hostile = `p{{ 1 + 1 }}"w`
	vault, err := EncryptVault(playbook.SecretVars(map[string]string{"token": hostile}), "vault-pw")
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "out")
	b := local(`
    - name: Write it
      ansible.builtin.copy: {content: "{{ vault_token }}", dest: "` + marker + `", mode: "0600"}
      no_log: true
    - name: Look at processes
      ansible.builtin.shell: cat /proc/[0-9]*/cmdline /proc/[0-9]*/environ 2>/dev/null | tr '\0' '\n' | grep -c -e vault-p[w] -e sudo-p[w]
      register: seen
      failed_when: seen.stdout != "0"
      check_mode: false
`)
	var events []Event
	o := Options{Ansible: bin, Bundle: b, Vault: vault, VaultPassword: "vault-pw", SudoPassword: "sudo-pw", Preview: true}
	run := func() map[string]string {
		events = nil
		hosts, err := Run(t.Context(), o, func(e Event) { events = append(events, e) })
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, h := range hosts {
			out[h.Name] = h.Status
		}
		return out
	}

	if got := run(); got["here"] != "ok" || got["gone"] != "unreachable" {
		t.Fatalf("preview = %v, %+v", got, events)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("preview changed something")
	}
	o.Preview, o.Limit = false, []string{"here"}
	if got := run(); got["here"] != "ok" || len(got) != 1 {
		t.Fatalf("run = %v, %+v", got, events)
	}
	if data, _ := os.ReadFile(marker); string(data) != hostile {
		t.Errorf("secret arrived as %q", data)
	}
	if slices.ContainsFunc(events, func(e Event) bool { return strings.Contains(e.Message, "1 + 1") }) {
		t.Error("secret was reported")
	}
}

func TestBrokenPlaybookExplainsItself(t *testing.T) {
	t.Parallel()
	_, err := Run(t.Context(), Options{Ansible: ansible(t), Bundle: local("    - no_such_module: {}\n")}, func(Event) {})
	if err == nil || !strings.Contains(err.Error(), "no_such_module") {
		t.Errorf("err = %v", err)
	}
}

func TestCancelStopsTheRun(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	start := time.Now()
	_, err := Run(ctx, Options{Ansible: ansible(t), Limit: []string{"here"}, Bundle: local("    - ansible.builtin.command: sleep 60\n")}, func(e Event) {
		time.AfterFunc(300*time.Millisecond, cancel)
	})
	if !errors.Is(err, context.Canceled) || time.Since(start) > 20*time.Second {
		t.Errorf("err = %v after %s", err, time.Since(start))
	}
}
