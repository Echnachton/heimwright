package playbook

import (
	"fmt"
	"regexp"
)

var (
	groupName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	// These reach ssh arguments, so a leading "-" must never be possible.
	hostName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	hostAddr = regexp.MustCompile(`^[A-Za-z0-9:][A-Za-z0-9._:-]*$`)
	userName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9._-]*$`)
)

// Validate checks names and addresses. An inventory must pass before saving.
func (inv Inventory) Validate() error {
	groups, hosts := map[string]bool{}, map[string]Host{}
	for _, g := range inv.Groups {
		if !groupName.MatchString(g.Name) || g.Name == "all" || g.Name == "ungrouped" {
			return fmt.Errorf("%q is not a usable group name. Use letters, numbers and underscores.", g.Name)
		}
		if groups[g.Name] {
			return fmt.Errorf("There are two groups called %q.", g.Name)
		}
		groups[g.Name] = true
		for _, h := range g.Hosts {
			switch {
			case !hostName.MatchString(h.Name):
				return fmt.Errorf("%q is not a usable machine name.", h.Name)
			case h.Address != "" && !hostAddr.MatchString(h.Address):
				return fmt.Errorf("%s: %q is not a usable address.", h.Name, h.Address)
			case h.User != "" && !userName.MatchString(h.User):
				return fmt.Errorf("%s: %q is not a usable user name.", h.Name, h.User)
			case h.Port < 0 || h.Port > 65535:
				return fmt.Errorf("%s: enter a port from 1 to 65535.", h.Name)
			}
			if prev, ok := hosts[h.Name]; ok && prev != h {
				return fmt.Errorf("%s has different details in two groups.", h.Name)
			}
			hosts[h.Name] = h
		}
	}
	for name := range hosts {
		if groups[name] {
			return fmt.Errorf("%q is both a group and a machine. Rename one.", name)
		}
	}
	return nil
}

// YAML writes the inventory in Ansible's own format.
func (inv Inventory) YAML() string {
	groups := mapping()
	for _, g := range inv.Groups {
		hosts := mapping()
		for _, h := range g.Hosts {
			v := mapping()
			if h.Address != "" {
				put(v, "ansible_host", scalar(h.Address))
			}
			if h.User != "" {
				put(v, "ansible_user", scalar(h.User))
			}
			if h.Port != 0 {
				put(v, "ansible_port", scalar(h.Port))
			}
			put(hosts, h.Name, v)
		}
		group := mapping()
		put(group, "hosts", hosts)
		put(groups, g.Name, group)
	}
	all, root := mapping(), mapping()
	put(all, "children", groups)
	put(root, "all", all)
	return encode(root)
}
