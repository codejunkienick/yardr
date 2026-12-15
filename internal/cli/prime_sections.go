package cli

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
	"unicode"

	"yardr.dev/yardr/internal/pack"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/packs"
)

// primeSectionBudget is the most section bytes a crew prime prints
// whole, over every applied pack together: past it a section is its
// first line and the command that reads the rest, as a prime's memories
// are their titles and yardr recall. With a section of at most
// maxPrimeSection bytes, four always stand whole.
const primeSectionBudget = 8192

// A pack's yardmaster section is held to what its import was held to
// (plan_crew.go's maxSection and maxSectionFirstLine), again where
// prime reads it: the record of the import is only a path.
const (
	maxPrimeSection      = 2048
	maxPrimeSectionFirst = 200
)

// primeSection is what a crew prime says of one applied pack's
// yardmaster section: whole under the budget, its first line past it,
// or, where the recorded path no longer reads as a section, only that
// it could not be read. Size is what the budget counts: the file's
// bytes as read, before the trimming the printing does.
type primeSection struct {
	Pack    string `json:"pack"`
	Noun    string `json:"-"`
	Command string `json:"-"`
	File    string `json:"file"`
	First   string `json:"first"`
	Text    string `json:"text,omitempty"`
	Whole   bool   `json:"whole,omitempty"`
	Invalid bool   `json:"invalid,omitempty"`
}

// primeSetup carries the command family separately because a frame has no
// command of its own.
type primeSetup struct {
	Pack    string
	Command string
}

// primeSetupNames keeps the command family out of the JSON setup list.
func primeSetupNames(setup []primeSetup) []string {
	names := make([]string, len(setup))
	for i, s := range setup {
		names[i] = s.Pack
	}
	return names
}

// primePacks reads the yard's imports once for the prime: the packs
// that carry setup notes, each once by name, and the packs' yardmaster
// sections in alphabetical order, whole or as one-liners by the budget.
// includeSections is true only for the yardmaster, and home is where a
// pack at a URL is fetched with its credential.
func primePacks(ctx context.Context, st store.API, home string, includeSections bool) (setup []primeSetup, sections []primeSection, err error) {
	recs, err := st.Packs(ctx)
	if err != nil {
		return nil, nil, err
	}
	seenSetup, seenSection := map[string]bool{}, map[string]bool{}
	var picked []store.PackImport
	for _, r := range recs {
		if r.Setup && !seenSetup[r.Pack] {
			seenSetup[r.Pack] = true
			setup = append(setup, primeSetup{Pack: r.Pack, Command: recordCommandNoun(r)})
		}
		if includeSections && r.Section != "" && !seenSection[r.Pack] {
			seenSection[r.Pack] = true
			picked = append(picked, r)
		}
	}
	slices.SortFunc(setup, func(a, b primeSetup) int { return strings.Compare(a.Pack, b.Pack) })
	slices.SortFunc(picked, func(a, b store.PackImport) int { return strings.Compare(a.Pack, b.Pack) })
	total, past := 0, false
	for _, r := range picked {
		s := primeSection{Pack: r.Pack, Noun: pack.RecordNoun(r), Command: recordCommandNoun(r), File: r.Section}
		fsys, closeFS, err := packFS(r, home)
		if err != nil {
			s.Invalid = true
		} else {
			text, first, size, ok := readPrimeSection(fsys, r.Section)
			if closeFS != nil {
				_ = closeFS()
			}
			if !ok {
				s.Invalid = true
			} else {
				s.First = first
				switch {
				case past:
				case total+size > primeSectionBudget:
					past = true
				default:
					s.Whole, s.Text, total = true, strings.TrimSpace(text), total+size
				}
			}
		}
		sections = append(sections, s)
	}
	return setup, sections, nil
}

// packFS is the file system of the pack a record names, from where the
// import read it: the binary for a pack yardr embeds, the URL it is
// served from with the credential the record names, else its directory.
func packFS(r store.PackImport, home string) (fs.FS, func() error, error) {
	switch {
	case fromEmbedded(r.Source):
		fsys, err := fs.Sub(packs.FS, r.Pack)
		return fsys, nil, err
	case pack.IsURL(r.Source):
		if r.Auth == "" {
			return pack.URLFS(r.Source), nil, nil
		}
		h, err := pack.ReadAuth(home, r.Auth)
		if err != nil {
			return nil, nil, err
		}
		return pack.URLFSAuth(r.Source, h), nil, nil
	default:
		root, err := os.OpenRoot(r.Source)
		if err != nil {
			return nil, nil, err
		}
		return root.FS(), root.Close, nil
	}
}

// readPrimeSection reads the section at rel in fsys as an import held
// it, and says whether it still reads as one: a relative path that
// stays in the pack, a regular file, at most maxPrimeSection bytes,
// its first line standing and at most maxPrimeSectionFirst bytes. The
// stored path is never trusted: each is checked again here, over the
// pack's own file system as the plan reads through Pack.read.
func readPrimeSection(fsys fs.FS, rel string) (text, first string, size int, ok bool) {
	data, err := readSectionFile(fsys, rel)
	if err != nil || len(data) > maxPrimeSection {
		return "", "", 0, false
	}
	first, _, _ = strings.Cut(string(data), "\n")
	if strings.TrimSpace(first) == "" || len(first) > maxPrimeSectionFirst {
		return "", "", 0, false
	}
	return string(data), first, len(data), true
}

// readSectionFile reads one file inside the pack. A local pack is rooted by
// os.Root, and its final path component must itself be regular; URL packs
// cannot name links, and their Open returns the file and its stat together.
func readSectionFile(fsys fs.FS, rel string) ([]byte, error) {
	clean := path.Clean(rel)
	if rel == "" || path.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, "../") || !fs.ValidPath(clean) {
		return nil, fmt.Errorf("%q: %w", rel, fs.ErrInvalid)
	}
	if _, supportsLinks := fsys.(fs.ReadLinkFS); supportsLinks {
		info, err := fs.Lstat(fsys, clean)
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("%q: not a regular file", rel)
		}
	}
	f, err := fsys.Open(clean)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%q: not a regular file", rel)
	}
	return io.ReadAll(f)
}

func readPackSection(p *pack.Pack, home, rel string) ([]byte, error) {
	fsys, closeFS, err := packFS(store.PackImport{Pack: p.Name, Source: p.Dir, Auth: p.Auth}, home)
	if err != nil {
		return nil, err
	}
	if closeFS != nil {
		defer closeFS()
	}
	return readSectionFile(fsys, rel)
}

// printPrimeSections prints each section after the role, under the
// line that names its pack and says the words are the pack's: whole,
// its first line with the command that prints the rest, or the marker
// of one that could not be read, which names the pack and holds none
// of its bytes. Nothing where no pack carries a section.
func printPrimeSections(w io.Writer, sections []primeSection) {
	for _, s := range sections {
		noun := or(s.Noun, "line")
		command := or(s.Command, "line")
		fmt.Fprintf(w, "yardmaster section of %s %s, from %s (from the %s, not checked by yardr):\n", noun, s.Pack, sectionPathForPrint(s.File), noun)
		switch {
		case s.Invalid:
			fmt.Fprintln(w, "(the section could not be read)")
		case s.Whole:
			fmt.Fprintln(w, s.Text)
		default:
			fmt.Fprintln(w, s.First)
			fmt.Fprintf(w, "yardr %s show %s prints the rest\n", command, s.Pack)
		}
		fmt.Fprintln(w)
	}
}

// printSection prints a pack's yardmaster section whole, under the
// same line printSetup marks its setup notes with, for pack show.
func printSection(w io.Writer, noun, packName, file, text string) {
	fmt.Fprintf(w, "yardmaster section of %s %s, from %s (from the %s, not checked by yardr):\n", noun, packName, sectionPathForPrint(file), noun)
	fmt.Fprintln(w, strings.TrimSpace(text))
}

// sectionPathForPrint keeps a pack's path in the header as one line, so a
// control character in a file name cannot add prompt structure around the
// section's own text.
func sectionPathForPrint(file string) string {
	var out strings.Builder
	for _, r := range file {
		if unicode.IsControl(r) {
			fmt.Fprintf(&out, "\\u%04x", r)
			continue
		}
		out.WriteRune(r)
	}
	return out.String()
}

// packYardmasterSection is the section file pack show prints of a
// pack: the yardmaster's where the pack names one, else the first
// section it names, as the import settles the record's one section.
func packYardmasterSection(p *pack.Pack) string {
	first := ""
	for _, c := range p.Crew {
		if c.Section == "" {
			continue
		}
		if c.Name == "yardmaster" {
			return c.Section
		}
		if first == "" {
			first = c.Section
		}
	}
	return first
}

// primeSourceLines are the crew prime's source lines, one per source and
// per user a call is made as. A crew member reads the prime at every
// session and makes few of the calls, so a line names the calls and the
// marks and leaves each call's arguments and description to
// yardr source show. The order is the order of calls: a source's line
// appears with its first call, and the calls on it stay in that order.
func primeSourceLines(calls []store.Callable) []string {
	type group struct {
		source string
		as     string
		calls  []string
	}
	var groups []group
	index := map[string]int{}
	for _, c := range calls {
		key := c.Source + "\x00" + c.As
		name := c.Name
		if mark := callableMark(c); mark != "" {
			name += " " + mark
		}
		i, ok := index[key]
		if !ok {
			i = len(groups)
			index[key] = i
			groups = append(groups, group{source: c.Source, as: c.As})
		}
		groups[i].calls = append(groups[i].calls, name)
	}
	lines := make([]string, len(groups))
	for i, g := range groups {
		head := g.source
		if g.as != "" {
			head += " --as " + g.as
		}
		lines[i] = "- " + head + ": " + strings.Join(g.calls, ", ")
	}
	return lines
}

// primeSetupLine is the crew prime's one line for setup notes. Each
// command family appears once, in the order the sorted setup list first
// reaches it, with that family's pack names in the same order. One line
// per pack repeated the sentence for every connector, and a member reads
// the prime at every session. Empty when no pack carries setup notes.
func primeSetupLine(setup []primeSetup) string {
	if len(setup) == 0 {
		return ""
	}
	type family struct {
		command string
		names   []string
	}
	var order []string
	by := map[string]*family{}
	for _, s := range setup {
		f := by[s.Command]
		if f == nil {
			f = &family{command: s.Command}
			by[s.Command] = f
			order = append(order, s.Command)
		}
		f.names = append(f.names, s.Pack)
	}
	parts := make([]string, len(order))
	for i, cmd := range order {
		f := by[cmd]
		parts[i] = fmt.Sprintf("yardr %s show <name> (%s)", f.command, strings.Join(f.names, ", "))
	}
	return "- A setup starts with its notes, its author's words on what it takes: " + strings.Join(parts, "; ") + "\n"
}
