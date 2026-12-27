package playbook

import (
	"bytes"
	"fmt"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/Echnachton/heimwright/internal/catalog"
)

// Workspace is everything a playbook can refer to.
type Workspace struct {
	Blocks    map[string]Block
	Inventory Inventory
	Files     map[string]string // path to content
}

// Compiler generates Ansible YAML using a catalog of actions.
type Compiler struct{ Catalog *catalog.Catalog }

// CompiledBlock is a block on its own, as shown in the block editor.
type CompiledBlock struct {
	Tasks    string    `json:"tasks"`
	Vars     []string  `json:"vars"`
	Problems []Problem `json:"problems"`

	nodes []*yaml.Node
	files map[string]string
}

// Block compiles a single block. files are the workspace's files, which are
// searched for variables when a template uses them.
func (c Compiler) Block(b Block, files map[string]string) CompiledBlock {
	out := CompiledBlock{Problems: []Problem{}, files: map[string]string{}}
	fail := func(field, format string, args ...any) {
		out.Problems = append(out.Problems, Problem{Field: field, Message: fmt.Sprintf(format, args...)})
	}
	if strings.TrimSpace(b.Name) == "" {
		fail("name", "Give the block a name.")
	}

	scan := []string{}
	if b.Raw {
		out.Tasks = b.Tasks
		nodes, err := parseTasks(b.Tasks)
		if err != nil {
			fail("tasks", "%s", err)
		}
		out.nodes = nodes
		// Hand-written tasks may use any file, so ship them all.
		for name := range files {
			out.files["templates/"+name] = name
			out.files["files/"+name] = name
		}
	} else {
		if len(b.Actions) == 0 {
			fail("actions", "Add at least one action.")
		}
		for i, s := range b.Actions {
			out.nodes = append(out.nodes, c.task(i, s, files, &out, &scan, fail))
		}
		out.Tasks = encode(list(out.nodes...))
	}

	out.Vars = FindVars(append([]string{out.Tasks}, scan...)...)
	for _, key := range out.Vars {
		if in, ok := b.Inputs[key]; ok && !in.Type.valid() {
			fail(key, "%q has an unknown type.", key)
		}
	}
	return out
}

func (c Compiler) task(i int, s ActionStep, files map[string]string, out *CompiledBlock, scan *[]string, fail func(string, string, ...any)) *yaml.Node {
	at := func(key string) string { return fmt.Sprintf("actions.%d.%s", i, key) }
	action, ok := c.Catalog.Get(s.Action)
	if !ok {
		fail(at("action"), "Unknown action %q.", s.Action)
		return mapping()
	}
	args := mapping()
	for _, key := range slices.Sorted(maps.Keys(action.Fixed)) {
		put(args, key, scalar(action.Fixed[key]))
	}
	for _, f := range action.Fields {
		p := s.Params[f.Key]
		switch {
		case p.Ask != "" && len(f.Choices) == 0 && f.File == "":
			if !varName.MatchString(p.Ask) {
				fail(at(f.Key), "%q is not a valid variable name.", p.Ask)
			}
			put(args, f.Key, scalar("{{ "+p.Ask+" }}"))
		case len(f.Choices) > 0:
			choice := f.Choices[0]
			if p.Value != "" {
				j := slices.IndexFunc(f.Choices, func(ch catalog.Choice) bool { return fmt.Sprint(ch.Value) == p.Value })
				if j < 0 {
					fail(at(f.Key), "%q is not an option for %q.", p.Value, f.Label)
				} else {
					choice = f.Choices[j]
				}
			}
			put(args, f.Key, scalar(choice.Value))
		default:
			if strings.TrimSpace(p.Value) == "" {
				if f.File != "" {
					fail(at(f.Key), "Fill in %q.", f.Label)
				} else {
					fail(at(f.Key), "Fill in %q or tick \"Ask when run\".", f.Label)
				}
			} else if f.File != "" {
				content, exists := files[p.Value]
				if !exists {
					fail(at(f.Key), "There is no file called %q.", p.Value)
				} else {
					out.files[path.Join(f.File, p.Value)] = p.Value
					if f.File == "templates" {
						*scan = append(*scan, content)
					}
				}
			}
			put(args, f.Key, scalar(p.Value))
		}
	}
	title := s.Title
	if strings.TrimSpace(title) == "" {
		title = action.Label
	}
	task := mapping()
	put(task, "name", scalar(title))
	put(task, action.Module, args)
	return task
}

// Playbook compiles a whole playbook against its workspace.
func (c Compiler) Playbook(p Playbook, ws Workspace) Result {
	res := Result{Settings: []Setting{}, Secrets: []string{}, Hosts: []string{}, Problems: []Problem{}, Files: map[string]string{}}
	fail := func(step, field, format string, args ...any) {
		res.Problems = append(res.Problems, Problem{step, field, fmt.Sprintf(format, args...)})
	}
	if strings.TrimSpace(p.Name) == "" {
		fail("", "name", "Give the playbook a name.")
	}
	if len(p.Steps) == 0 {
		fail("", "steps", "Add at least one step.")
	}

	tasks := list()
	inputs := map[string]Input{}
	addSetting := func(key string, in Input) {
		inputs[key] = in
		value, set := p.Values[key]
		if !set {
			value = in.Default
		}
		s := Setting{Key: key, Label: in.Label, Type: in.Type}
		if in.Type == Secret {
			res.Secrets = append(res.Secrets, key)
		} else {
			s.Value, s.Problem = value, in.Type.check(value)
		}
		if s.Problem != "" {
			fail("", key, "%s: %s", in.Label, s.Problem)
		}
		res.Settings = append(res.Settings, s)
	}

	for _, step := range p.Steps {
		block, ok := ws.Blocks[step.Block]
		if !ok {
			fail(step.ID, "", "This step uses a block that no longer exists.")
			continue
		}
		cb := c.Block(block, ws.Files)
		for _, pr := range cb.Problems {
			fail(step.ID, pr.Field, "%s: %s", block.Name, pr.Message)
		}
		maps.Copy(res.Files, cb.files)

		overrides := mapping()
		for _, key := range cb.Vars {
			in := block.input(key)
			if value, ok := step.Overrides[key]; ok && in.Type != Secret {
				if msg := in.Type.check(value); msg != "" {
					fail(step.ID, key, "%s: %s", in.Label, msg)
				}
				put(overrides, key, in.Type.node(value))
				continue
			}
			if prev, seen := inputs[key]; !seen {
				addSetting(key, in)
			} else if prev.Type != in.Type {
				fail(step.ID, key, "%q is a %s in one block and a %s in another. Rename one of them.", key, prev.Type, in.Type)
			}
		}
		if len(overrides.Content) == 0 {
			tasks.Content = append(tasks.Content, cb.nodes...)
			continue
		}
		wrapped := mapping()
		put(wrapped, "name", scalar(block.Name))
		put(wrapped, "vars", overrides)
		put(wrapped, "block", list(cb.nodes...))
		tasks.Content = append(tasks.Content, wrapped)
	}

	res.Hosts = c.targets(p, ws.Inventory, fail)

	vars := mapping()
	for _, s := range res.Settings {
		if s.Type == Secret {
			put(vars, s.Key, scalar("{{ vault_"+s.Key+" }}"))
		} else {
			put(vars, s.Key, s.Type.node(s.Value))
		}
	}
	play := mapping()
	put(play, "name", scalar(p.Name))
	if len(p.Targets) == 0 {
		put(play, "hosts", list())
	} else {
		put(play, "hosts", scalar(strings.Join(p.Targets, ":")))
	}
	put(play, "become", scalar(true))
	if len(vars.Content) > 0 {
		put(play, "vars", vars)
	}
	put(play, "tasks", tasks)
	res.YAML = encode(list(play))
	return res
}

func (c Compiler) targets(p Playbook, inv Inventory, fail func(string, string, string, ...any)) []string {
	hosts := []string{}
	if len(p.Targets) == 0 {
		fail("", "targets", "Choose at least one host group.")
		return hosts
	}
	for _, name := range p.Targets {
		i := slices.IndexFunc(inv.Groups, func(g Group) bool { return g.Name == name })
		if i < 0 {
			fail("", "targets", "There is no host group called %q.", name)
			continue
		}
		for _, h := range inv.Groups[i].Hosts {
			if !slices.Contains(hosts, h.Name) {
				hosts = append(hosts, h.Name)
			}
		}
	}
	if len(hosts) == 0 {
		fail("", "targets", "The chosen host groups have no machines.")
	}
	return hosts
}

// input returns the block's description of a variable, or a plain default.
func (b Block) input(key string) Input {
	in := b.Inputs[key]
	if in.Label == "" {
		in.Label = strings.ReplaceAll(key, "_", " ")
	}
	if in.Type == "" {
		in.Type = Text
	}
	return in
}

func (t InputType) valid() bool {
	return slices.Contains([]InputType{"", Text, Number, Port, Boolean, Secret}, t)
}

// check returns what is wrong with a value, or "".
func (t InputType) check(v string) string {
	if v == "" {
		return "This is required."
	}
	switch t {
	case Number:
		if _, err := strconv.Atoi(v); err != nil {
			return "Enter a whole number."
		}
	case Port:
		if n, err := strconv.Atoi(v); err != nil || n < 1 || n > 65535 {
			return "Enter a port from 1 to 65535."
		}
	case Boolean:
		if v != "true" && v != "false" {
			return "Choose yes or no."
		}
	}
	return ""
}

// node writes a value typed on the Configure screen. Such values are data, so
// Jinja in them is marked !unsafe and Ansible leaves it alone.
func (t InputType) node(v string) *yaml.Node {
	if t.check(v) == "" {
		switch t {
		case Number, Port:
			n, _ := strconv.Atoi(v)
			return scalar(n)
		case Boolean:
			return scalar(v == "true")
		}
	}
	n := scalar(v)
	if strings.Contains(v, "{{") || strings.Contains(v, "{%") || strings.Contains(v, "{#") {
		n.Tag, n.Style = "!unsafe", yaml.DoubleQuotedStyle|yaml.TaggedStyle
	}
	return n
}

func parseTasks(text string) ([]*yaml.Node, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
		return nil, fmt.Errorf("This is not valid YAML: %s", strings.TrimPrefix(err.Error(), "yaml: "))
	}
	if len(doc.Content) == 0 {
		return nil, fmt.Errorf("Add at least one task.")
	}
	root := doc.Content[0]
	if root.Kind != yaml.SequenceNode {
		return nil, fmt.Errorf("Tasks must be a list, so start each one with \"- \".")
	}
	for _, t := range root.Content {
		if t.Kind != yaml.MappingNode {
			return nil, fmt.Errorf("Line %d is not a task.", t.Line)
		}
		for i := 0; i < len(t.Content); i += 2 {
			if k := t.Content[i]; k.Value == "hosts" {
				return nil, fmt.Errorf("Line %d looks like a whole playbook. Paste only its tasks.", k.Line)
			}
		}
	}
	return root.Content, nil
}

func scalar(v any) *yaml.Node {
	n := &yaml.Node{}
	if err := n.Encode(v); err != nil {
		panic(err) // only called with plain scalars
	}
	return n
}

func mapping() *yaml.Node { return &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"} }

func list(items ...*yaml.Node) *yaml.Node {
	n := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Content: items}
	if len(items) == 0 {
		n.Style = yaml.FlowStyle
	}
	return n
}

func put(m *yaml.Node, key string, v *yaml.Node) {
	m.Content = append(m.Content, scalar(key), v)
}

func encode(n *yaml.Node) string {
	if n.Kind == yaml.SequenceNode && len(n.Content) > 0 {
		n.Style = 0
	}
	fixStyles(n)
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(n); err != nil {
		panic(err) // the tree is built above from valid nodes
	}
	enc.Close()
	return buf.String()
}

// fixStyles clears the flow style left on lists that were empty when created.
func fixStyles(n *yaml.Node) {
	if n.Kind == yaml.MappingNode {
		for _, c := range n.Content {
			if c.Kind == yaml.SequenceNode && len(c.Content) > 0 && c.Line == 0 {
				c.Style = 0
			}
		}
	}
	for _, c := range n.Content {
		fixStyles(c)
	}
}
