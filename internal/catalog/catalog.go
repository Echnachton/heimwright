// Package catalog holds the friendly forms people fill in to create Ansible tasks.
// Each action is a form over one Ansible module, defined in actions/*.yml.
package catalog

import (
	"embed"
	"fmt"
	"io/fs"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

//go:embed actions/*.yml
var actionFiles embed.FS

// categories fixes the order in which groups of actions are shown.
var categories = []string{"Packages", "Users and access", "Files and code", "Services and network", "Advanced"}

// Action is a friendly form over one Ansible module.
type Action struct {
	ID          string         `yaml:"id" json:"id"`
	Label       string         `yaml:"label" json:"label"`
	Description string         `yaml:"description" json:"description"`
	Category    string         `yaml:"category" json:"category"`
	Module      string         `yaml:"module" json:"module"`
	Fixed       map[string]any `yaml:"fixed" json:"-"`
	Fields      []Field        `yaml:"fields" json:"fields"`
}

// Field is one module argument.
type Field struct {
	Key     string   `yaml:"key" json:"key"`
	Label   string   `yaml:"label" json:"label"`
	Hint    string   `yaml:"hint" json:"hint"`
	Choices []Choice `yaml:"choices" json:"choices"`
	// File is set when the value names a workspace file. It is the directory
	// Ansible searches for that kind of file: "templates" or "files".
	File string `yaml:"file" json:"file"`
}

// Choice is one allowed value of a field. Value keeps its YAML type.
type Choice struct {
	Value any    `yaml:"value" json:"value"`
	Label string `yaml:"label" json:"label"`
}

// Catalog is an ordered, validated set of actions.
type Catalog struct {
	actions []Action
	byID    map[string]Action
}

// Load parses the embedded actions.
func Load() (*Catalog, error) { return parse(actionFiles) }

func parse(files fs.FS) (*Catalog, error) {
	paths, err := fs.Glob(files, "actions/*.yml")
	if err != nil {
		return nil, err
	}
	c := &Catalog{byID: map[string]Action{}}
	for _, path := range paths {
		f, err := files.Open(path)
		if err != nil {
			return nil, err
		}
		var a Action
		dec := yaml.NewDecoder(f)
		dec.KnownFields(true)
		err = dec.Decode(&a)
		f.Close()
		if err == nil {
			err = a.validate()
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		if _, dup := c.byID[a.ID]; dup {
			return nil, fmt.Errorf("%s: duplicate action %q", path, a.ID)
		}
		if a.Fields == nil {
			a.Fields = []Field{}
		}
		for i := range a.Fields {
			if a.Fields[i].Choices == nil {
				a.Fields[i].Choices = []Choice{}
			}
		}
		c.byID[a.ID] = a
		c.actions = append(c.actions, a)
	}
	slices.SortStableFunc(c.actions, func(a, b Action) int {
		if d := slices.Index(categories, a.Category) - slices.Index(categories, b.Category); d != 0 {
			return d
		}
		return strings.Compare(a.Label, b.Label)
	})
	return c, nil
}

func (a Action) validate() error {
	if a.ID == "" || a.Label == "" {
		return fmt.Errorf("id and label are required")
	}
	if strings.Count(a.Module, ".") != 2 {
		return fmt.Errorf("module %q must be fully qualified", a.Module)
	}
	if !slices.Contains(categories, a.Category) {
		return fmt.Errorf("unknown category %q", a.Category)
	}
	seen := map[string]bool{}
	for _, f := range a.Fields {
		if f.Key == "" || f.Label == "" {
			return fmt.Errorf("every field needs a key and a label")
		}
		if _, fixed := a.Fixed[f.Key]; fixed || seen[f.Key] {
			return fmt.Errorf("field %q is defined twice", f.Key)
		}
		seen[f.Key] = true
		if f.File != "" && f.File != "templates" && f.File != "files" {
			return fmt.Errorf("field %q: file must be templates or files", f.Key)
		}
	}
	return nil
}

// Actions returns all actions in display order.
func (c *Catalog) Actions() []Action { return slices.Clone(c.actions) }

// Get finds an action by ID.
func (c *Catalog) Get(id string) (Action, bool) {
	a, ok := c.byID[id]
	return a, ok
}
