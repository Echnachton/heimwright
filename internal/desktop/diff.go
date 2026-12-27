package desktop

import (
	"maps"
	"slices"
	"strings"

	"github.com/Echnachton/heimwright/internal/bundle"
)

// FileChange is how one file differs from the version last approved.
type FileChange struct {
	Name  string `json:"name"`
	Lines []Line `json:"lines"`
}

// Line is one line of a diff. Kind is "+", "-" or " ".
type Line struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

// changes compares every file. With nothing approved before, all of it is new.
func changes(before, after bundle.Bundle) []FileChange {
	names := maps.Clone(before.Files)
	if names == nil {
		names = map[string][]byte{}
	}
	maps.Copy(names, after.Files)
	out := []FileChange{}
	for _, name := range slices.Sorted(maps.Keys(names)) {
		old, hadOld := before.Files[name]
		now, hasNow := after.Files[name]
		if hadOld == hasNow && string(old) == string(now) {
			continue
		}
		out = append(out, FileChange{name, diff(split(old), split(now))})
	}
	return out
}

func split(b []byte) []string {
	if len(b) == 0 {
		return nil
	}
	return strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
}

func diff(a, b []string) []Line {
	out := []Line{}
	add := func(kind string, lines []string) {
		for _, l := range lines {
			out = append(out, Line{kind, l})
		}
	}
	// Equal ends are common, and leaving them out keeps the table small.
	head := 0
	for head < len(a) && head < len(b) && a[head] == b[head] {
		head++
	}
	end := 0
	for end < len(a)-head && end < len(b)-head && a[len(a)-1-end] == b[len(b)-1-end] {
		end++
	}
	x, y := a[head:len(a)-end], b[head:len(b)-end]
	add(" ", a[:head])
	if len(x)*len(y) > 4_000_000 {
		add("-", x)
		add("+", y)
	} else {
		// common[i][j] is the longest common subsequence of x[i:] and y[j:].
		common := make([][]int, len(x)+1)
		for i := range common {
			common[i] = make([]int, len(y)+1)
		}
		for i := len(x) - 1; i >= 0; i-- {
			for j := len(y) - 1; j >= 0; j-- {
				if x[i] == y[j] {
					common[i][j] = common[i+1][j+1] + 1
				} else {
					common[i][j] = max(common[i+1][j], common[i][j+1])
				}
			}
		}
		i, j := 0, 0
		for i < len(x) || j < len(y) {
			switch {
			case i < len(x) && j < len(y) && x[i] == y[j]:
				add(" ", x[i:i+1])
				i, j = i+1, j+1
			case j == len(y) || (i < len(x) && common[i+1][j] >= common[i][j+1]):
				add("-", x[i:i+1])
				i++
			default:
				add("+", y[j:j+1])
				j++
			}
		}
	}
	add(" ", a[len(a)-end:])
	return out
}
