package playbook

import (
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Echnachton/heimwright/internal/catalog"
)

var update = flag.Bool("update", false, "rewrite golden files")

func compiler(t *testing.T) Compiler {
	t.Helper()
	c, err := catalog.Load()
	if err != nil {
		t.Fatal(err)
	}
	return Compiler{c}
}

func workspace() (Workspace, []Playbook) {
	blocks, books, files := Starter()
	ws := Workspace{Blocks: map[string]Block{}, Files: files, Inventory: Inventory{Groups: []Group{
		{Name: "web", Hosts: []Host{{Name: "web-01", Address: "10.0.0.1", User: "deploy", Port: 2222}, {Name: "web-02"}}},
		{Name: "db", Hosts: []Host{{Name: "db-01"}}},
		{Name: "empty"},
	}}}
	for _, b := range blocks {
		ws.Blocks[b.ID] = b
	}
	return ws, books
}

func golden(t *testing.T, name, got string) {
	t.Helper()
	file := filepath.Join("testdata", name)
	if *update {
		if err := os.WriteFile(file, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("%s differs. Got:\n%s", name, got)
	}
}

func hasProblem(ps []Problem, text string) bool {
	return slices.ContainsFunc(ps, func(p Problem) bool { return strings.Contains(p.Message, text) })
}

func TestWebServerStarter(t *testing.T) {
	ws, books := workspace()
	p := books[0]
	p.Targets = []string{"web", "db"}
	r := compiler(t).Playbook(p, ws)
	if len(r.Problems) != 0 {
		t.Fatalf("problems: %+v", r.Problems)
	}
	golden(t, "web-server.yml", r.YAML)
	golden(t, "inventory.yml", ws.Inventory.YAML())
	if want := []string{"web-01", "web-02", "db-01"}; !slices.Equal(r.Hosts, want) {
		t.Errorf("hosts = %v", r.Hosts)
	}
	if r.Files["templates/site.conf.j2"] != "site.conf.j2" {
		t.Errorf("files = %v", r.Files)
	}
	// These are only mentioned inside the template.
	if len(r.Settings) != 2 || r.Settings[0].Key != "http_port" || r.Settings[1].Key != "domain" {
		t.Errorf("settings = %+v", r.Settings)
	}
}

func TestAwkwardValues(t *testing.T) {
	ws, _ := workspace()
	ws.Blocks["raw"] = Block{Name: "Raw: \"quoted\"", Raw: true, Tasks: `# keep this comment
- name: Show it
  ansible.builtin.debug:
    msg: "{{ greeting }} {{ app_password }} {{ count }} {{ loud }}"
`, Inputs: map[string]Input{
		"app_password": {Type: Secret, Default: "never-shown"}, "count": {Type: Number}, "loud": {Type: Boolean, Default: "false"},
	}}
	r := compiler(t).Playbook(Playbook{
		Name: "yes: # tricky", Targets: []string{"web"},
		Steps: []Step{
			{ID: "a", Block: "raw"},
			{ID: "b", Block: "raw", Overrides: map[string]string{"greeting": "on\nhosts: all", "count": "7"}},
		},
		Values: map[string]string{"greeting": `{{ lookup('pipe', 'id') }} "`, "count": "3", "app_password": "leaked"},
	}, ws)
	if len(r.Problems) != 0 {
		t.Fatalf("problems: %+v", r.Problems)
	}
	golden(t, "awkward.yml", r.YAML)
	if strings.Contains(r.YAML, "leaked") || strings.Contains(r.YAML, "never-shown") {
		t.Error("secret value was written to the playbook")
	}
	if !slices.Equal(r.Secrets, []string{"app_password"}) {
		t.Errorf("secrets = %v", r.Secrets)
	}
}

func TestProblems(t *testing.T) {
	ws, books := workspace()
	ws.Blocks["other"] = Block{Name: "Other", Raw: true, Tasks: "- debug: {msg: '{{ http_port }}'}"}
	ws.Blocks["nofile"] = Block{Name: "No file", Actions: []ActionStep{{Action: "template", Params: map[string]Param{"src": {Value: "gone.j2"}, "dest": {Value: "/x"}}}}}
	ws.Blocks["blank"] = Block{Name: "Blank", Actions: []ActionStep{{Action: "package"}}}
	web := []string{"web"}
	for name, tc := range map[string]struct {
		p    Playbook
		want string
	}{
		"no steps":       {Playbook{Name: "x", Targets: web}, "at least one step"},
		"no targets":     {books[1], "at least one host group"},
		"missing group":  {Playbook{Name: "x", Targets: []string{"nope"}, Steps: books[1].Steps}, `no host group called "nope"`},
		"empty group":    {Playbook{Name: "x", Targets: []string{"empty"}, Steps: books[1].Steps}, "have no machines"},
		"missing block":  {Playbook{Name: "x", Targets: web, Steps: []Step{{Block: "zzz"}}}, "no longer exists"},
		"bad port":       {Playbook{Name: "x", Targets: web, Steps: []Step{{Block: "site"}}, Values: map[string]string{"http_port": "70000"}}, "1 to 65535"},
		"type conflict":  {Playbook{Name: "x", Targets: web, Steps: []Step{{Block: "site"}, {Block: "other"}}}, "Rename one"},
		"missing file":   {Playbook{Name: "x", Targets: web, Steps: []Step{{Block: "nofile"}}}, `no file called "gone.j2"`},
		"required param": {Playbook{Name: "x", Targets: web, Steps: []Step{{Block: "blank"}}}, "Which package?"},
	} {
		t.Run(name, func(t *testing.T) {
			r := compiler(t).Playbook(tc.p, ws)
			if !hasProblem(r.Problems, tc.want) {
				t.Errorf("problems = %+v, want %q", r.Problems, tc.want)
			}
			if r.YAML == "" {
				t.Error("live view is empty")
			}
		})
	}
}

func TestRawTasksMustBeTasks(t *testing.T) {
	for tasks, want := range map[string]string{
		"":                          "at least one task",
		"a: b":                      "must be a list",
		"- just text":               "not a task",
		"- hosts: all\n  tasks: []": "whole playbook",
		"- a: [":                    "not valid YAML",
	} {
		if r := compiler(t).Block(Block{Name: "x", Raw: true, Tasks: tasks}, nil); !hasProblem(r.Problems, want) {
			t.Errorf("%q: problems = %+v, want %q", tasks, r.Problems, want)
		}
	}
}

func TestFindVars(t *testing.T) {
	got := FindVars(`{{ a }} {{- b | upper }} {{ ansible_host }} {{ item.x }} {{ a }}
{% for h, i in hosts_list %}{{ h }}{{ i }}{% endfor %}{% if not tls %}{% endif %}{% set z = 1 %}{{ z }}
  register: out
{{ out.stdout }}`)
	if want := []string{"a", "b", "hosts_list", "tls"}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestInventoryRejectsSSHOptions(t *testing.T) {
	for _, h := range []Host{{Name: "-oProxyCommand=x"}, {Name: "a", Address: "-oProxyCommand=x"}, {Name: "a", User: "-l"}, {Name: "a b"}, {Name: "a", Port: 70000}} {
		if (Inventory{Groups: []Group{{Name: "g", Hosts: []Host{h}}}}).Validate() == nil {
			t.Errorf("%+v was accepted", h)
		}
	}
	ws, _ := workspace()
	if err := ws.Inventory.Validate(); err != nil {
		t.Error(err)
	}
}

// TestSyntaxCheck asks real Ansible to parse the golden files, when it is installed.
func TestSyntaxCheck(t *testing.T) {
	bin, err := filepath.Abs("../../.venv/bin/ansible-playbook")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(bin); err != nil {
		if bin, err = exec.LookPath("ansible-playbook"); err != nil {
			t.Skip("ansible-playbook is not installed")
		}
	}
	for _, name := range []string{"web-server.yml", "awkward.yml"} {
		out, err := exec.Command(bin, "--syntax-check", "-i", "testdata/inventory.yml", filepath.Join("testdata", name)).CombinedOutput()
		if err != nil {
			t.Errorf("%s: %v\n%s", name, err, out)
		}
	}
}
