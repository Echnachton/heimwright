package playbook

// Normal returns a copy whose empty lists and maps are non-nil, so that they
// reach the apps as [] and {} and never as null.
func (b Block) Normal() Block {
	if b.Actions == nil {
		b.Actions = []ActionStep{}
	}
	if b.Inputs == nil {
		b.Inputs = map[string]Input{}
	}
	actions := make([]ActionStep, len(b.Actions))
	for i, a := range b.Actions {
		if a.Params == nil {
			a.Params = map[string]Param{}
		}
		actions[i] = a
	}
	b.Actions = actions
	return b
}

// Normal does the same for a playbook.
func (p Playbook) Normal() Playbook {
	steps := make([]Step, len(p.Steps))
	for i, s := range p.Steps {
		if s.Overrides == nil {
			s.Overrides = map[string]string{}
		}
		steps[i] = s
	}
	p.Steps = steps
	if p.Targets == nil {
		p.Targets = []string{}
	}
	if p.Values == nil {
		p.Values = map[string]string{}
	}
	return p
}
