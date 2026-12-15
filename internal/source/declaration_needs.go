package source

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

// needs reads the programs a declaration needs on the machine: each
// names the program, the variable that may name another path to it, the
// other places it may stand besides PATH, and, where the pack carries one,
// the install that gets it, an argv as a mint command's is. A program
// with no install is one the operator installs, which the yard names where
// it is missing. A program named twice, a variable that is no name, a place
// that is no path and an install that is no command are refused here, as a
// mint's mistakes are, so pack check refuses them before any yard is asked.
func (r *reader) needs(e entry) []Need {
	if e.v.Kind != yaml.SequenceNode {
		r.errf(e.v, e.path, "want a list of the programs the source needs ([{program: gws, install: [install-gws]}]), got %s", describe(e.v))
		return nil
	}
	if len(e.v.Content) == 0 {
		r.errf(e.v, e.path, "no program: needs names the programs the source's commands need on this machine, or is left out")
		return nil
	}
	var out []Need
	seenProg := map[string]bool{}
	for i, item := range e.v.Content {
		path := fmt.Sprintf("%s.%d", e.path, i)
		n := r.need(item, path)
		if n.Program == "" {
			continue
		}
		if seenProg[n.Program] {
			r.errf(item, path, "program %s is named twice: one install gets it", n.Program)
			continue
		}
		seenProg[n.Program] = true
		out = append(out, n)
	}
	return out
}

// need reads one entry of needs. Its Program is empty where the entry names
// none the yard can look for: the refusals are recorded all the same, so
// that one pass shows every mistake of the entry.
func (r *reader) need(item *yaml.Node, path string) Need {
	var n Need
	hasProgram := false
	for _, f := range r.entries(item, path, "program", "env", "any", "install") {
		switch f.key {
		case "program":
			hasProgram = true
			if s, ok := r.str(f.v, f.path); ok {
				switch {
				case strings.TrimSpace(s) != s || !oneLine(s) || strings.ContainsFunc(s, unicode.IsSpace):
					r.errf(f.v, f.path, "program %q is no program the yard looks for: one word, on one line", s)
				case strings.ContainsAny(s, "/\\") || s == "." || s == "..":
					r.errf(f.v, f.path, "program %q is no program the yard looks for: name the program on PATH, not a path", s)
				default:
					n.Program = s
				}
			}
		case "env":
			if s, ok := r.str(f.v, f.path); ok {
				if !paramName.MatchString(s) {
					r.errf(f.v, f.path, "%q is no name of a variable: this is the name another path to the program is under, never the path", s)
				} else {
					n.Env = s
				}
			}
		case "any":
			n.Any = r.needAny(f)
		case "install":
			n.Install = r.command(f, "argument")
		}
	}
	if item.Kind == yaml.MappingNode && !hasProgram {
		r.errf(item, join(path, "program"), "missing: the program the source needs on this machine")
	}
	return n
}

// needAny reads the other places a program may stand: each an absolute path
// or one under ~/, the user's home, so that the file names where an install
// leaves the program even where the server's PATH does not reach it. The
// program's own name is looked up on PATH already, so a bare name is no
// place and is refused.
func (r *reader) needAny(e entry) []string {
	if e.v.Kind != yaml.SequenceNode {
		r.errf(e.v, e.path, "want a list of absolute paths or paths under ~/, got %s", describe(e.v))
		return nil
	}
	if len(e.v.Content) == 0 {
		r.errf(e.v, e.path, "empty: list at least one absolute path or path under ~/, or leave any out")
		return nil
	}
	var out []string
	for _, c := range e.v.Content {
		s, ok := r.str(c, e.path)
		if !ok {
			continue
		}
		if i := strings.IndexFunc(s, func(ch rune) bool { return !unicode.IsPrint(ch) }); i >= 0 {
			ch, _ := utf8.DecodeRuneInString(s[i:])
			r.errf(c, e.path, "%q holds %U, which is not printable", s, ch)
			continue
		}
		switch {
		case !strings.HasPrefix(s, "/") && !strings.HasPrefix(s, "~/"):
			r.errf(c, e.path, "%q must be an absolute path or one under ~/: the program's own name is looked up on PATH already", s)
		case slices.Contains(out, s):
			r.errf(c, e.path, "%s is listed twice", s)
		default:
			out = append(out, s)
		}
	}
	return out
}
