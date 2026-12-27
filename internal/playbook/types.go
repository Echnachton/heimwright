// Package playbook turns blocks, playbooks and an inventory into Ansible YAML.
// It is pure: it does no I/O and never runs Ansible.
package playbook

// InputType decides how a setting is shown, checked and written to YAML.
type InputType string

const (
	Text    InputType = "text"
	Number  InputType = "number"
	Port    InputType = "port"
	Boolean InputType = "boolean"
	Secret  InputType = "secret"
)

// Input describes one form field that a block asks for.
type Input struct {
	Label   string    `yaml:"label" json:"label"`
	Type    InputType `yaml:"type" json:"type"`
	Default string    `yaml:"default,omitempty" json:"default"`
}

// Param is one filled-in action field: either a fixed value or, when Ask is
// set, the name of the variable the person running the playbook fills in.
type Param struct {
	Value string `yaml:"value,omitempty" json:"value"`
	Ask   string `yaml:"ask,omitempty" json:"ask"`
}

// ActionStep is one catalog action inside a block.
type ActionStep struct {
	Action string           `yaml:"action" json:"action"`
	Title  string           `yaml:"title" json:"title"`
	Params map[string]Param `yaml:"params,omitempty" json:"params"`
}

// Block is a reusable set of tasks. With Raw set, Tasks is hand-written YAML
// and Actions is ignored. Otherwise the tasks are generated from Actions.
type Block struct {
	ID          string           `yaml:"id,omitempty" json:"id"`
	Name        string           `yaml:"name" json:"name"`
	Description string           `yaml:"description" json:"description"`
	Raw         bool             `yaml:"raw,omitempty" json:"raw"`
	Actions     []ActionStep     `yaml:"actions,omitempty" json:"actions"`
	Tasks       string           `yaml:"tasks,omitempty" json:"tasks"`
	Inputs      map[string]Input `yaml:"inputs,omitempty" json:"inputs"`
}

// Step is one use of a block in a playbook. A block can be used more than once.
type Step struct {
	ID    string `yaml:"id" json:"id"`
	Block string `yaml:"block" json:"block"`
	// Overrides are settings for this step only, in place of the shared values.
	Overrides map[string]string `yaml:"overrides,omitempty" json:"overrides"`
}

// Playbook is an ordered list of steps with its targets and settings.
type Playbook struct {
	ID          string            `yaml:"id,omitempty" json:"id"`
	Name        string            `yaml:"name" json:"name"`
	Description string            `yaml:"description" json:"description"`
	Steps       []Step            `yaml:"steps" json:"steps"`
	Targets     []string          `yaml:"targets" json:"targets"`
	Values      map[string]string `yaml:"values,omitempty" json:"values"`
}

// Host is one machine.
type Host struct {
	Name    string `yaml:"name" json:"name"`
	Address string `yaml:"address,omitempty" json:"address"`
	User    string `yaml:"user,omitempty" json:"user"`
	Port    int    `yaml:"port,omitempty" json:"port"`
}

// Group is a named set of hosts that a playbook can target.
type Group struct {
	Name  string `yaml:"name" json:"name"`
	Hosts []Host `yaml:"hosts" json:"hosts"`
}

// Inventory is every machine in a workspace.
type Inventory struct {
	Groups []Group `yaml:"groups" json:"groups"`
}

// Problem is something the user must fix. Step or Field say where, if known.
type Problem struct {
	Step    string `json:"step"`
	Field   string `json:"field"`
	Message string `json:"message"`
}

// Setting is one field on the Configure screen.
type Setting struct {
	Key     string    `json:"key"`
	Label   string    `json:"label"`
	Type    InputType `json:"type"`
	Value   string    `json:"value"`
	Problem string    `json:"problem"`
}

// Result is a compiled playbook. YAML is always filled in, so the live view
// works while things are incomplete, but it must not be run while Problems
// is non-empty.
type Result struct {
	YAML     string    `json:"yaml"`
	Settings []Setting `json:"settings"`
	Secrets  []string  `json:"secrets"`
	Hosts    []string  `json:"hosts"`
	Problems []Problem `json:"problems"`
	// Files maps bundle paths, such as templates/site.conf.j2, to workspace files.
	Files map[string]string `json:"-"`
}
