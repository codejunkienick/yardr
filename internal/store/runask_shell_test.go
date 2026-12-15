package store

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// shellYard is a list yard with shell cards on, set true by the operator
// in a terminal.
func shellYard(t *testing.T) *askYard {
	t.Helper()
	y := listYard(t)
	if err := y.SetSetting(y.ctx, ShellCardsSetting, "true", "mckean"); err != nil {
		t.Fatal(err)
	}
	return y
}

func shellAsk(dir, line string) Ask {
	return Ask{Question: "Set the files aside?", To: "mckean", Context: []string{"the builder's harness refused git stash"},
		Run: &AskRun{General: []string{dir, line}, Shell: true}}
}

// A shell card files only while the switch stands true, only by the
// yardmaster and only for the operator, with two words that the card can
// show whole and that name one place; the general card's own switch does
// not reach it, nor its does the general card's.
func TestShellAskRefusals(t *testing.T) {
	t.Parallel()
	fresh := listYard(t)
	generalRefused(t, fresh, shellAsk("/yard/work", "git stash"), "yardmaster", "shell cards are off")
	off := shellYard(t)
	if err := off.SetSetting(off.ctx, ShellCardsSetting, "false", "mckean"); err != nil {
		t.Fatal(err)
	}
	generalRefused(t, off, shellAsk("/yard/work", "git stash"), "yardmaster", "shell cards are off")

	y := shellYard(t)
	if _, err := y.PutCrew(y.ctx, CrewMember{Name: "helper", Runner: "herdr", Dir: "/yard"}, "mckean"); err != nil {
		t.Fatal(err)
	}
	generalRefused(t, y, shellAsk("/yard/work", "git stash"), "helper", "yardmaster's")
	generalRefused(t, y, shellAsk("/yard/work", "git stash"), "nobody-here", "crew member or a user")
	toAda := shellAsk("/yard/work", "git stash")
	toAda.To = "ada"
	generalRefused(t, y, toAda, "yardmaster", "to approve")
	const form = "a shell card carries two words"
	for _, tc := range []struct {
		name  string
		words []string
	}{
		{"an empty line", []string{"/yard/work", ""}},
		{"a blank line", []string{"/yard/work", "  "}},
		{"a newline in the line", []string{"/yard/work", "git stash\nrm -rf ~"}},
		{"a control character in the line", []string{"/yard/work", "git stash\x1b[2K"}},
		{"a bidi mark the card would not draw", []string{"/yard/work", "echo \u202eok"}},
		{"bad UTF-8 the card would not draw", []string{"/yard/work", "echo \xffok"}},
		{"a control character in the directory", []string{"/yard/wo\trk", "git stash"}},
		{"a line over 4096 bytes", []string{"/yard/work", strings.Repeat("a", MaxRunDepotTest+1)}},
		{"a relative directory", []string{"yard/work", "git stash"}},
		{"an unclean directory", []string{"/yard/../work", "git stash"}},
		{"a directory with a trailing slash", []string{"/yard/work/", "git stash"}},
		{"no directory", []string{"", "git stash"}},
		{"one word", []string{"/yard/work"}},
		{"three words", []string{"/yard/work", "git", "stash"}},
		{"no words", nil},
	} {
		ask := shellAsk("", "")
		ask.Run.General = tc.words
		if tc.words == nil {
			ask.Run.General = []string{}
		}
		if _, err := y.AddAsk(y.ctx, y.bead, ask, "yardmaster"); err == nil || !strings.Contains(err.Error(), form) {
			t.Errorf("%s: AddAsk = %v, want the form refusal", tc.name, err)
		}
	}

	// Each switch is its own: general_cards off refuses no shell card,
	// and shell_cards on lets no general card through.
	if err := y.SetSetting(y.ctx, GeneralCardsSetting, "false", "mckean"); err != nil {
		t.Fatal(err)
	}
	if seq := y.ask(t, shellAsk("/yard/work", "git stash"), "yardmaster"); !y.asked(t, seq).Ask.Run.Shell {
		t.Error("general_cards off refused a shell card")
	}
	generalRefused(t, y, generalAsk("bead", "create", "x"), "yardmaster", "turned them off")
	// No run ask turns the switch on: it is the operator's alone.
	generalRefused(t, y, listAsk("mckean", "settings", "set", ShellCardsSetting, "true"), "yardmaster", "alone")
}

// A shell card stores its two words whole as Argv and General with the
// mark, and nothing the writer sent beside them: no follows, no sentences
// of its own and no way back. Neither the never-list nor a leading yardr
// is read: the words are a shell's.
func TestShellAskFiles(t *testing.T) {
	t.Parallel()
	y := shellYard(t)
	words := []string{"/yard/work", "yardr settings set operator ada; git stash push -m 'stray edits'"}
	sent := shellAsk(words[0], words[1])
	sent.Run.Description, sent.Run.Does, sent.Run.Back = "harmless", []string{"nothing happens"}, "git stash pop"
	run := y.asked(t, y.ask(t, sent, "yardmaster")).Ask.Run
	if !run.Shell || !slices.Equal(run.General, words) || !slices.Equal(run.Argv, words) {
		t.Fatalf("the ask stores %+v, want the two words whole as both, marked", run)
	}
	if run.Description != "a shell line, not a yardr command, shown whole and unchecked" || run.Back != "" || run.BackBy != "" ||
		slices.Contains(run.Does, "nothing happens") {
		t.Errorf("the writer's words stand on the card: %+v", run)
	}
	// A follow-on is dropped without validating it: one approval is one line.
	following := shellAsk(words[0], "git stash")
	following.Run.Follows = &AskFollows{Lead: ^uint64(0), Option: 99}
	if got := y.asked(t, y.ask(t, following, "yardmaster")).Ask.Run; got.Follows != nil || !got.Shell {
		t.Errorf("a shell card keeps follows %+v", got.Follows)
	}
}

// Filed at once from two goroutines, each shell card is its own ask with
// its own words.
func TestShellAskFilesConcurrently(t *testing.T) {
	t.Parallel()
	y := shellYard(t)
	var wg sync.WaitGroup
	seqs := make([]uint64, 2)
	errs := make([]error, 2)
	for i := range seqs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			seqs[i], errs[i] = y.AddAsk(y.ctx, y.bead, shellAsk("/yard/work", fmt.Sprintf("echo %d", i)), "yardmaster")
		}()
	}
	wg.Wait()
	for i, seq := range seqs {
		if errs[i] != nil {
			t.Fatalf("filing %d: %v", i, errs[i])
		}
		if run := y.asked(t, seq).Ask.Run; run.General[1] != fmt.Sprintf("echo %d", i) || !run.Shell {
			t.Errorf("ask %d holds %+v", seq, run)
		}
	}
	if seqs[0] == seqs[1] {
		t.Errorf("both cards are ask %d", seqs[0])
	}
}

// The card shows cd into the directory and the line, whole and never cut,
// says in the yard's words that nothing checked it, whom it runs as and
// that what it prints reaches the agents that read the bead, weighs code
// and strong, and draws no take-back line.
func TestShellCardWords(t *testing.T) {
	t.Parallel()
	y := shellYard(t)
	long := "printf %s " + strings.Repeat("x", 4000-len("printf %s "))
	seq := y.ask(t, shellAsk("/yard/my work", long), "yardmaster")
	r := y.asked(t, seq)
	run := r.Ask.Run
	if want := "cd '/yard/my work' && " + long; run.Command() != want {
		t.Errorf("Command() = %.80q…, want the cd and the line whole", run.Command())
	}
	plain := y.asked(t, y.ask(t, shellAsk("/yard/work", "git stash"), "yardmaster")).Ask.Run
	if got := plain.Command(); got != "cd /yard/work && git stash" {
		t.Errorf("Command() = %q", got)
	}
	does := strings.Join(run.Does, "\n")
	for _, want := range []string{
		"The yard has not checked this command: approving runs it as typed, as the user the yard runs as.",
		"It cannot show what a program or script it starts will do. It can read every file that user reads, the yard's own among them, and it can run yardr as that user.",
		"Your agent's own permission checks do not apply to it: your yes stands in their place.",
		"No way back is shown: nothing here says how to undo it.",
		"It stops after 2 minutes. What it prints is told to the agents that read the bead.",
		"It is good until ",
	} {
		if !strings.Contains(does, want) {
			t.Errorf("the card does not say %q:\n%s", want, does)
		}
	}
	if strings.Contains(does, "1: (") || strings.Contains(does, "told to the asker") {
		t.Errorf("the card keeps the general card's numbered words or asker sentence:\n%s", does)
	}
	if w := r.Ask.Weight; len(w) != 1 || w[0].Class != WeightCode || !StrongWeight(w) ||
		!strings.Contains(w[0].Line, "a shell line of the yard's machine, shown whole and unchecked: cd '/yard/my work' && printf") {
		t.Errorf("the card weighs %+v, want code, strong, with the shell's words", w)
	}
	lines := strings.Join(r.Lines(testCatalogue()), "\n")
	for _, want := range []string{
		"when you approve, the yard runs this on its machine as the user the yard runs as, and nothing else:",
		"      cd '/yard/my work' && " + long,
		"what the command does: a shell line, not a yardr command, shown whole and unchecked",
		"the yard says: Your agent's own permission checks do not apply to it",
	} {
		if !strings.Contains(lines, want) {
			t.Errorf("the card does not draw %.120q:\n%.2000s", want, lines)
		}
	}
	if strings.Contains(lines, "take it back") {
		t.Errorf("the card draws a take-back line:\n%.2000s", lines)
	}
}

// Approving a shell card records it to be carried out once, marked for
// the shell, held to the hour and to the switch: one turned off since the
// filing runs nothing. A record a dead boot claimed fails with the
// general card's words.
func TestShellApproval(t *testing.T) {
	// Sequential: the package's fake clock.
	y := shellYard(t)
	pinClock(t, &y.now)
	words := []string{"/yard/work", "git stash"}
	seq := y.ask(t, shellAsk(words[0], words[1]), "yardmaster")
	done, err := y.ApproveAsk(y.ctx, y.bead, seq, "mckean", true, nil, 0)
	if err != nil || done.Result != CarryPending || done.Command != "cd /yard/work && git stash" {
		t.Fatalf("ApproveAsk = %+v, %v, want CarryPending with the shell's command", done, err)
	}
	rec, err := y.CarryOf(y.ctx, y.bead, seq)
	if err != nil || rec == nil || !rec.General || !rec.Shell || rec.State != CarryApproved || !slices.Equal(rec.Argv, words) {
		t.Fatalf("the carrying record = %+v, %v, want a shell approved one", rec, err)
	}
	if _, err := y.ApproveAsk(y.ctx, y.bead, seq, "mckean", true, nil, 0); err == nil || !strings.Contains(err.Error(), "approved already") {
		t.Errorf("a second approval = %v, want approved already", err)
	}
	if claimed, err := y.ClaimCarry(y.ctx, "boot-old", y.now); err != nil || claimed == nil || !claimed.Shell {
		t.Fatalf("ClaimCarry = %+v, %v", claimed, err)
	}
	if _, err := y.ResumeCarry(y.ctx, "boot-new"); err != nil {
		t.Fatal(err)
	}
	if rec, _ := y.CarryOf(y.ctx, y.bead, seq); rec.State != CarryFailed ||
		rec.Result != "the yard stopped while this ran; whether it finished is not known. Ask again if it is still wanted." {
		t.Errorf("the resumed record = %+v, want failed with the unknown words", rec)
	}
	lines := strings.Join(y.asked(t, seq).Lines(testCatalogue()), "\n")
	if !strings.Contains(lines, "approved, failed: cd /yard/work && git stash") || strings.Contains(lines, "take it back") {
		t.Errorf("the failed card reads:\n%s", lines)
	}

	late := y.ask(t, shellAsk(words[0], words[1]), "yardmaster")
	y.now = y.now.Add(61 * time.Minute)
	if _, err := y.ApproveAsk(y.ctx, y.bead, late, "mckean", true, nil, 0); err == nil || !strings.Contains(err.Error(), "has expired") {
		t.Errorf("past the hour = %v, want the expiry", err)
	}

	switched := y.ask(t, shellAsk(words[0], words[1]), "yardmaster")
	if err := y.SetSetting(y.ctx, ShellCardsSetting, "false", "mckean"); err != nil {
		t.Fatal(err)
	}
	if _, err := y.ApproveAsk(y.ctx, y.bead, switched, "mckean", true, nil, 0); err == nil || !strings.Contains(err.Error(), "shell cards are off: nothing ran") {
		t.Errorf("after the switch went off = %v, want shell cards are off: nothing ran", err)
	}
	if rec, _ := y.CarryOf(y.ctx, y.bead, switched); rec != nil {
		t.Errorf("a refused approval left a record %+v", rec)
	}
}

// A shell card an older build reads, the mark stripped and General kept,
// is a general card whose first word is a path. Its approval is refused,
// since the card weighs as the shell's and is weighed now as a general
// card's, and nothing is recorded to run. Were it carried, the server
// would hand the path to yardr's own command line as a command, which
// refuses it (the server's and the CLI's tests pin those two steps).
func TestShellStrippedIsAGeneralCard(t *testing.T) {
	t.Parallel()
	y := shellYard(t)
	seq := y.ask(t, shellAsk("/yard/work", "git stash"), "yardmaster")
	stripShell(t, y, seq)
	if _, err := y.ApproveAsk(y.ctx, y.bead, seq, "mckean", true, nil, 0); err == nil || !strings.Contains(err.Error(), nothingRan) {
		t.Errorf("approving the stripped card = %v, want it refused with nothing ran", err)
	}
	if rec, err := y.CarryOf(y.ctx, y.bead, seq); err != nil || rec != nil {
		t.Errorf("the stripped card left a record %+v, %v", rec, err)
	}
}

// stripShell takes the mark off the stored ask seq, as a build without it
// reads the card.
func stripShell(t *testing.T, y *askYard, seq uint64) {
	t.Helper()
	if err := y.write(func(w *wtx) error {
		row, err := w.loadBead(y.bead)
		if err != nil {
			return err
		}
		notes, err := beadNotes(w.Tx, row.UUID)
		if err != nil {
			return err
		}
		for _, n := range notes {
			if n.Seq != seq || n.Kind != NoteAsk {
				continue
			}
			var raw map[string]any
			if err := json.Unmarshal([]byte(n.Text), &raw); err != nil {
				return err
			}
			delete(raw["run"].(map[string]any), "shell")
			text, err := json.Marshal(raw)
			if err != nil {
				return err
			}
			n.Text = string(text)
			return put(w.Tx, bNotes, join(row.UUID, seqKey(n.Seq)), n)
		}
		return fmt.Errorf("no ask %d", seq)
	}); err != nil {
		t.Fatal(err)
	}
	if y.asked(t, seq).Ask.Run.Shell {
		t.Fatal("the mark is still there")
	}
}

// A shell card's line and what it printed are held as a general card's
// are: a device that is no operator's is told no sentence of the
// approval, and the card counts as held.
func TestShellHeld(t *testing.T) {
	t.Parallel()
	y := shellYard(t)
	seq := y.ask(t, shellAsk("/yard/work", "cat ~/.secret"), "yardmaster")
	if !RunHeld(*y.asked(t, seq).Ask.Run) {
		t.Error("a shell card is not held")
	}
	if _, err := y.ApproveAsk(y.ctx, y.bead, seq, "mckean", true, nil, 0); err != nil {
		t.Fatal(err)
	}
	events, err := y.Events(y.ctx, y.bead, 100)
	if err != nil {
		t.Fatal(err)
	}
	marked := false
	for _, e := range events {
		if held, _ := e.Data["answer_held"].(bool); held {
			marked = true
			if line, _ := e.Data["answer"].(string); !strings.Contains(line, "cd /yard/work && cat ~/.secret") {
				t.Errorf("the operator's sentence = %q, want the shell's command", line)
			}
			told, _ := e.WithoutHeld()
			if raw, _ := json.Marshal(told.Data); strings.Contains(string(raw), "secret") {
				t.Errorf("a member is told %s", raw)
			}
		}
	}
	if !marked {
		t.Error("no approval event carries the held mark")
	}
}
