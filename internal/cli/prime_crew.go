package cli

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"yardr.dev/yardr/internal/config"
	"yardr.dev/yardr/internal/store"
)

// primeYardHome is the crew prime's header lines naming the yard's home:
// the home always, and where it is not the default home the rule that a
// command written for the operator's own shell passes --home. The crew
// member's own commands need no flag, since its shell has YARDR_HOME,
// and the operator's shell has not, so without the flag they reach the
// default yard instead. "" where the run names no home.
func primeYardHome(home string) string {
	if home == "" {
		return ""
	}
	out := "This yard's home is " + home + ".\n"
	if !config.IsDefaultHome(home) {
		out += "It is not the default home: a command you write for the operator to run in their own shell must pass --home " + shellQuote(home) + ", or it reaches the default yard instead.\n"
	}
	return out
}

// crewPrime is what a prime says about one other crew member: its name, what
// it runs as, whether it runs, and what it is for in its author's words.
type crewPrime struct {
	Name  string `json:"name"`
	Agent string `json:"agent"`
	State string `json:"state"`
	About string `json:"about,omitempty"`
}

// primeCrewOthers are the yard's crew members besides name, by name, each
// with what its prime entry says. A member whose prompt cannot be read is
// listed by name and config alone (About empty), never an error: the prime
// is the primed member's, not theirs.
func primeCrewOthers(ctx context.Context, st store.API, name string) ([]crewPrime, error) {
	rs, err := st.Crew(ctx)
	if err != nil {
		return nil, err
	}
	var out []crewPrime
	for _, r := range rs {
		if r.Name == name {
			continue
		}
		out = append(out, crewPrime{Name: r.Name, Agent: crewAgent(r), State: crewPrimeState(r), About: crewAbout(r)})
	}
	slices.SortFunc(out, func(a, b crewPrime) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

// crewPrimeState is the state a prime shows for the crew member: blocked
// when its session runs but waits at a prompt only a person can answer,
// else whether it runs.
func crewPrimeState(r store.CrewMember) string {
	if r.State == "running" && r.Status == "blocked" {
		return "blocked"
	}
	return or(r.State, "stopped")
}

// crewAbout is what the crew member is for, in its author's words: the first
// paragraph after its prompt file's heading, bounded to a few lines. "" when
// it names no prompt or the file cannot be read, in which case the prime
// lists the member by name and config alone. As primeCrew reads the primed
// member's own role, a relative prompt is under the member's dir.
func crewAbout(r store.CrewMember) string {
	path, _ := r.Config["prompt"].(string)
	if path == "" {
		return ""
	}
	if !filepath.IsAbs(path) && r.Dir != "" {
		path = filepath.Join(r.Dir, path)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return firstParagraphAfterHeading(string(b))
}

// firstParagraphAfterHeading is the first paragraph after the file's first
// markdown heading, bounded to a few lines so one long paragraph cannot grow
// the prime without bound. A file with no heading gives its first paragraph;
// a file with no paragraph gives "".
func firstParagraphAfterHeading(text string) string {
	lines := strings.Split(text, "\n")
	start := 0
	for i, l := range lines {
		if strings.HasPrefix(strings.TrimSpace(l), "#") {
			start = i + 1
			break
		}
	}
	for start < len(lines) && strings.TrimSpace(lines[start]) == "" {
		start++
	}
	var para []string
	for i := start; i < len(lines) && len(para) < 5; i++ {
		t := strings.TrimSpace(lines[i])
		if t == "" || strings.HasPrefix(t, "#") {
			break
		}
		para = append(para, strings.TrimRight(lines[i], " \t"))
	}
	return strings.TrimSpace(strings.Join(para, "\n"))
}
