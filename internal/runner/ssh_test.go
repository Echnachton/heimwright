package runner

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Echnachton/heimwright/internal/bundle"
	"github.com/Echnachton/heimwright/internal/catalog"
	"github.com/Echnachton/heimwright/internal/playbook"
)

// TestStarterOverSSH runs the web server starter against the machine from
// dev/testhost. Set HEIMWRIGHT_TEST_KEY to its private key to enable it.
func TestStarterOverSSH(t *testing.T) {
	t.Parallel()
	key := os.Getenv("HEIMWRIGHT_TEST_KEY")
	if key == "" {
		t.Skip("HEIMWRIGHT_TEST_KEY is not set")
	}
	cat, err := catalog.Load()
	if err != nil {
		t.Fatal(err)
	}
	blocks, books, files := playbook.Starter()
	ws := playbook.Workspace{Blocks: map[string]playbook.Block{}, Files: files, Inventory: playbook.Inventory{Groups: []playbook.Group{
		{Name: "web", Hosts: []playbook.Host{{Name: "web-01", Address: "127.0.0.1", User: "deploy", Port: 2222}}}}}}
	for _, b := range blocks {
		ws.Blocks[b.ID] = b
	}
	p := books[0]
	p.Targets, p.Values = []string{"web"}, map[string]string{"http_port": "8081"}
	res := playbook.Compiler{Catalog: cat}.Playbook(p, ws)
	if len(res.Problems) > 0 {
		t.Fatal(res.Problems)
	}
	known := t.TempDir() + "/known_hosts"
	inventory := func(options string) []byte {
		return []byte(strings.Replace(ws.Inventory.YAML(), "ansible_port: 2222",
			"ansible_port: 2222\n          ansible_ssh_private_key_file: "+key+"\n          ansible_ssh_common_args: -o UserKnownHostsFile="+known+options, 1))
	}
	o := Options{Ansible: ansible(t), SudoPassword: "sudo-pw", Preview: true, Bundle: bundle.Bundle{Files: map[string][]byte{
		bundle.PlaybookName: []byte(res.YAML), bundle.InventoryName: inventory(""), "templates/site.conf.j2": []byte(files["site.conf.j2"])}}}
	run := func() (string, string) {
		var log strings.Builder
		start, last := time.Now(), time.Now()
		hosts, err := Run(t.Context(), o, func(e Event) {
			last = time.Now()
			if e.Event != "task" {
				log.WriteString(e.Event + " " + e.Task + ": " + e.Status + " " + e.Message + "\n")
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("took %s, of which %s after the last event", time.Since(start).Round(time.Millisecond), time.Since(last).Round(time.Millisecond))
		if time.Since(last) > 10*time.Second {
			t.Error("the run ended long after its last event")
		}
		return hosts[0].Status, log.String()
	}

	if status, log := run(); status != "unreachable" || !strings.Contains(log, "Host key verification failed") {
		t.Fatalf("unknown host: %s\n%s", status, log)
	}
	o.Bundle.Files[bundle.InventoryName] = inventory(" -o StrictHostKeyChecking=accept-new")
	status, log := run()
	t.Logf("preview: %s\n%s", status, log)
	o.Preview = false
	status, log = run()
	if status != "ok" {
		t.Fatalf("run: %s\n%s", status, log)
	}
	if !strings.Contains(log, "+    listen 8081;") && !strings.Contains(log, "changed") {
		t.Errorf("no diff or change reported:\n%s", log)
	}
	o.Preview = true
	if status, log = run(); status != "ok" || strings.Contains(log, "failed") {
		t.Errorf("second preview: %s\n%s", status, log)
	}
}
