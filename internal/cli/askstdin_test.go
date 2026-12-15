package cli

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"yardr.dev/yardr/internal/store"
)

// An ask on stdin is one of two forms by its first line: labeled when that
// line starts with a label, else a question with its context lines after it.
// The two are never mixed, a field is one line, and a refusal says where.
func TestParseAskStdin(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, in string
		want     askStdin
	}{
		{"a question and its context", "Move them now?\n64 links still point at the old source.\nThe move was tested on a copy.\n",
			askStdin{question: "Move them now?", context: []string{"64 links still point at the old source.", "The move was tested on a copy."}}},
		{"blank lines and indentation are skipped", "\n  Move them now?\n\n    C:\\yard and http://old.example are context, since only a letter, a colon and a space is a label.\n",
			askStdin{question: "Move them now?", context: []string{"C:\\yard and http://old.example are context, since only a letter, a colon and a space is a label."}}},
		{"a question alone", "Move them now?", askStdin{question: "Move them now?"}},
		{"every label", "Q: Move them now?\nC: 64 links still point at the old source.\nC: The move was tested on a copy.\nO: Move them now: all 64 links move tonight\nO: After Friday: keep the old source\nW: the test passed\nR: depot test web\nT: go test ./...\n",
			askStdin{question: "Move them now?", context: []string{"64 links still point at the old source.", "The move was tested on a copy."},
				options: []string{"Move them now: all 64 links move tonight", "After Friday: keep the old source"},
				why:     "the test passed", run: "depot test web", runTest: "go test ./..."}},
		{"labels in any order", "C: why.\nW: because\nQ: Go?\n", askStdin{question: "Go?", context: []string{"why."}, why: "because"}},
		{"a label's text keeps its colons", "Q: Rename 'depot'? Yes: no\nO: Keep: it\n", askStdin{question: "Rename 'depot'? Yes: no", options: []string{"Keep: it"}}},
		{"says and makes lines in order", "Q: Replace the hook?\nC: why.\nR: hook add linear --source linear\nS: action=opened event=issues -> done\nS: action=closed event=issues -> changes\nM: action=opened event=issues -> task:new\n",
			askStdin{question: "Replace the hook?", context: []string{"why."}, run: "hook add linear --source linear",
				says:  []string{"action=opened event=issues -> done", "action=closed event=issues -> changes"},
				makes: []string{"action=opened event=issues -> task:new"}}},
		{"flow lines in order", "Q: Set the flow?\nC: the line changes\nR: flow set code\nF: in -> work\nF: work -> done\nF: done terminal\n",
			askStdin{question: "Set the flow?", context: []string{"the line changes"}, run: "flow set code",
				flowLines: []string{"in -> work", "work -> done", "done terminal"}}},
		{"general words in order", "Q: Run it?\nC: why.\nG: bead\nG: create\nG: hello there\n",
			askStdin{question: "Run it?", context: []string{"why."}, general: []string{"bead", "create", "hello there"}}},
		{"shell line and directory", "Q: Set aside stray edits?\nC: The builder says its harness refused git stash.\nD: /home/ada/.yardr/worktrees/webapp/yardr-ab12\nX: git stash push --include-untracked -m 'yardr-ab12: stray edits'\n",
			askStdin{question: "Set aside stray edits?", context: []string{"The builder says its harness refused git stash."},
				runDir: "/home/ada/.yardr/worktrees/webapp/yardr-ab12", runShell: "git stash push --include-untracked -m 'yardr-ab12: stray edits'"}},
	} {
		got, err := parseAskStdin(tc.in)
		if err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: parseAskStdin(%q) = %+v, %v, want %+v", tc.name, tc.in, got, err, tc.want)
		}
	}
	flowAsk, err := parseAskStdin("Q: Set the flow?\nC: the line changes\nR: flow set code\nF: in -> work\nF: work -> done\nF: done terminal\n")
	if err != nil {
		t.Fatal(err)
	}
	run, err := askRunCarried(flowAsk.run, nil, "", false, "", false, nil, nil, "", false, flowAsk.flowLines)
	if err != nil || run.Flow != "in -> work\nwork -> done\ndone terminal" {
		t.Errorf("flow lines carried as %+v, %v, want their ordered lines", run, err)
	}
	if _, err := askRunCarried(flowAsk.run, nil, "", false, "", false, nil, nil, "code.flow", true, flowAsk.flowLines); err == nil ||
		!strings.Contains(err.Error(), "one of the two") {
		t.Errorf("a flow file and F: lines together = %v, want one of the two", err)
	}

	// A refusal names what is wrong and where; the ones about the form also
	// name the labels, so that a person who read no help is told what to
	// write.
	for _, tc := range []struct {
		name, in, want string
		labels         bool
	}{
		{"nothing", "", "stdin gave no question, so nothing was asked", false},
		{"only white space", " \n\t\n", "stdin gave no question", false},
		{"a line with no label after a labeled one", "Q: Go?\nC: why.\nand some more of it", "stdin line 3 has no label", true},
		{"a wrapped field", "Q: Go?\n  and on\nC: why.", "stdin line 2 has no label", true},
		{"a labeled line after an unlabeled one", "Go?\nwhy.\nC: and why", "stdin line 3 starts with the label C:", true},
		{"an unknown label", "Q: Go?\nZ: why.", "stdin line 2 has the label Z:, which is none of them", true},
		{"a lower case label", "q: Go?", "stdin line 1 has the label q:", true},
		{"a label with no words", "Q: Go?\nC:", "stdin line 2 is C: with no words after it", true},
		{"a question with no words", "Q:\nC: why.", "stdin line 1 is Q: with no words after it", true},
		{"two questions", "Q: Go?\nC: why.\nQ: Or not?", "the label Q: on lines 1 and 3", false},
		{"two whys", "Q: Go?\nW: a\nW: b", "the label W: on lines 2 and 3", false},
		{"two commands", "Q: Go?\nR: a\nR: b", "the label R: on lines 2 and 3", false},
		{"two tests", "Q: Go?\nR: depot test web\nT: a\nT: b", "the label T: on lines 3 and 4", false},
		{"no question", "C: why.\nO: Go: it goes", "no Q: line", true},
		{"a test with no command", "Q: Go?\nC: why.\nT: go test ./...", "T: with no R: after it", false},
		{"a says line with no command", "Q: Go?\nC: why.\nS: action=opened event=issues -> done\n", "S: with no R: after it", false},
		{"a makes line with no command", "Q: Go?\nC: why.\nM: action=opened event=issues -> task:new\n", "M: with no R: after it", false},
		{"a flow line with no command", "Q: Go?\nC: why.\nF: in -> work\n", "F: with no R: after it", false},
		{"a cmd with no command", "Q: Go?\nC: why.\nE: a b\n", "E: with no R: after it", false},
		{"a command and its words", "Q: Go?\nR: up\nG: bead\n", "R: and G:", false},
		{"two shell lines", "Q: Go?\nC: why.\nD: /yard\nX: pwd\nX: ls\n", "the label X: on lines 4 and 5", false},
		{"two shell directories", "Q: Go?\nC: why.\nD: /yard\nD: /other\nX: pwd\n", "the label D: on lines 3 and 4", false},
		{"shell line without directory", "Q: Go?\nC: why.\nX: git stash\n", "X: with no D:", false},
		{"shell directory without line", "Q: Go?\nC: why.\nD: /yard/work\n", "D: with no X:", false},
		{"shell line with R:", "Q: Go?\nC: why.\nR: up\nX: git stash\n", "R: and X:", false},
		{"shell directory with R:", "Q: Go?\nC: why.\nR: up\nD: /yard/work\n", "R: and D:", false},
		{"shell pair with R:", "Q: Go?\nC: why.\nR: up\nD: /yard/work\nX: git stash\n", "R: and X: and D:", false},
		{"shell line with G:", "Q: Go?\nC: why.\nG: bead\nX: git stash\n", "G: and X:", false},
		{"shell directory with G:", "Q: Go?\nC: why.\nG: bead\nD: /yard/work\n", "G: and D:", false},
		{"shell line with T:", "Q: Go?\nC: why.\nT: go test ./...\nX: git stash\n", "T: and X:", false},
		{"shell directory with T:", "Q: Go?\nC: why.\nT: go test ./...\nD: /yard/work\n", "T: and D:", false},
	} {
		_, err := parseAskStdin(tc.in)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: parseAskStdin(%q) = %v, want %q", tc.name, tc.in, err, tc.want)
			continue
		}
		if tc.labels && !strings.Contains(err.Error(), "Q: the question, C: a line of context") {
			t.Errorf("%s: %v names no labels", tc.name, err)
		}
	}
}

// testBeadAskStdin is a step of TestBeadAsk: an ask on stdin stores what the
// flags would have, refuses text flags beside -, and leaves secret values
// out of stdin.
func testBeadAskStdin(t *testing.T) {
	t.Helper()
	st, ctx, id := askYard(t)
	a := &app{st: st, actor: "yardmaster"}
	ask := func(stdin string, args ...string) (string, error) {
		t.Helper()
		c := a.beadCmd()
		c.SetIn(strings.NewReader(stdin))
		return run(t, c, append([]string{"ask"}, args...)...)
	}
	notes := func() []store.Note {
		t.Helper()
		n, err := st.Notes(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}

	// The flags' ask, then the same ask on stdin in both forms: the notes
	// hold one text.
	if _, err := run(t, a.beadCmd(), askArgs(id)...); err != nil {
		t.Fatal(err)
	}
	if _, err := ask("Move the links now?\n64 links still point at the old source.\nThe move was tested on a copy and passed.\n", id, "-"); err != nil {
		t.Fatalf("an unlabeled ask: %v", err)
	}
	out, err := ask("Q: Move the links now?\nC: 64 links still point at the old source.\nC: The move was tested on a copy and passed.\n"+
		"O: Move them now: all 64 links move tonight\nO: After Friday: keep the old source\nW: the test passed\n", id, "-", "--recommend", "1")
	if err != nil {
		t.Fatalf("a labeled ask: %v", err)
	}
	for _, want := range []string{
		"ask 3 · open", "to mckean", "asked by yardmaster", "Move the links now?",
		"1. Move them now - all 64 links move tonight (recommended: the test passed)",
		"3. You decide - leave it to yardmaster",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the labeled ask printed no %q:\n%s", want, out)
		}
	}
	got := notes()
	if len(got) != 3 || got[2].Text != got[0].Text {
		t.Fatalf("the ask on stdin is not the ask of the flags:\n%+v", got)
	}
	if got[1].Text == got[0].Text || !strings.Contains(got[1].Text, `"question":"Move the links now?"`) || strings.Contains(got[1].Text, `"options"`) {
		t.Fatalf("the unlabeled ask = %s", got[1].Text)
	}
	out, err = ask("Q: When is dinner?\nC: The table is ready.\nO: 19:00: dinner at 19:30\n", id, "-")
	if err != nil {
		t.Fatalf("a colon in an option label: %v", err)
	}
	if !strings.Contains(out, "1. 19:00 - dinner at 19:30") {
		t.Errorf("the colon option printed:\n%s", out)
	}
	if _, err := ask("Q: When is dinner?\nC: The table is ready.\nO: Dinner without a separator\n", id, "-"); err == nil ||
		!strings.Contains(err.Error(), "option \"Dinner without a separator\": want <label>: <consequence>, a colon and a space after the label") {
		t.Errorf("an option without \": \": %v", err)
	}

	oldFlow, err := store.ParseFlow("in -> done\ndone terminal\n")
	if err != nil {
		t.Fatal(err)
	}
	oldFlow.Name = "code"
	if _, err := st.PutFlow(ctx, *oldFlow, "mckean"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.PutCrew(ctx, store.CrewMember{Name: "yardmaster", Runner: "herdr", Dir: "/yard"}, "mckean"); err != nil {
		t.Fatal(err)
	}
	if _, err := ask("Q: Set the flow?\nC: the line changes\nR: flow set code\nF: in -> work\nF: work -> done\nF: done terminal\n", id, "-"); err != nil {
		t.Fatalf("a flow set ask on stdin: %v", err)
	}
	got = notes()
	flowAskRun, err := askedRun(ctx, st, id, got[len(got)-1].Seq)
	if err != nil || flowAskRun.Flow != "in -> work\nwork -> done\ndone terminal" {
		t.Fatalf("the flow set ask carries %+v, %v", flowAskRun, err)
	}

	// --several and a list for --recommend go beside -, as --recommend does:
	// the one W: line is the why of every option it names.
	out, err = ask("Q: Which findings get fixed?\nC: The review found three.\nO: The race: fixed here\nO: The stale comment: left alone\nO: The slow test: fixed here\nW: both sit in the changed code\n",
		id, "-", "--several", "--recommend", "1,3")
	if err != nil {
		t.Fatalf("a several ask on stdin: %v", err)
	}
	if strings.Count(out, "(recommended: both sit in the changed code)") != 2 || !strings.Contains(out, "pick one or more:") {
		t.Errorf("the several ask on stdin printed:\n%s", out)
	}
	got = notes()
	if last := got[len(got)-1].Text; !strings.Contains(last, `"several":true`) || !strings.Contains(last, `"recommended":[1,3]`) || !strings.Contains(last, `"recommend":1`) {
		t.Errorf("the several ask on stdin is stored as %s", last)
	}

	// --default and --by name no prose, so they go beside - too.
	if err := st.SetSetting(ctx, store.AskDefaultsSetting, "on", "mckean"); err != nil {
		t.Fatal(err)
	}
	out, err = ask("Q: Which name?\nC: Both read well.\nO: --keep: as the other flags\nO: --retain: as the docs\n", id, "-", "--default", "2", "--by", "4h")
	if err != nil || !strings.Contains(out, "takes 2 (--retain)") {
		t.Fatalf("an ask with a default on stdin (%v):\n%s", err, out)
	}
	got = notes()
	if last := got[len(got)-1].Text; !strings.Contains(last, `"default":[2]`) || !strings.Contains(last, `"by":"`) {
		t.Errorf("the ask with a default on stdin is stored as %s", last)
	}

	flowPath := filepath.Join(t.TempDir(), "code.flow")
	const flowText = "in -> work\nwork -> done\ndone terminal\n"
	if err := os.WriteFile(flowPath, []byte(flowText), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ask("", id, "Set the flow from a file?", "--context", "the line changes", "--run", "flow set code", "--run-flow", flowPath); err != nil {
		t.Fatalf("a flow set ask from a file: %v", err)
	}
	got = notes()
	flowAskRun, err = askedRun(ctx, st, id, got[len(got)-1].Seq)
	if err != nil || flowAskRun.Flow != flowText {
		t.Fatalf("the flow set file ask carries %+v, %v", flowAskRun, err)
	}

	// A file is no prose, so --run-flow goes beside an ask on stdin as --run-role
	// does; F: lines are the other way to carry a flow, and the two are refused
	// together.
	if _, err := ask("Q: Set the flow from a file?\nC: the line changes\nR: flow set code\n", id, "-", "--run-flow", flowPath); err != nil {
		t.Fatalf("a flow set ask on stdin beside --run-flow: %v", err)
	}
	got = notes()
	if flowAskRun, err = askedRun(ctx, st, id, got[len(got)-1].Seq); err != nil || flowAskRun.Flow != flowText {
		t.Fatalf("the flow set ask on stdin beside --run-flow carries %+v, %v", flowAskRun, err)
	}
	if _, err := ask("Q: Set the flow?\nC: the line changes\nR: flow set code\nF: in -> done\n", id, "-", "--run-flow", flowPath); err == nil ||
		!strings.Contains(err.Error(), "--run-flow reads a flow file and --run-flow-line gives its lines: one of the two") {
		t.Errorf("a file and F: lines = %v", err)
	}

	// Flags that name no prose go beside it, as ever.
	if out, err := ask("Go?\nwhy.\n", id, "-", "--to", "ada"); err != nil || !strings.Contains(out, "to ada") {
		t.Fatalf("an ask to ada on stdin: %v\n%s", err, out)
	}

	// With -, no text is a flag's: each is refused, in words, and nothing is
	// stored.
	before := len(notes())
	for _, flag := range [][]string{{"--context", "why."}, {"--option", "Go: it goes"}, {"--why", "because"}, {"--run", "settings set max_sessions 20"}, {"--run-word", "bead"}, {"--run-shell", "git stash"}, {"--run-dir", "/yard/work"}, {"--run-test", "go test ./..."}, {"--run-cmd", "a b"}, {"--run-says", "action=opened event=issues -> done"}, {"--run-makes", "action=opened event=issues -> task:new"}} {
		if _, err := ask("Go?\nwhy.\n", append([]string{id, "-"}, flag...)...); err == nil ||
			!strings.Contains(err.Error(), "with -, put every text on stdin: "+flag[0]+" is given beside it") {
			t.Errorf("- with %s = %v", flag[0], err)
		}
	}
	for _, tc := range []struct{ name, in, want string }{
		{"nothing on stdin", "", "stdin gave no question"},
		{"a mix of forms", "Go?\nC: why.\n", "stdin line 2 starts with the label C:"},
		{"an unknown label", "Q: Go?\nC: why.\nZ: more.\n", "stdin line 3 has the label Z:"},
		{"a label with no words", "Q: Go?\nC: why.\nW:\n", "stdin line 3 is W: with no words after it"},
		{"a test with no command", "Q: Go?\nC: why.\nT: go test ./...\n", "T: with no R:"},
		{"a cmd with no command", "Q: Go?\nC: why.\nE: a b\n", "E: with no R:"},
		{"no context", "Go?\n", "an ask needs context"},
	} {
		if _, err := ask(tc.in, id, "-"); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want %q", tc.name, err, tc.want)
		}
	}
	if len(notes()) != before {
		t.Fatalf("a refused ask left notes: %+v", notes()[before:])
	}

	// A secret flag names a source, a user, a crew member or a login, and
	// never reads stdin: its - is the name, so that nothing of a secret is in
	// the shell's history, and the answer to a secret ask is typed at a
	// terminal, never an argument. The question is typed here, so that any
	// stdin read would be a flag's.
	// A general ask on stdin files its words in order, as the flags
	// would: the yardmaster's card for a command with its space whole.
	if err := st.SetSetting(ctx, store.GeneralCardsSetting, "true", "mckean"); err != nil {
		t.Fatal(err)
	}
	out, err = ask("Q: Make the group?\nC: no card carries its args.\nG: group\nG: set\nG: builders\nG: args=--do it\n", id, "-")
	if err != nil {
		t.Fatalf("a general ask on stdin: %v\n%s", err, out)
	}
	all := notes()
	stored, err := askedRun(ctx, st, id, all[len(all)-1].Seq)
	if err != nil {
		t.Fatal(err)
	}
	if got := stored.General; len(got) != 4 || got[3] != "args=--do it" {
		t.Errorf("the general ask on stdin stores %v, want the words in order with the last whole", got)
	}

	// A cmd of several words filed as a general ask is not read as the group
	// set card, and its last word is the whole of the cmd.
	out, err = ask("Q: May the assembly run its stage with --squash?\nC: Its command takes a flag, and no group set card carries two words.\nG: group\nG: set\nG: assembly\nG: cmd=scripts/assemble --squash\n", id, "-")
	if err != nil {
		t.Fatalf("a general ask for a cmd of several words: %v\n%s", err, out)
	}
	all = notes()
	if stored, err = askedRun(ctx, st, id, all[len(all)-1].Seq); err != nil {
		t.Fatal(err)
	}
	if got := stored.General; len(got) != 4 || got[3] != "cmd=scripts/assemble --squash" {
		t.Errorf("the general ask for a cmd of several words stores %v, want its last word whole", got)
	}
	// The group set card carries it beside the command instead, whole, from
	// E: on stdin or --run-cmd.
	if err := st.PutGroup(ctx, store.Group{Name: "assembly", Runner: "exec", Limit: 1, Config: map[string]any{"cmd": "scripts/assemble"}}, "mckean"); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"-"}, {"May the assembly squash?", "--context", "why.", "--run", "group set assembly", "--run-cmd", "scripts/assemble --squash"}} {
		if out, err = ask("Q: May the assembly squash?\nC: why.\nR: group set assembly\nE: scripts/assemble --squash\n", append([]string{id}, args...)...); err != nil {
			t.Fatalf("a group set ask with its cmd beside it (%s): %v\n%s", args[0], err, out)
		}
		all = notes()
		if stored, err = askedRun(ctx, st, id, all[len(all)-1].Seq); err != nil || stored.Cmd != "scripts/assemble --squash" || stored.Command() != "yardr group set assembly 'cmd=scripts/assemble --squash'" {
			t.Errorf("the group set ask with its cmd beside it (%s) stores %+v, %v", args[0], stored, err)
		}
	}
	if _, err := ask("", id, "Go?", "--context", "why.", "--run", "group rm assembly", "--run-cmd", "a b"); err == nil || !strings.Contains(err.Error(), "--run-cmd is the cmd the run ask group set <name> or group add <name> ... carries") {
		t.Errorf("--run-cmd beside another command = %v", err)
	}

	// A shell card files the same AskRun through --run-shell/--run-dir and
	// through X:/D: on stdin, once shell_cards stands true.
	if err := st.SetSetting(ctx, store.ShellCardsSetting, "true", "mckean"); err != nil {
		t.Fatal(err)
	}
	const shellDir = "/home/ada/.yardr/worktrees/webapp/yardr-ab12"
	const shellLine = "git stash push --include-untracked -m 'yardr-ab12: stray edits'"
	out, err = run(t, a.beadCmd(), "ask", id, "Set aside the uncommitted files?",
		"--context", "The builder says its harness refused git stash here.",
		"--run-dir", shellDir, "--run-shell", shellLine)
	if err != nil {
		t.Fatalf("a shell card by flags: %v\n%s", err, out)
	}
	if !strings.Contains(out, "cd "+shellDir+" && "+shellLine) {
		t.Errorf("shell card by flags printed:\n%s", out)
	}
	all = notes()
	byFlags, err := askedRun(ctx, st, id, all[len(all)-1].Seq)
	if err != nil {
		t.Fatal(err)
	}
	if !byFlags.Shell || !reflect.DeepEqual(byFlags.General, []string{shellDir, shellLine}) {
		t.Errorf("shell card by flags stored %+v, want Shell=true and General=[%q %q]", byFlags, shellDir, shellLine)
	}
	out, err = ask("Q: Set aside the uncommitted files?\nC: The builder says its harness refused git stash here.\nD: "+shellDir+"\nX: "+shellLine+"\n", id, "-")
	if err != nil {
		t.Fatalf("a shell card on stdin: %v\n%s", err, out)
	}
	all = notes()
	byStdin, err := askedRun(ctx, st, id, all[len(all)-1].Seq)
	if err != nil {
		t.Fatal(err)
	}
	if !byStdin.Shell || !reflect.DeepEqual(byStdin.General, byFlags.General) {
		t.Errorf("shell card on stdin stored %+v, want same as flags %+v", byStdin, byFlags)
	}

	const unread = "a question\nand a line of context\n"
	for _, flag := range [][]string{{"--secret", "-"}, {"--secret", "-", "--for-user", "-"}, {"--secret", "-", "--for-crew", "-"}, {"--secret", "-", "--as", "-"}, {"--secret-login", "-"}, {"--secret-hook", "-", "--source", "-"}} {
		in := strings.NewReader(unread)
		c := a.beadCmd()
		c.SetIn(in)
		if _, err := run(t, c, append([]string{"ask", id, "The key?", "--context", "where to get it."}, flag...)...); err != nil && strings.Contains(err.Error(), "stdin") {
			t.Errorf("ask %v = %v, want no word of stdin", flag, err)
		}
		if in.Len() != len(unread) {
			t.Errorf("ask %v read stdin", flag)
		}
	}

}

// Run ask flags keep their forms distinct, refuse clashes, and are named in
// the help with their stdin labels and settings.
func TestBeadAskRunWord(t *testing.T) {
	t.Parallel()
	got, err := askRunCarried("", []string{"group", "set", "builders", "args=--do it"}, "", false, "", false, nil, nil, "", false, nil)
	if err != nil || got.Argv != nil || len(got.General) != 4 || got.General[3] != "args=--do it" {
		t.Errorf("askRunCarried words = %+v, %v, want them in order as General alone", got, err)
	}
	if _, err := askRunCarried("up", []string{"up"}, "", false, "", false, nil, nil, "", false, nil); err == nil ||
		!strings.Contains(err.Error(), "one of the two") {
		t.Errorf("askRunCarried with both forms = %v, want one of the two", err)
	}
	a := &app{}
	help, _, err := a.beadCmd().Find([]string{"ask"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"--run-word", "G: one verbatim word", "general_cards", "--run-shell", "--run-dir", "X:", "D:", "shell_cards"} {
		if !strings.Contains(help.Long, want) {
			t.Errorf("yardr bead ask --help does not name %q", want)
		}
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"ask", "yardr-x", "Run it?", "--context", "c", "--run", "up", "--run-word", "up"}, "one of the two"},
		{[]string{"ask", "yardr-x", "Run it?", "--context", "c", "--run-word", "up", "--run-test", "go test ./..."}, "go beside --run"},
		{[]string{"ask", "yardr-x", "Run it?", "--context", "c", "--run-word", "up", "--run-says", "a -> b"}, "go beside --run"},
	} {
		if _, err := run(t, a.beadCmd(), tc.args...); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("bead ask %v = %v, want %q", tc.args, err, tc.want)
		}
	}
	base := []string{"ask", "yardr-x", "Run it?", "--context", "c"}
	for _, tc := range []struct {
		name string
		more []string
		want string
	}{
		{"--run-shell alone", []string{"--run-shell", "git stash"}, "--run-shell needs --run-dir"},
		{"--run-dir alone", []string{"--run-dir", "/yard/work"}, "--run-dir names the directory"},
	} {
		if _, err := run(t, a.beadCmd(), append(append([]string(nil), base...), tc.more...)...); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want %q", tc.name, err, tc.want)
		}
	}
	otherFlags := []struct {
		flag []string
		want string
	}{
		{[]string{"--run", "up"}, "one of the two"},
		{[]string{"--run-word", "up"}, "one of the two"},
		{[]string{"--run-test", "go test ./..."}, "go beside --run"},
		{[]string{"--run-role", "/tmp/role.md"}, "go beside --run"},
		{[]string{"--run-says", "a -> b"}, "go beside --run"},
		{[]string{"--run-makes", "a -> task:new"}, "go beside --run"},
		{[]string{"--run-flow", "/tmp/a.flow"}, "go beside --run"},
		{[]string{"--run-flow-line", "in -> done"}, "go beside --run"},
		{[]string{"--depot-push", "webapp"}, "one of the two"},
		{[]string{"--depot-push-off", "webapp"}, "one of the two"},
		{[]string{"--secret", "crm"}, "one of the two"},
		{[]string{"--secret-login", "claude-1"}, "one of the two"},
		{[]string{"--secret-hook", "gh", "--source", "gh"}, "one of the two"},
	}
	shellForms := [][]string{
		{"--run-shell", "git stash"},
		{"--run-dir", "/yard/work"},
		{"--run-shell", "git stash", "--run-dir", "/yard/work"},
	}
	for _, sf := range shellForms {
		for _, of := range otherFlags {
			args := append(append(append([]string(nil), base...), sf...), of.flag...)
			if _, err := run(t, a.beadCmd(), args...); err == nil || !strings.Contains(err.Error(), of.want) {
				t.Errorf("bead ask %v %v = %v, want %q", sf, of.flag, err, of.want)
			}
		}
	}
}

// The help of yardr bead ask says who may file a run ask: a crew member or a
// user of the yard, which --actor names and does not make, and not one who
// may run the command themselves. Without it a person learns each rule from
// a refusal, after the ask is typed. The phrases pinned are the store's own
// words for the two refusals and the flag's rule; the help is read as words,
// so a reflowed paragraph passes, and the wording around them is free.
func TestBeadAskHelpSaysWhoMayFileARunAsk(t *testing.T) {
	t.Parallel()
	help, _, err := (&app{}).beadCmd().Find([]string{"ask"})
	if err != nil {
		t.Fatal(err)
	}
	words := strings.Join(strings.Fields(help.Long), " ")
	for _, want := range []string{
		"proposed by a crew member or a user of the yard",
		"--actor only names who is asking",
		"needs no approval: run it yourself",
	} {
		if !strings.Contains(words, want) {
			t.Errorf("yardr bead ask --help does not say %q", want)
		}
	}
}
