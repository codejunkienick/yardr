// Package agents knows the coding-agent CLIs herdr can start: what yardr
// knows of each kind beyond what herdr does, read from the kind's file
// (store.Harness), and how each lists its models. Model lists are read live
// from the installed tool, so they stay current.
package agents

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"yardr.dev/yardr/internal/store"
)

// Models lists the installed agent's models as its file's models word says,
// bounded in time. A kind whose file names no way lists none, with no
// error. Whatever the way, one rule for errors holds for every kind: a
// command that fails and prints nothing returns its error, and one that
// prints something has that read as if it had succeeded (a tool that lists
// its models and then complains of a login still lists them); a single
// file that cannot be read returns its error, a glob skips a file it cannot
// read and returns an error when it matches none; and nothing picked from
// what was read is an empty list, not an error.
func Models(h store.Harness, ctx context.Context) ([]string, error) {
	m := h.Models
	if m == nil {
		return nil, nil
	}
	if len(m.List) > 0 {
		return uniq(m.List), nil
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	text, err := modelText(ctx, m)
	if err != nil {
		return nil, err
	}
	return pickModels(m, text)
}

// modelText is what m's command prints or its files hold.
func modelText(ctx context.Context, m *store.ModelList) (string, error) {
	if len(m.Run) > 0 {
		out, err := exec.CommandContext(ctx, m.Run[0], m.Run[1:]...).Output()
		if err != nil && len(out) == 0 {
			return "", err
		}
		return string(out), nil
	}
	path := homePath(m.File)
	if !strings.ContainsAny(path, `*?[\`) {
		body, err := os.ReadFile(path)
		return string(body), err
	}
	files, err := filepath.Glob(path)
	if err != nil || len(files) == 0 {
		return "", fmt.Errorf("no file matches %s", m.File)
	}
	var b strings.Builder
	for _, f := range files {
		if body, err := os.ReadFile(f); err == nil {
			b.Write(body)
			b.WriteByte('\n')
		}
	}
	return b.String(), nil
}

// homePath is path with a leading ~ read as the user's home.
func homePath(path string) string {
	if rest, ok := strings.CutPrefix(path, "~"); ok && (rest == "" || rest[0] == '/') {
		home, _ := os.UserHomeDir()
		return home + rest
	}
	return path
}

// pickModels is each match of m.Pick in the lines of text that m.From and
// m.To bound, its capture groups joined with "/", duplicates dropped. The
// block begins at the first line From matches, that line included, since a
// help text names the models on the line of the flag itself; To is tried
// from the line after it, and the line it matches is left out.
func pickModels(m *store.ModelList, text string) ([]string, error) {
	pick, err := regexp.Compile(m.Pick)
	if err != nil {
		return nil, err
	}
	lines := strings.Split(text, "\n")
	if m.From != "" {
		from, err := regexp.Compile(m.From)
		if err != nil {
			return nil, err
		}
		start := len(lines)
		for i, l := range lines {
			if from.MatchString(l) {
				start = i
				break
			}
		}
		lines = lines[start:]
	}
	if m.To != "" && len(lines) > 1 {
		to, err := regexp.Compile(m.To)
		if err != nil {
			return nil, err
		}
		for i := 1; i < len(lines); i++ {
			if to.MatchString(lines[i]) {
				lines = lines[:i]
				break
			}
		}
	}
	var out []string
	for _, match := range pick.FindAllStringSubmatch(strings.Join(lines, "\n"), -1) {
		model := match[0]
		if len(match) > 1 {
			model = strings.Join(match[1:], "/")
		}
		if model != "" {
			out = append(out, model)
		}
	}
	return uniq(out), nil
}

func uniq(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// ModelContextWindow returns the harness's default window for the model,
// or zero if the window is unknown.
func ModelContextWindow(kind, model string) int {
	if kind != "claude" {
		return 0
	}
	// An API snapshot uses the same default as its undated model ID.
	if strings.HasPrefix(model, "claude-") {
		i := strings.LastIndexByte(model, '-')
		if _, err := time.Parse("20060102", model[i+1:]); err == nil {
			model = model[:i]
		}
	}
	// Claude Code auto-compacts these models at 400k by default.
	// Sonnet and Haiku aliases can resolve to 200k models on some providers.
	switch model {
	case "opus", "best", "claude-opus-5-5", "claude-opus-5", "claude-opus-4-8", "claude-opus-4-7",
		"fable", "claude-fable-5-2", "claude-fable-5-1", "claude-fable-5",
		"claude-sonnet-5-5", "claude-sonnet-5", "claude-haiku-5-5":
		return 400_000
	}
	return 0
}

// Kinds are the herdr kinds, those yardr has a file for first, in their
// display order.
func Kinds() []string {
	var out []string
	for _, h := range Harnesses {
		out = append(out, h.Kind)
	}
	for _, k := range HerdrKinds {
		if _, ok := Lookup(k); !ok {
			out = append(out, k)
		}
	}
	return out
}

// IsKind reports whether herdr can start kind.
func IsKind(kind string) bool {
	for _, k := range HerdrKinds {
		if k == kind {
			return true
		}
	}
	return false
}
