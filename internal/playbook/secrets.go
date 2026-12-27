package playbook

import (
	"maps"
	"slices"

	"go.yaml.in/yaml/v3"
)

// SecretVars writes the vault_ variables that compiled playbooks refer to.
// The result is plain text and must be encrypted before it is stored.
func SecretVars(secrets map[string]string) []byte {
	m := mapping()
	for _, key := range slices.Sorted(maps.Keys(secrets)) {
		v := scalar(secrets[key])
		// A password that happens to contain "{{" must not be evaluated.
		v.Tag, v.Style = "!unsafe", yaml.DoubleQuotedStyle|yaml.TaggedStyle
		put(m, "vault_"+key, v)
	}
	return []byte(encode(m))
}
