package playbook

import (
	"regexp"
	"slices"
	"strings"
)

var (
	exprVar     = regexp.MustCompile(`\{\{-?\s*([A-Za-z_]\w*)`)
	stmtVar     = regexp.MustCompile(`\{%-?\s*(?:if|elif)\s+(?:not\s+)?([A-Za-z_]\w*)`)
	loopVar     = regexp.MustCompile(`\{%-?\s*for\s+([\w\s,]+?)\s+in\s+([A-Za-z_]\w*)`)
	setVar      = regexp.MustCompile(`\{%-?\s*set\s+([A-Za-z_]\w*)`)
	registerVar = regexp.MustCompile(`(?m)^\s*(?:-\s+)?register:\s*["']?([A-Za-z_]\w*)`)
	varName     = regexp.MustCompile(`^[A-Za-z_]\w*$`)
)

// builtins are names Ansible or Jinja provide, so they never become settings.
var builtins = []string{
	"item", "loop", "omit", "lookup", "query", "q", "now", "undef", "range", "true", "false", "none", "True", "False", "None", "not",
	"hostvars", "groups", "group_names", "inventory_hostname", "inventory_hostname_short", "inventory_dir",
	"playbook_dir", "role_path", "play_hosts", "environment", "vars",
}

// FindVars lists, in order of appearance, the variables that the texts expect
// someone to provide. It is a heuristic: it reads the start of each Jinja
// expression, which covers the usual "{{ name }}" and "{{ name | filter }}".
func FindVars(texts ...string) []string {
	text := strings.Join(texts, "\n")
	local := slices.Clone(builtins)
	for _, m := range loopVar.FindAllStringSubmatch(text, -1) {
		for name := range strings.SplitSeq(m[1], ",") {
			local = append(local, strings.TrimSpace(name))
		}
	}
	for _, re := range []*regexp.Regexp{setVar, registerVar} {
		for _, m := range re.FindAllStringSubmatch(text, -1) {
			local = append(local, m[1])
		}
	}

	type hit struct {
		at   int
		name string
	}
	var hits []hit
	for re, group := range map[*regexp.Regexp]int{exprVar: 1, stmtVar: 1, loopVar: 2} {
		for _, m := range re.FindAllStringSubmatchIndex(text, -1) {
			hits = append(hits, hit{m[2*group], text[m[2*group]:m[2*group+1]]})
		}
	}
	slices.SortFunc(hits, func(a, b hit) int { return a.at - b.at })

	out := []string{}
	for _, h := range hits {
		if strings.HasPrefix(h.name, "ansible_") || strings.HasPrefix(h.name, "vault_") ||
			slices.Contains(local, h.name) || slices.Contains(out, h.name) {
			continue
		}
		out = append(out, h.name)
	}
	return out
}
