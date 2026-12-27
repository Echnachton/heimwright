package catalog

import (
	"strings"
	"testing"
	"testing/fstest"
)

func TestEmbeddedActionsLoad(t *testing.T) {
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"cache", "package", "template", "service"} {
		if _, ok := c.Get(id); !ok {
			t.Errorf("missing action %q", id)
		}
	}
	if first := c.Actions()[0].Category; first != "Packages" {
		t.Errorf("first category = %q, want Packages", first)
	}
}

func TestBadDefinitionsAreRejected(t *testing.T) {
	const ok = "id: a\nlabel: A\ncategory: Packages\nmodule: x.y.z\n"
	for name, tc := range map[string]struct{ body, want string }{
		"short module":  {strings.Replace(ok, "x.y.z", "apt", 1), "fully qualified"},
		"category":      {strings.Replace(ok, "Packages", "Nope", 1), "unknown category"},
		"unknown key":   {ok + "colour: red\n", "colour"},
		"fixed clashes": {ok + "fixed: {name: x}\nfields: [{key: name, label: N}]\n", "defined twice"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := parse(fstest.MapFS{"actions/a.yml": {Data: []byte(tc.body)}})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}
