package main

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The core must not grow unseen. docs/contracts/core.md holds, under Line
// ceilings, a table of the packages that hold core code, each with a ceiling
// in non-test Go lines, and this test holds the code to it. A raise is no edit
// of the table but a file of its own in docs/contracts/raises, so that two
// beads that raise ceilings never conflict: a package's ceiling is its row's
// cell and the sum of the raise lines for it. It counts the
// package, not the file: the gate's filesizes table caps a file, so a
// package that outgrows its budget by splitting files would pass it, and it
// does not pass this. It fails when a package is over its ceiling, when a
// row names a directory where no package stands, when the page names a
// package as core and the table has no row for it, and when a raise line is
// at fault. A package under its ceiling by any amount passes: lowering a
// ceiling is the work of a bead that moves code out, and this test never
// raises or rewrites one. The page names this test as the check of its fifth
// rule. It reads files and starts no process.
//
// A branch's page and raise files are the ones it branched with, and main has
// moved since: it may have lowered a ceiling or added lines to a package,
// which the landing's rebase would then meet and the branch's own gate run
// would not. When main changed the page, a raise file or a package's code
// after the branch point, the gate runs this test again with
// YARDR_CEILINGS_BASE naming a directory it fills (mainceilings in
// .yardr/test): main's page and raise files under base, the branch point's
// under point, and in added the lines main added to each package since. The
// packages are held to the ceilings they will meet there, and to nothing else
// of main's copy (overMainCeilings): the branch's own page judges the rest.
func TestCorePackagesKeepUnderTheirCeilings(t *testing.T) {
	t.Parallel()
	// The test runs in the repository root, the root package's directory.
	own, err := readCeilingPage("docs/contracts")
	if err != nil {
		t.Fatal(err)
	}
	lines := func(pkg string) (int, bool) {
		n, found, err := packageLines(filepath.FromSlash(pkg))
		if err != nil {
			t.Fatalf("counting the lines of %s: %v", pkg, err)
		}
		return n, found
	}
	for _, problem := range ceilingProblems(own, lines) {
		// A raise line's problem names its own file.
		if !strings.HasPrefix(problem, raisesPath) {
			problem = "docs/contracts/core.md: " + problem
		}
		t.Error(problem)
	}
	dir := os.Getenv("YARDR_CEILINGS_BASE")
	if dir == "" {
		return
	}
	base, err := readCeilingPage(filepath.Join(dir, "base"))
	if err != nil {
		t.Fatal(err)
	}
	point, err := readCeilingPage(filepath.Join(dir, "point"))
	if err != nil {
		t.Fatal(err)
	}
	added, err := readAdded(filepath.Join(dir, "added"))
	if err != nil {
		t.Fatal(err)
	}
	for _, problem := range overMainCeilings(base, point, own, added, lines) {
		t.Errorf("the landing base's Line ceilings: %s", problem)
	}
}

// raisesPath is where the raise files stand beside the page, as a problem names
// them.
const raisesPath = "docs/contracts/raises/"

// ceilingPage is a copy of the core's page and of the raise files beside it:
// the tree's own, or one of the two the gate writes for the landing base.
type ceilingPage struct {
	page   string
	raises []raiseFile
}

// raiseFile is one raise file: its name in the raises directory, and its text.
type raiseFile struct{ name, text string }

// readCeilingPage reads the copy that dir holds, its core.md and the files of
// its raises directory, which holds none when it is not there. A raise file is
// a regular file whose name ends .md and does not start with a dot, which the
// gate's awk reader takes too (packagesizeview).
func readCeilingPage(dir string) (ceilingPage, error) {
	text, err := os.ReadFile(filepath.Join(dir, "core.md"))
	if err != nil {
		return ceilingPage{}, err
	}
	p := ceilingPage{page: string(text)}
	entries, err := os.ReadDir(filepath.Join(dir, "raises"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return ceilingPage{}, err
	}
	for _, entry := range entries {
		name := entry.Name()
		if !entry.Type().IsRegular() || !strings.HasSuffix(name, ".md") || strings.HasPrefix(name, ".") {
			continue
		}
		text, err := os.ReadFile(filepath.Join(dir, "raises", name))
		if err != nil {
			return ceilingPage{}, err
		}
		p.raises = append(p.raises, raiseFile{name: name, text: string(text)})
	}
	return p, nil
}

// readAdded reads the lines the gate says the base added to each package since
// the branch point, net, a package and a count to a line.
func readAdded(file string) (map[string]int, error) {
	text, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	added := map[string]int{}
	for line := range strings.Lines(string(text)) {
		pkg, number, _ := strings.Cut(strings.TrimSuffix(line, "\n"), " ")
		n, err := strconv.Atoi(number)
		if err != nil {
			return nil, fmt.Errorf("%s: %q is not a package and its lines: %w", file, line, err)
		}
		added[pkg] = n
	}
	return added, nil
}

// packageLines is the size of the package whose files stand in dir: the
// lines of every non-test .go file directly in it, none of a subdirectory,
// each file counted by its newlines as wc -l counts it, which is the measure
// the design of the ceilings used. found is false when dir does not exist
// and when it holds no such file, so that a package with no lines is told
// from a directory that is no package, which a ceiling row may not name.
func packageLines(dir string) (lines int, found bool, err error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	for _, entry := range entries {
		name := entry.Name()
		if !entry.Type().IsRegular() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return 0, false, err
		}
		lines += bytes.Count(src, []byte{'\n'})
		found = true
	}
	return lines, found, nil
}

// ceilingCols is the header of the Line ceilings table. The measured cell is
// for the reader, who sees there what the ceiling was set from; the test
// holds that it is written and no more, since only git can say what a
// package held at a commit.
var ceilingCols = []string{"package", "ceiling", "measured"}

var (
	// ceilingPackage is a package cell: one path under internal/ in
	// backticks, so the test never opens a directory the page does not mean.
	ceilingPackage = regexp.MustCompile("^`(internal/[a-z][a-z0-9_]*(/[a-z][a-z0-9_]*)*)`$")
	// ceilingNumber is a ceiling cell: a whole number of lines, with its
	// thousands grouped by commas as the rest of the page writes them, or not
	// grouped at all.
	ceilingNumber = regexp.MustCompile(`^([1-9][0-9]{0,2}(,[0-9]{3})+|[1-9][0-9]*)$`)
	// namedPath is a path under internal/ in backticks, as the page writes
	// the files and packages it speaks of.
	namedPath = regexp.MustCompile("`(internal/[^`\\s]+)`")
	// raiseLine is a line of a raise file: a package as a row's cell names it,
	// the lines added to its ceiling, or taken from it with -, and the grant,
	// who allowed them and where. The number is written as a ceiling cell
	// writes one (ceilingNumber).
	raiseLine = regexp.MustCompile("^`(internal/[a-z][a-z0-9_]*(/[a-z][a-z0-9_]*)*)` ([+-])([0-9,]+): \\S.*$")
)

// ceilingRows reads the rows of a page's Line ceilings table and adds the
// lines of its raise files: ceilings is the ceiling each row gives its package
// with its raises, and problems one sentence for each fault of a row or of a
// raise line, the sentence naming the package it is about, and a raise line's
// its file too: a row that cannot be read, a package twice, a measured cell
// left blank, a ceiling that is no whole number, and what raiseCeilings
// refuses. A row with a ceiling that cannot be read still stands for its
// package, at 0, which no ceiling is (ceilingNumber refuses it), so that the
// one fault is not told again as a missing row; a caller that counts lines
// against a ceiling skips it. A page whose table cannot be found has no
// ceilings, a nil map, and the one problem that says why.
func ceilingRows(p ceilingPage) (ceilings map[string]int, problems []string) {
	rows, problem := sectionTable(p.page, "Line ceilings", ceilingCols)
	if problem != "" {
		return nil, []string{problem}
	}
	ceilings = map[string]int{}
	for i, cells := range rows {
		row := "row " + strconv.Itoa(i+1) + ": "
		if len(cells) != len(ceilingCols) {
			problems = append(problems, row+"the row has "+strconv.Itoa(len(cells))+" cells, want 3: package | ceiling | measured")
			continue
		}
		m := ceilingPackage.FindStringSubmatch(cells[0])
		if m == nil {
			problems = append(problems, row+"the package cell "+strconv.Quote(cells[0])+" is not one path under internal/ in backticks")
			continue
		}
		pkg := m[1]
		if _, ok := ceilings[pkg]; ok {
			problems = append(problems, pkg+" has two rows in Line ceilings, want one")
			continue
		}
		// The row stands for its package from here on, whether or not its
		// ceiling reads.
		ceilings[pkg] = 0
		if cells[2] == "" {
			problems = append(problems, pkg+": the measured cell is blank: write the lines the package held and the commit"+
				" the ceiling was set from")
		}
		if !ceilingNumber.MatchString(cells[1]) {
			problems = append(problems, pkg+": the ceiling cell "+strconv.Quote(cells[1])+" is not a whole number of lines such as 6,000")
			continue
		}
		ceiling, err := strconv.Atoi(strings.ReplaceAll(cells[1], ",", ""))
		if err != nil {
			problems = append(problems, pkg+": the ceiling cell "+strconv.Quote(cells[1])+" is not a whole number of lines: "+err.Error())
			continue
		}
		ceilings[pkg] = ceiling
	}
	return ceilings, append(problems, raiseCeilings(ceilings, p.raises)...)
}

// raiseCeilings adds the lines of the raise files to the ceilings of the rows,
// and says what is wrong with a line, naming its file and number: a line that
// cannot be read, a raise of nothing and a package with no row, and what the
// lines of a package together lower to nothing. A blank line is none. A row
// whose ceiling cannot be read stays at 0: its own fault is told already.
func raiseCeilings(ceilings map[string]int, raises []raiseFile) (problems []string) {
	added := map[string]int{}
	for _, raise := range raises {
		n := 0
		for line := range strings.Lines(raise.text) {
			n++
			line = strings.TrimRight(line, " \t\r\n")
			if line == "" {
				continue
			}
			where := raisesPath + raise.name + " line " + strconv.Itoa(n) + ": "
			m := raiseLine.FindStringSubmatch(line)
			if m == nil {
				problems = append(problems, where+strconv.Quote(line)+" is not a raise line, `internal/<package>` +<lines>: <grant>")
				continue
			}
			pkg, sign, number := m[1], m[3], m[4]
			if strings.Trim(number, "0,") == "" {
				problems = append(problems, where+pkg+" is raised by "+sign+number+", which raises nothing")
				continue
			}
			count, err := strconv.Atoi(strings.ReplaceAll(number, ",", ""))
			if err != nil || !ceilingNumber.MatchString(number) {
				problems = append(problems, where+pkg+": "+strconv.Quote(number)+" is not a whole number of lines such as 6,000")
				continue
			}
			if _, ok := ceilings[pkg]; !ok {
				problems = append(problems, where+pkg+" has no row in Line ceilings")
				continue
			}
			if sign == "-" {
				count = -count
			}
			added[pkg] += count
		}
	}
	for _, pkg := range slices.Sorted(maps.Keys(added)) {
		if ceilings[pkg] == 0 {
			continue
		}
		total := ceilings[pkg] + added[pkg]
		if total <= 0 {
			problems = append(problems, raisesPath+": the raise files lower "+pkg+" to "+strconv.Itoa(total)+" lines, which is no ceiling")
			total = 0
		}
		ceilings[pkg] = total
	}
	return problems
}

// makeRoom is what the sentence for a package over its ceiling says to do.
const makeRoom = ": move how-and-what out of the package before adding core code (docs/contracts/core.md, Line ceilings)"

// overCeiling is the sentence for a package that holds more lines than its
// ceiling: the package, its count and its ceiling.
func overCeiling(pkg string, n, ceiling int) string {
	return pkg + " holds " + strconv.Itoa(n) + " non-test Go lines, " + strconv.Itoa(n-ceiling) +
		" over its ceiling of " + strconv.Itoa(ceiling) + makeRoom
}

// ceilingProblems reads a page's Line ceilings table and its raise files and
// says what is wrong with them, one sentence for each fault, the sentence
// naming the package it is about: a row or a raise line that cannot be read,
// a package over its ceiling (with its count and its ceiling), a row for a
// package that is not there, a package twice, and a package the page names as
// core that has no row. lines is the count of a package's lines, and whether a
// package stands in that directory; it is a parameter so that the refusals can
// be tried against made-up pages and counts.
func ceilingProblems(p ceilingPage, lines func(pkg string) (n int, found bool)) []string {
	ceilings, problems := ceilingRows(p)
	if ceilings == nil {
		return problems
	}
	for _, pkg := range slices.Sorted(maps.Keys(ceilings)) {
		ceiling := ceilings[pkg]
		if ceiling == 0 {
			continue
		}
		n, found := lines(pkg)
		switch {
		case !found:
			problems = append(problems, pkg+" has a row in Line ceilings and no package stands there (renamed or removed?): change the row with it")
		case n > ceiling:
			problems = append(problems, overCeiling(pkg, n, ceiling))
		}
	}
	named, more := corePackagesNamed(p.page)
	problems = append(problems, more...)
	for _, pkg := range slices.Sorted(maps.Keys(named)) {
		if _, ok := ceilings[pkg]; !ok {
			problems = append(problems, pkg+" is named as core by "+named[pkg]+" and has no row in Line ceilings: add one,"+
				" set at the package's lines plus the room that section gives")
		}
	}
	return problems
}

// overMainCeilings says which packages will be over their ceiling once the
// branch is rebased onto its landing base, whose copy of the page and raise
// files base is, point being the branch point's and own the tree's. The lines
// are the tree's and those the base added to the package since the branch
// point (added, negative where it took lines out), and the ceiling is the
// base's with what the branch itself changed of it, own's less point's: the
// lines of its own raise file, which the base does not have yet, or what a
// lowering of its took off. It judges nothing else of the base's copy. A row
// for a package that is not in the tree is skipped, as the base may have added
// the package, and so is a package of the tree with no row, as the branch may
// have added it, and so are the faults of a copy's own, a row that cannot be
// read among them: the branch's own page judges those, as it always did. lines
// is as ceilingProblems has it.
func overMainCeilings(base, point, own ceilingPage, added map[string]int, lines func(pkg string) (n int, found bool)) []string {
	ceilings, _ := ceilingRows(base)
	was, _ := ceilingRows(point)
	is, _ := ceilingRows(own)
	var problems []string
	for _, pkg := range slices.Sorted(maps.Keys(ceilings)) {
		ceiling := ceilings[pkg]
		if ceiling == 0 {
			continue
		}
		n, found := lines(pkg)
		if !found {
			continue
		}
		raised := 0
		if was[pkg] != 0 && is[pkg] != 0 {
			raised = is[pkg] - was[pkg]
		}
		if n+added[pkg] > ceiling+raised {
			problems = append(problems, overRebased(pkg, n, added[pkg], ceiling, raised))
		}
	}
	return problems
}

// overRebased is the sentence for a package that will be over its ceiling once
// rebased: the package, both counts, the tree's and what the base added since
// the branch point, and the ceiling it meets there.
func overRebased(pkg string, n, added, ceiling, raised int) string {
	of := "the base's ceiling of " + strconv.Itoa(ceiling)
	if raised != 0 {
		of = fmt.Sprintf("its ceiling there of %d (the base's %d, and %+d of this branch's)", ceiling+raised, ceiling, raised)
	}
	return fmt.Sprintf("%s holds %d non-test Go lines here and %+d on the base since the branch point, %d once rebased, %d over %s",
		pkg, n, added, n+added, n+added-ceiling-raised, of) + makeRoom
}

// corePackagesNamed returns the packages under internal/ that a page names as
// core, each with the place that names it, so that a package which is core
// by the page's own word cannot go without a ceiling. The page names them in
// two places. The list of what is core, between its lead-in line and the
// how-and-what list's, names files by path (internal/store/carry.go), and the
// package of each path is core. The Core types table names the owning package
// of each core type. A package the how-and-what list names is not read.
func corePackagesNamed(page string) (named map[string]string, problems []string) {
	named = map[string]string{}
	name := func(text, where string) {
		for _, m := range namedPath.FindAllStringSubmatch(text, -1) {
			pkg := m[1]
			if strings.HasSuffix(pkg, ".go") {
				pkg = path.Dir(pkg)
			}
			if _, ok := named[pkg]; !ok {
				named[pkg] = where
			}
		}
	}
	const coreLead, howLead = "\nBy this rule these are core:\n", "\nThese are how-and-what:\n"
	_, rest, _ := strings.Cut(page, coreLead)
	list, _, found := strings.Cut(rest, howLead)
	if found {
		name(list, "the list of what is core")
	} else {
		problems = append(problems, "has no list of what is core: it stands between the lines "+
			strconv.Quote(strings.TrimSpace(coreLead))+" and "+strconv.Quote(strings.TrimSpace(howLead)))
	}
	rows, problem := sectionTable(page, "Core types", []string{"type", "owning package", "what it is"})
	if problem != "" {
		return named, append(problems, problem)
	}
	for i, cells := range rows {
		if len(cells) != 3 {
			problems = append(problems, "Core types row "+strconv.Itoa(i+1)+" has "+strconv.Itoa(len(cells))+" cells, want 3: type | owning package | what it is")
			continue
		}
		name(cells[1], "the Core types table")
	}
	return named, problems
}

const (
	// corePageList names internal/a as core by a file of it.
	corePageList = "- beads (`internal/a/beads.go`)\n"
	// corePageTypes names internal/b as the owning package of a core type, and
	// internal/impl only where a type is implemented, which names no core.
	corePageTypes = "| bead | `internal/a` | a piece of work |\n" +
		"| runner | `internal/b` | how work starts, implemented in `internal/impl` |\n"
)

// corePage is a made-up core.md: the list of what is core, a how-and-what
// list that names internal/e (a package the page does not name as core,
// so needs no row), the Core types table and the Line ceilings rows given,
// followed by a section whose table is no ceiling, which no one reads. The
// refusals of the ceilings are tried on pages it makes, since the real page
// has no fault to show.
func corePage(core, types string, rows ...string) string {
	return "# The core\n\n## What is core\n\nBy this rule these are core:\n\n" + core +
		"\nThese are how-and-what:\n\n- a view (`internal/e/view.go`)\n\n" +
		"## Core types\n\n| type | owning package | what it is |\n|---|---|---|\n" + types +
		"\n## Line ceilings\n\nText.\n\n| package | ceiling | measured |\n|---|---:|---|\n" +
		strings.Join(rows, "\n") + "\n\nText.\n\n## After\n\n| 1 | not a ceiling | |\n"
}

// countsWith is the lines of the made-up packages, those of over in place of
// the ones of counts, as ceilingProblems asks for them.
func countsWith(counts, over map[string]int) func(pkg string) (int, bool) {
	return func(pkg string) (int, bool) {
		if n, ok := over[pkg]; ok {
			return n, true
		}
		n, ok := counts[pkg]
		return n, ok
	}
}

// raiseFiles are raise files of the texts, named yardr-1.md and on.
func raiseFiles(texts ...string) (files []raiseFile) {
	for i, text := range texts {
		files = append(files, raiseFile{name: "yardr-" + strconv.Itoa(i+1) + ".md", text: text})
	}
	return files
}

// wantOneProblem holds that got is no problem where want is none, and one
// problem that says each of want otherwise.
func wantOneProblem(t *testing.T, got, want []string) {
	t.Helper()
	if len(want) == 0 {
		if len(got) != 0 {
			t.Errorf("a right page is refused: %q", got)
		}
		return
	}
	if len(got) != 1 {
		t.Fatalf("a page that is wrong in %q gives %d problems, want one: %q", want, len(got), got)
	}
	for _, part := range want {
		if !strings.Contains(got[0], part) {
			t.Errorf("the problem %q does not say %q", got[0], part)
		}
	}
}

// The refusals fire. Each page below, and each set of raise files after them,
// is right or wrong in one way, and the problem ceilingProblems gives for it
// must name the package and the fault, and be the only one. The pages and the
// counts are made up here because the real page has no fault to show. The rest
// of the test holds what a package's lines are, on a directory built for it.
func TestCoreCeilingsRefuse(t *testing.T) {
	t.Parallel()
	// counts are the lines of the packages that stand in the made-up tree.
	counts := map[string]int{"internal/a": 10, "internal/b": 5, "internal/c": 7}
	const (
		rowA = "| `internal/a` | 10 | 10 lines at abc1234 |"
		rowB = "| `internal/b` | 1,000 | 5 lines at abc1234 |"
	)
	for _, tc := range []struct {
		name   string
		page   string
		counts map[string]int // lines that replace the made-up counts
		want   []string       // parts of the one problem; none means the page is right
	}{
		{"at its ceiling and under it", corePage(corePageList, corePageTypes, rowA, rowB), nil, nil},
		{"a ceiling written without commas", corePage(corePageList, corePageTypes, rowA, rowB, "| `internal/c` | 700 | 7 lines at abc1234 |"), nil, nil},
		{"a package no one names as core", corePage(corePageList, corePageTypes, rowA, rowB, "| `internal/c` | 7 | 7 lines at abc1234 |"), nil, nil},
		{"over its ceiling", corePage(corePageList, corePageTypes, rowA, rowB), map[string]int{"internal/a": 11},
			[]string{"internal/a", "holds 11 non-test Go lines", "1 over its ceiling of 10"}},
		{"far over a ceiling with commas", corePage(corePageList, corePageTypes, rowA, rowB), map[string]int{"internal/b": 1500},
			[]string{"internal/b", "holds 1500 non-test Go lines", "500 over its ceiling of 1000"}},
		{"a package that is not there", corePage(corePageList, corePageTypes, rowA, rowB, "| `internal/gone` | 500 | 0 lines at abc1234 |"), nil,
			[]string{"internal/gone", "no package stands there"}},
		{"a core package of the list with no row", corePage(corePageList, corePageTypes, rowB), nil,
			[]string{"internal/a", "named as core by the list of what is core", "no row"}},
		{"the package of a core type with no row", corePage(corePageList, corePageTypes, rowA), nil,
			[]string{"internal/b", "named as core by the Core types table", "no row"}},
		{"a core directory with no row", corePage("- the pass (`internal/c`)\n"+corePageList, corePageTypes, rowA, rowB), nil,
			[]string{"internal/c", "named as core by the list of what is core", "no row"}},
		{"two rows for one package", corePage(corePageList, corePageTypes, rowA, rowB, rowA), nil, []string{"internal/a", "two rows"}},
		{"a ceiling that is no number", corePage(corePageList, corePageTypes, rowA, rowB, "| `internal/c` | lots | 7 lines at abc1234 |"), nil,
			[]string{"internal/c", "ceiling cell", `"lots"`}},
		{"a ceiling of nothing", corePage(corePageList, corePageTypes, rowA, rowB, "| `internal/c` | 0 | 7 lines at abc1234 |"), nil,
			[]string{"internal/c", "ceiling cell", `"0"`}},
		{"a ceiling with its commas misplaced", corePage(corePageList, corePageTypes, rowA, rowB, "| `internal/c` | 1,00 | 7 lines at abc1234 |"), nil,
			[]string{"internal/c", "ceiling cell", `"1,00"`}},
		{"a ceiling with words", corePage(corePageList, corePageTypes, rowA, rowB, "| `internal/c` | 700 lines | 7 lines at abc1234 |"), nil,
			[]string{"internal/c", "ceiling cell", `"700 lines"`}},
		{"a ceiling too large to count", corePage(corePageList, corePageTypes, rowA, rowB, "| `internal/c` | 99999999999999999999 | 7 lines at abc1234 |"), nil,
			[]string{"internal/c", "ceiling cell", "out of range"}},
		{"a package outside internal", corePage(corePageList, corePageTypes, rowA, rowB, "| `packs` | 700 | 7 lines at abc1234 |"), nil,
			[]string{"row 3: ", "package cell", "`packs`"}},
		{"a package without backticks", corePage(corePageList, corePageTypes, rowA, rowB, "| internal/c | 700 | 7 lines at abc1234 |"), nil,
			[]string{"row 3: ", "package cell", "internal/c"}},
		{"a package path that climbs", corePage(corePageList, corePageTypes, rowA, rowB, "| `internal/../a` | 700 | 7 lines at abc1234 |"), nil,
			[]string{"row 3: ", "package cell"}},
		{"a row of two cells", corePage(corePageList, corePageTypes, rowA, rowB, "| `internal/c` | 700 |"), nil, []string{"row 3: ", "2 cells"}},
		{"a blank measured cell", corePage(corePageList, corePageTypes, rowA, rowB, "| `internal/c` | 700 |  |"), nil,
			[]string{"internal/c", "measured cell is blank"}},
		{"no Line ceilings section", "# The core\n\n## Layers\n\ntext\n", nil, []string{"no ## Line ceilings section"}},
		{"no table row", "# The core\n\n## Line ceilings\n\ntext\n", nil, []string{"no table row"}},
		{"another header", "# The core\n\n## Line ceilings\n\n| package | limit |\n|---|---|\n| `internal/a` | 10 |\n", nil,
			[]string{"header", "| package | ceiling | measured |"}},
		{"no list of what is core", strings.Replace(corePage(corePageList, corePageTypes, rowA, rowB), "By this rule these are core:", "Core:", 1), nil,
			[]string{"no list of what is core", "By this rule these are core:"}},
		{"no Core types section", strings.Replace(corePage(corePageList, corePageTypes, rowA, rowB), "## Core types", "## Types", 1), nil,
			[]string{"no ## Core types section"}},
		{"a Core types row of two cells", corePage(corePageList, corePageTypes+"| flow | `internal/a` |\n", rowA, rowB), nil,
			[]string{"Core types row 3", "2 cells"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := ceilingProblems(ceilingPage{page: tc.page}, countsWith(counts, tc.counts))
			wantOneProblem(t, got, tc.want)
		})
	}

	// The raise files, on the page of rowA and rowB, or of the rows given. Each
	// file is named for the bead that wrote it, and a fault of a line names it.
	const at = "docs/contracts/raises/yardr-1.md line 1: "
	for _, tc := range []struct {
		name   string
		rows   []string // further rows of the page
		raises []string // the text of each raise file, yardr-1.md the first
		counts map[string]int
		want   []string
	}{
		{name: "at a raised ceiling", raises: []string{"`internal/a` +5: ask 1\n"}, counts: map[string]int{"internal/a": 15}},
		{name: "files and lines add up, with blank lines and CR ends",
			raises: []string{"`internal/a` +5: ask 1\r\n\r\n", "`internal/a` +10: ask 2\n`internal/b` +1,000: ask 2"},
			counts: map[string]int{"internal/a": 25, "internal/b": 2000}},
		{name: "over a raised ceiling", raises: []string{"`internal/a` +5: ask 1\n"}, counts: map[string]int{"internal/a": 16},
			want: []string{"internal/a", "holds 16 non-test Go lines", "1 over its ceiling of 15"}},
		{name: "a lowering", raises: []string{"`internal/a` -1: moved out\n"},
			want: []string{"internal/a", "1 over its ceiling of 9"}},
		{name: "a raise of nothing", raises: []string{"`internal/a` +0: ask 1\n"}, want: []string{at, "internal/a", "+0", "raises nothing"}},
		{name: "a lowering of nothing", raises: []string{"`internal/a` -0: ask 1\n"}, want: []string{at, "-0", "raises nothing"}},
		{name: "a line with no grant", raises: []string{"`internal/a` +5:\n"}, want: []string{at, "is not a raise line"}},
		{name: "a line with no sign", raises: []string{"`internal/a` 5: ask 1\n"}, want: []string{at, "is not a raise line"}},
		{name: "a line that is a list item", raises: []string{"- `internal/a` +5: ask 1\n"}, want: []string{at, "is not a raise line"}},
		{name: "a second line that is no line", raises: []string{"`internal/a` +5: ask 1\nand more\n"},
			want: []string{"yardr-1.md line 2: ", `"and more"`}},
		{name: "a number with its commas misplaced", raises: []string{"`internal/a` +1,00: ask 1\n"},
			want: []string{at, "internal/a", `"1,00" is not a whole number`}},
		{name: "a package with no row", raises: []string{"`internal/gone` +5: ask 1\n"},
			want: []string{at, "internal/gone", "has no row in Line ceilings"}},
		{name: "a ceiling lowered to nothing", raises: []string{"`internal/a` -10: ask 1\n"},
			want: []string{raisesPath, "internal/a", "to 0 lines", "no ceiling"}},
		// The row's own fault is the one to tell.
		{name: "a raise of a ceiling that cannot be read", rows: []string{"| `internal/c` | lots | 7 lines at abc1234 |"},
			raises: []string{"`internal/c` +5: ask 1\n"}, want: []string{"internal/c", "ceiling cell", `"lots"`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := ceilingPage{page: corePage(corePageList, corePageTypes, append([]string{rowA, rowB}, tc.rows...)...), raises: raiseFiles(tc.raises...)}
			wantOneProblem(t, ceilingProblems(p, countsWith(counts, tc.counts)), tc.want)
		})
	}

	// What a package's lines are: the non-test .go files directly in its
	// directory, each counted by its newlines as wc -l counts, so that the
	// last line of a file with no newline at its end is not one. A directory
	// with no such file, or none at all, is no package.
	root := t.TempDir()
	for name, body := range map[string]string{
		"p/a.go":          "package p\n\nfunc A() {}\n",
		"p/b.go":          "package p\n\nvar B = 1",
		"p/a_test.go":     "package p\n\nfunc TestA() {}\n",
		"p/notes.txt":     "one\ntwo\n",
		"p/sub/c.go":      "package sub\n",
		"p/testdata/d.go": "package d\n",
		"tests/a_test.go": "package q\n",
		"empty/.keep":     "",
	} {
		full := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		dir   string
		lines int
		found bool
	}{
		{"p", 5, true}, // a.go 3 and b.go 2, not a_test.go, notes.txt or what is under p
		{"p/sub", 1, true},
		{"tests", 0, false},
		{"empty", 0, false},
		{"missing", 0, false},
	} {
		lines, found, err := packageLines(filepath.Join(root, tc.dir))
		if err != nil || lines != tc.lines || found != tc.found {
			t.Errorf("packageLines(%s) = %d, %v, %v; want %d, %v, nil", tc.dir, lines, found, err, tc.lines, tc.found)
		}
	}
	// A read that fails for any reason but a missing directory is no package
	// that is not there: it is an error the test stops on.
	if _, _, err := packageLines(filepath.Join(root, "p", "a.go")); err == nil {
		t.Error("packageLines of a file is no error, so a row naming one would read as a missing package")
	}
}

// A branch is held to the ceilings it will meet once it is rebased onto its
// landing base, and to nothing else of the base's copy (overMainCeilings). A
// tree under the ceiling it branched with is refused when main has lowered it,
// or has added lines to the package that the branch's and its together hold
// over it, and the problem names both counts and the ceiling. The branch's own
// raise file counts on top of the base's ceiling, which does not hold it yet,
// and so do a lowering of its own and the base's raise files. Three things are
// no fault of the branch's: a row of the base's page for a package that is not
// in the tree (the base may have added the package), a package of the tree that
// the base's page has no row for (the branch may have added it), and what is
// wrong with the base's copy itself. The branch's own page judges those, as it
// always did, and the base's does once it has landed. The pages, the raise
// files and the counts are made up, as TestCoreCeilingsRefuse has them.
func TestMainCeilingsRefuse(t *testing.T) {
	t.Parallel()
	// internal/a holds 950 lines, which the page it branched with allows.
	counts := map[string]int{"internal/a": 950, "internal/b": 5, "internal/c": 7}
	rowA := func(ceiling string) string { return "| `internal/a` | " + ceiling + " | 950 lines at abc1234 |" }
	const (
		rowB = "| `internal/b` | 1,000 | 5 lines at abc1234 |"
		rowC = "| `internal/c` | 700 | 7 lines at abc1234 |"
	)
	page := func(rows ...string) string { return corePage(corePageList, corePageTypes, rows...) }
	// The page at the branch point, which is the branch's own unless the case
	// gives another. It has a row for internal/c, which some of the base's
	// pages below lack.
	point := page(rowA("1,000"), rowB, rowC)
	if problems := ceilingProblems(ceilingPage{page: point}, countsWith(counts, nil)); len(problems) != 0 {
		t.Fatalf("the branch's own page is refused: %q", problems)
	}
	for _, tc := range []struct {
		name   string
		main   string         // the base's page, the branch point's when blank
		raises []string       // the base's raise files
		own    string         // the branch's page, the branch point's when blank
		raised []string       // the branch's raise files
		added  map[string]int // the lines the base added since the branch point
		want   [][]string     // parts of each problem, in order; none means the tree is held
	}{
		{name: "over a ceiling main lowered", main: page(rowA("900"), rowB, rowC),
			want: [][]string{{"internal/a", "holds 950 non-test Go lines", "+0 on the base", "50 over the base's ceiling of 900"}}},
		{name: "over the ceilings of two packages", main: page(rowA("900"), "| `internal/b` | 4 | 5 lines at abc1234 |", rowC),
			want: [][]string{{"internal/a", "50 over the base's ceiling of 900"}, {"internal/b", "holds 5 non-test Go lines", "1 over the base's ceiling of 4"}}},
		{name: "under main's ceiling"},
		{name: "at main's ceiling", main: page(rowA("950"), rowB, rowC)},
		{name: "the lines the base added push the branch's over", added: map[string]int{"internal/a": 51},
			want: [][]string{{"internal/a", "holds 950 non-test Go lines", "+51 on the base since the branch point", "1001 once rebased", "1 over the base's ceiling of 1000"}}},
		{name: "lines the base added that fit", added: map[string]int{"internal/a": 50}},
		{name: "lines the base took out make room", main: page(rowA("900"), rowB, rowC), added: map[string]int{"internal/a": -50}},
		{name: "the base's raise files count", main: page(rowA("950"), rowB, rowC), raises: []string{"`internal/a` +50: ask 1\n"},
			added: map[string]int{"internal/a": 50}},
		{name: "the branch's raise counts on the base's ceiling", main: page(rowA("950"), rowB, rowC),
			raised: []string{"`internal/a` +20: ask 2\n"}, added: map[string]int{"internal/a": 20}},
		{name: "over even with the branch's raise", main: page(rowA("950"), rowB, rowC),
			raised: []string{"`internal/a` +20: ask 2\n"}, added: map[string]int{"internal/a": 21},
			want: [][]string{{"internal/a", "971 once rebased", "1 over its ceiling there of 970", "the base's 950, and +20 of this branch's"}}},
		{name: "a cell the branch lowered comes off the base's ceiling", own: page(rowA("950"), rowB, rowC),
			added: map[string]int{"internal/a": 1},
			want:  [][]string{{"internal/a", "951 once rebased", "1 over its ceiling there of 950", "the base's 1000, and -50 of this branch's"}}},
		{name: "a row of main's page for a package that is not in the tree", main: page(rowA("1,000"), rowB, rowC, "| `internal/new` | 10 | 0 lines at abc1234 |"),
			added: map[string]int{"internal/new": 20}},
		{name: "a package of the tree that main's page has no row for", main: page(rowA("1,000"), rowB)},
		// What is wrong with the base's copy is for the branch's own page to
		// say, once the base's has landed: a ceiling that cannot be read is
		// no ceiling of nothing for the tree to stand over, a table that
		// cannot be found holds no tree to any, and a raise line that cannot
		// be read raises nothing.
		{name: "a ceiling of main's page that cannot be read", main: page(rowA("lots"), rowB, rowC)},
		{name: "a main page with no Line ceilings", main: "# The core\n\n## Layers\n\ntext\n"},
		{name: "a raise line of main's that cannot be read", raises: []string{"more\n"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := ceilingPage{page: cmp.Or(tc.main, point), raises: raiseFiles(tc.raises...)}
			own := ceilingPage{page: cmp.Or(tc.own, point), raises: raiseFiles(tc.raised...)}
			got := overMainCeilings(base, ceilingPage{page: point}, own, tc.added, countsWith(counts, nil))
			if len(got) != len(tc.want) {
				t.Fatalf("%d problems, want %d: %q", len(got), len(tc.want), got)
			}
			for i, parts := range tc.want {
				for _, part := range parts {
					if !strings.Contains(got[i], part) {
						t.Errorf("the problem %q does not say %q", got[i], part)
					}
				}
			}
		})
	}
}

// Two beads that raise the same packages, each from the same commit, merge with
// no conflict, since each writes a file of its own, and the ceiling read after
// is the sum of both, which an edit of the table's one row would not give.
func TestCeilingRaisesMergeWithoutConflict(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeFile(t, dir, "docs/contracts/core.md", corePage(corePageList, corePageTypes,
		"| `internal/store` | 1,000 | 990 lines at abc1234 |", "| `internal/dispatch` | 500 | 490 lines at abc1234 |"))
	commitBase(t, dir)
	for _, bead := range []string{"yardr-1", "yardr-2"} {
		gitT(t, dir, "checkout", "-q", "-b", bead, "main")
		writeFile(t, dir, raisesPath+bead+".md", "`internal/store` +40: ask 1\n`internal/dispatch` +10: ask 1\n")
		gitT(t, dir, "add", "-A")
		gitT(t, dir, "commit", "-q", "-m", bead)
	}
	gitT(t, dir, "checkout", "-q", "main")
	// gitT fails the test on a conflict.
	gitT(t, dir, "merge", "-q", "--no-ff", "-m", "one", "yardr-1")
	gitT(t, dir, "merge", "-q", "--no-ff", "-m", "two", "yardr-2")
	p, err := readCeilingPage(filepath.Join(dir, "docs", "contracts"))
	if err != nil {
		t.Fatal(err)
	}
	ceilings, problems := ceilingRows(p)
	if want := map[string]int{"internal/store": 1080, "internal/dispatch": 520}; !maps.Equal(ceilings, want) || len(problems) != 0 {
		t.Errorf("the merged ceilings are %v with problems %q, want %v and none", ceilings, problems, want)
	}
}
