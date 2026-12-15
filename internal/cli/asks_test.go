package cli

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/internal/agents"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
)

// askYard is a store with one bead and mckean as the operator.
func askYard(t *testing.T) (store.API, context.Context, string) {
	t.Helper()
	st, _, ctx, id := askYardWithStore(t)
	return st, ctx, id
}

// askYardWithStore also returns the owning store when a test must inspect its
// blobs directly, while CLI calls still go through the configured API.
func askYardWithStore(t *testing.T) (store.API, *store.Store, context.Context, string) {
	t.Helper()
	st, owned := storetest.NewOwned(t)
	ctx := context.Background()
	if err := st.SetSetting(ctx, "operator", "mckean", "me"); err != nil {
		t.Fatal(err)
	}
	b, err := st.CreateBead(ctx, store.NewBead{Title: "the work"}, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	return st, owned, ctx, b.ID
}

func askArgs(id string) []string {
	return []string{"ask", id, "Move the links now?",
		"--context", "64 links still point at the old source.",
		"--context", "The move was tested on a copy and passed.",
		"--option", "Move them now: all 64 links move tonight",
		"--option", "After Friday: keep the old source",
		"--recommend", "1", "--why", "the test passed"}
}

// bead ask stores the question and prints it as numbered text, with yardr's
// own option last and the recommendation marked; --to defaults to the
// operator.
func TestBeadAsk(t *testing.T) {
	t.Parallel()
	st, _, id := askYard(t)
	a := &app{st: st, actor: "yardmaster"}

	out, err := run(t, a.beadCmd(), askArgs(id)...)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"ask 1 · open", "to mckean", "asked by yardmaster",
		"Move the links now?", "64 links still point at the old source.",
		"1. Move them now - all 64 links move tonight (recommended: the test passed)",
		"2. After Friday - keep the old source",
		"3. You decide - leave it to yardmaster",
		"answer with: yardr bead answer " + id + " 1 <n> [words]",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("ask printed no %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, `"question"`) {
		t.Errorf("ask printed raw JSON:\n%s", out)
	}

	// --several makes an ask whose answer is one or more of its options: it
	// says so above them, marks each option --recommend 1,3 names, and its
	// hint takes a list. --recommend names one option as ever.
	out, err = run(t, a.beadCmd(), "ask", id, "Which findings get fixed?", "--several", "--recommend", "1,3", "--why", "both sit in the changed code",
		"--context", "The review found three.",
		"--option", "The race: fixed here", "--option", "The stale comment: left for its own change", "--option", "The slow test: fixed here")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"pick one or more:",
		"1. The race - fixed here (recommended: both sit in the changed code)",
		"2. The stale comment - left for its own change\n",
		"3. The slow test - fixed here (recommended: both sit in the changed code)",
		"4. You decide - leave it to yardmaster",
		" <n>[,<n>...] [words]",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the several ask printed no %q:\n%s", want, out)
		}
	}
	out, err = run(t, a.beadCmd(), "ask", id, "Which one finding?", "--several", "--recommend", "2", "--why", "it is the cheap one",
		"--context", "The review found two.", "--option", "The race: fixed here", "--option", "The stale comment: fixed here")
	if err != nil || !strings.Contains(out, "2. The stale comment - fixed here (recommended: it is the cheap one)") || strings.Contains(out, "1. The race - fixed here (recommended") {
		t.Errorf("--several with one recommended option (%v):\n%s", err, out)
	}

	for _, label := range []string{"Toast", "toast"} {
		out, err = run(t, a.beadCmd(), "ask", id, "What is for dinner?", "--recommend", label, "--why", "the menu",
			"--context", "Dinner is set.", "--option", "Toast: breakfast is ready", "--option", "Soup: supper is ready")
		if err != nil || !strings.Contains(out, "1. Toast - breakfast is ready (recommended: the menu)") {
			t.Errorf("--recommend %q (%v):\n%s", label, err, out)
		}
	}
	out, err = run(t, a.beadCmd(), "ask", id, "What is for dinner?", "--several", "--recommend", "Toast,2", "--why", "both are ready",
		"--context", "Dinner is set.", "--option", "Toast: breakfast is ready", "--option", "Soup: supper is ready")
	if err != nil || strings.Count(out, "(recommended: both are ready)") != 2 {
		t.Errorf("--recommend Toast,2 (%v):\n%s", err, out)
	}
	out, err = run(t, a.beadCmd(), "ask", id, "How long do we wait?", "--several", "--recommend", "30,90", "--why", "both are usual",
		"--context", "Dinner is set.", "--option", "30: half a minute", "--option", "90: a minute and a half")
	if err != nil || strings.Count(out, "(recommended: both are usual)") != 2 {
		t.Errorf("labels that are numbers (%v):\n%s", err, out)
	}
	_, err = run(t, a.beadCmd(), "ask", id, "What is for dinner?", "--recommend", "Tea", "--why", "the menu",
		"--context", "Dinner is set.", "--option", "Toast: breakfast is ready", "--option", "Soup: supper is ready")
	if err == nil || !strings.Contains(err.Error(), `--recommend "Tea": no option has that number or label; the labels are: Toast, Soup`) {
		t.Errorf("unknown recommendation: %v", err)
	}
	_, err = run(t, a.beadCmd(), "ask", id, "What is for dinner?", "--recommend", "Toast", "--why", "the menu",
		"--context", "Dinner is set.", "--option", "Toast: breakfast is ready", "--option", "toast: supper is ready")
	if err == nil || !strings.Contains(err.Error(), "label \"Toast\" is ambiguous") ||
		!strings.Contains(err.Error(), "Toast, toast") {
		t.Errorf("ambiguous recommendation: %v", err)
	}

	// --default with --by names what the yard takes if nobody has answered by
	// then. The yard takes none until the operator turns it on, which the
	// refusal says; then the ask says when and what, as a span or as a time,
	// and an ask that takes several names a list.
	start := time.Date(2026, 10, 8, 16, 3, 0, 0, time.UTC)
	clockDefault, err := askDefaultOf("2", "17:04", start)
	if err != nil {
		t.Fatal(err)
	}
	byTime := clockDefault(start.Add(2 * time.Hour)).By
	if want := time.Date(2026, 10, 8, 17, 4, 0, 0, time.UTC); byTime == nil || !byTime.Equal(want) {
		t.Fatalf("a clock-time default moved after it was read: %v, want %v", byTime, want)
	}
	spanDefault, err := askDefaultOf("2", "4h", start)
	if err != nil {
		t.Fatal(err)
	}
	created := start.Add(time.Minute)
	if got, want := spanDefault(created).By, created.Add(4*time.Hour); got == nil || !got.Equal(want) {
		t.Fatalf("a span default is due at %v, want %v from when the ask is made", got, want)
	}
	defaulted := append(askArgs(id), "--default", "2", "--by", "4h")
	if _, err = run(t, a.beadCmd(), defaulted...); err == nil || !strings.Contains(err.Error(), "ask_defaults is off") ||
		!strings.Contains(err.Error(), "yardr settings set ask_defaults on") {
		t.Fatalf("an ask with a default while the setting is off = %v", err)
	}
	if err := st.SetSetting(context.Background(), store.AskDefaultsSetting, "on", "mckean"); err != nil {
		t.Fatal(err)
	}
	out, err = run(t, a.beadCmd(), defaulted...)
	if err != nil || !strings.Contains(out, ": takes 2 (After Friday)") || !strings.Contains(out, "no answer by ") {
		t.Fatalf("an ask with a default (%v):\n%s", err, out)
	}
	if _, err = run(t, a.beadCmd(), append(askArgs(id), "--default", "2", "--by", "10m")...); err == nil || !strings.Contains(err.Error(), "ask_default_min 1h") {
		t.Fatalf("a default sooner than the yard allows = %v", err)
	}
	at := time.Now().Add(3 * time.Hour).Format(time.RFC3339)
	out, err = run(t, a.beadCmd(), "ask", id, "Which findings get fixed?", "--several", "--default", "3,1", "--by", at,
		"--context", "The review found three.",
		"--option", "The race: fixed here", "--option", "The stale comment: left for its own change", "--option", "The slow test: fixed here")
	if err != nil || !strings.Contains(out, ": takes 1, 3 (The race; The slow test)") {
		t.Fatalf("a several ask with a default (%v):\n%s", err, out)
	}
	if _, err = run(t, a.beadCmd(), "ask", id, "Which?", "--default", "1,2", "--by", "4h", "--context", "why.", "--option", "A: a", "--option", "B: b"); err == nil || !strings.Contains(err.Error(), "--several makes an ask that takes more") {
		t.Fatalf("two defaults on an ask that takes one = %v", err)
	}

	// An explicit --to, and --json for a script.
	out, err = run(t, a.beadCmd(), "ask", id, "And the docs?", "--to", "ada",
		"--context", "the docs mention the old source.")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "to ada") || !strings.Contains(out, "words wanted") {
		t.Fatalf("an ask to ada reads:\n%s", out)
	}
	j := &app{st: st, actor: "yardmaster", json: true}
	out, err = run(t, j.beadCmd(), "ask", id, "JSON?", "--context", "why.")
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Bead string
		Ask  uint64
		To   string
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || got.Bead != id || got.Ask == 0 || got.To != "mckean" {
		t.Fatalf("ask --json = %q (%v)", out, err)
	}
	if strings.Contains(out, `"card"`) || strings.Contains(out, "card:") {
		t.Errorf("an ask with no edge carries a card's link:\n%s", out)
	}

	// Connected to an edge, an ask to the operator names its card's address
	// there, and one to anyone else none.
	_, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	edge := store.Edge{URL: "https://edge.example.net", Key: store.Public(key), Handle: "mckean", Name: "mac"}
	if err := st.SetSetting(context.Background(), store.EdgeSetting, edge.String(), "mckean"); err != nil {
		t.Fatal(err)
	}
	card := "card: https://edge.example.net/y/mac/beads/" + id + "/asks/"
	out, err = run(t, a.beadCmd(), "ask", id, "Card?", "--context", "why.")
	if err != nil || !strings.Contains(out, card) {
		t.Errorf("an ask to the operator names no card (%v):\n%s", err, out)
	}
	out, err = run(t, a.beadCmd(), "ask", id, "Card for ada?", "--to", "ada", "--context", "why.")
	if err != nil || strings.Contains(out, "card:") {
		t.Errorf("an ask to ada names a card (%v):\n%s", err, out)
	}
	out, err = run(t, j.beadCmd(), "ask", id, "Card in JSON?", "--context", "why.")
	var withCard struct {
		Ask  uint64
		Card string
	}
	if err != nil || json.Unmarshal([]byte(out), &withCard) != nil ||
		withCard.Card != fmt.Sprintf("https://edge.example.net/y/mac/beads/%s/asks/%d", id, withCard.Ask) {
		t.Errorf("ask --json to the operator = %q (%v)", out, err)
	}

	// bead show draws "no answer by" under an ask while the yard will take its
	// default. The operator switches the setting off, which drops the defaults, and
	// the asks are plain waits again: the notes still name the defaults, but the
	// yard takes none, so bead show says nothing of them.
	defaultLines := func() int {
		t.Helper()
		out, err := run(t, a.beadCmd(), "show", id)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Count(out, "no answer by ")
	}
	if n := defaultLines(); n != 2 {
		t.Errorf("bead show has %d lines of the yard's default before the switch, want the two asks'", n)
	}
	if err := st.SetSetting(context.Background(), store.AskDefaultsSetting, "off", "mckean"); err != nil {
		t.Fatal(err)
	}
	if n := defaultLines(); n != 0 {
		t.Errorf("bead show has %d lines of the yard's default after the switch, want none", n)
	}

	// --uses and --until limit an option: the limit is written into its
	// consequence, which bead show prints. Both go beside -, naming no prose, and
	// --until reads a time as --by does.
	limited := []store.AskOption{{}, {}}
	ends, err := askLimitsOf(limited, nil, []string{"1=4h", "2=17:04"}, start)
	if err != nil {
		t.Fatal(err)
	}
	ends(created)
	if want := created.Add(4 * time.Hour); !limited[0].Until.Equal(want) || !limited[1].Until.Equal(*byTime) {
		t.Fatalf("limits read %v and %v, want %v and %v", limited[0].Until, limited[1].Until, want, *byTime)
	}
	until := time.Now().Add(48 * time.Hour).Truncate(time.Second)
	c := a.beadCmd()
	c.SetIn(strings.NewReader("Q: Upload the build?\nC: It is verified.\nO: This build: build 235 goes out\nO: Any build today: each goes out\nO: Not today: nothing goes out\n"))
	out, err = run(t, c, "ask", id, "-", "--uses", "1=1", "--uses", "2=3", "--until", "2="+until.Format(time.RFC3339))
	if err != nil {
		t.Fatal(err)
	}
	said := []string{
		"1. This build - build 235 goes out (good once)\n",
		"2. Any build today - each goes out (good for 3 uses until " + until.Local().Format("Mon 2 Jan 15:04") + ")\n",
		"3. Not today - nothing goes out\n",
	}
	shown, err := run(t, a.beadCmd(), "show", id)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range said {
		if !strings.Contains(out, want) || !strings.Contains(shown, want) {
			t.Errorf("the limited ask and bead show want %q:\n%s\n%s", want, out, shown)
		}
	}
	t.Run("stdin", testBeadAskStdin)
	t.Run("moves", func(t *testing.T) {
		t.Parallel()
		testBeadAskMove(t)
	})
	t.Run("files", func(t *testing.T) {
		t.Parallel()
		testBeadAskFiles(t)
	})
}

// bead ask --option-file <n>=<path> gives option n a file and --file <path>
// gives the question one as context: each is put in the yard as a note's file
// is, and the ask's note carries them, the context first and then each
// option's in the order of the options, however the flags were given. They go
// beside - with the labeled lines and with --new, and each refusal names what
// to change and leaves no note. An image, a text and another file are all
// carried; the size, the count and a name are the yard's limits.
func testBeadAskFiles(t *testing.T) {
	t.Helper()
	st, owned, ctx, id := askYardWithStore(t)
	a := &app{st: st, actor: "yardmaster"}
	dir := t.TempDir()
	write := func(name, data string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	dark, light := write("dark.png", "\x89PNG\r\n\x1a\n dark"), write("light.png", "\x89PNG\r\n\x1a\n light")
	before, report := write("before.txt", "the page before\nthe change"), write("report.pdf", "%PDF-1.4 the report")
	two := []string{"ask", id, "Which of the two?", "--context", "The shot before is attached.", "--option", "Dark: it keeps the page's colours", "--option", "Light: it matches the docs"}
	stored := func() []store.Note {
		t.Helper()
		notes, err := st.Notes(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return notes
	}

	out, err := run(t, a.beadCmd(), append(slices.Clone(two), "--option-file", "2="+light, "--option-file", "1="+dark, "--file", before)...)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"1. Dark - it keeps the page's colours (file: dark.png)", "2. Light - it matches the docs (file: light.png)\n", "3. You decide - leave it to yardmaster\n"} {
		if !strings.Contains(out+"\n", want) {
			t.Errorf("the ask printed no %q:\n%s", want, out)
		}
	}
	notes := stored()
	if len(notes) != 1 {
		t.Fatalf("notes = %+v", notes)
	}
	var names, types []string
	for _, f := range notes[0].Files {
		names, types = append(names, f.Name), append(types, f.Type)
	}
	if !slices.Equal(names, []string{"before.txt", "dark.png", "light.png"}) ||
		!slices.Equal(types, []string{"text/plain; charset=utf-8", "image/png", "image/png"}) {
		t.Fatalf("the note carries %q of types %q, want the context first, then the options' in order", names, types)
	}
	ask, err := store.ParseAsk(notes[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(ask.Files) != 1 || ask.Files[0].Name != "before.txt" || ask.Options[0].File == nil || ask.Options[0].File.Name != "dark.png" ||
		ask.Options[1].File == nil || ask.Options[1].File.Name != "light.png" || ask.Options[2].File != nil {
		t.Fatalf("the ask holds %+v", ask)
	}
	// bead files lists them as it lists a note's, in the note's order.
	out, err = run(t, a.beadCmd(), "files", id)
	if err != nil {
		t.Fatal(err)
	}
	var rows []string
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.Fields(line)
		rows = append(rows, f[0]+" "+f[1]+" "+f[2])
	}
	seq := strconv.FormatUint(notes[0].Seq, 10)
	if want := []string{seq + " 1 file", seq + " 2 image", seq + " 3 image"}; !slices.Equal(rows, want) {
		t.Fatalf("bead files = %q, want %q:\n%s", rows, want, out)
	}

	// Beside - the files name paths, not prose, and go with the labeled lines.
	c := a.beadCmd()
	c.SetIn(strings.NewReader("Q: Which report?\nC: The report is a PDF.\nO: This one: the file\nO: The other: none\n"))
	if _, err := run(t, c, "ask", id, "-", "--option-file", "1="+report); err != nil {
		t.Fatal(err)
	}
	last := stored()[1]
	if ask, _ := store.ParseAsk(last); ask.Options[0].File == nil || ask.Options[0].File.Kind() != "file" || ask.Options[0].File.IsText() || len(last.Files) != 1 {
		t.Fatalf("an option's file from stdin: %+v", last)
	}
	// --new makes the bead with the ask and its files in one write.
	out, err = run(t, a.beadCmd(), "ask", "--new", "Which shot?", "--context", "Two shots.", "--option", "A: the dark one", "--option-file", "1="+dark, "--file", light)
	if err != nil || !strings.Contains(out, "1. A - the dark one (file: dark.png)") {
		t.Fatalf("--new with files (%v):\n%s", err, out)
	}

	// The refusals, each leaving no note and no new bead.
	n := len(stored())
	ghost := filepath.Join(dir, "ghost.png")
	for _, c := range []struct {
		name string
		args []string
		want string
	}{
		{"no number", append(slices.Clone(two), "--option-file", dark), "want <n>=<path>"},
		{"no path", append(slices.Clone(two), "--option-file", "1="), "want <n>=<path>"},
		{"a number that is no number", append(slices.Clone(two), "--option-file", "x="+dark), "want <n>=<path>"},
		{"an option the ask has not", append(slices.Clone(two), "--option-file", "3="+dark), "the ask has options 1..2"},
		{"option zero", append(slices.Clone(two), "--option-file", "0="+dark), "the ask has options 1..2"},
		{"no options", []string{"ask", id, "Which?", "--context", "why.", "--option-file", "1=" + dark}, "the ask has no --option to give a file to"},
		{"two files for an option", append(slices.Clone(two), "--option-file", "1="+dark, "--option-file", "1="+light), "option 1 has a file already"},
		{"a file that is not there", append(slices.Clone(two), "--file", ghost), "ghost.png"},
		{"files with a move", append(slices.Clone(two), "--move", "new", "--move", "backlog", "--file", before), "take no --move"},
		{"files to another yard", append(slices.Clone(two), "--to", "ada@north", "--option-file", "1="+dark), "stay in the yard that asks"},
		{"files on a secret ask", []string{"ask", id, "The key?", "--context", "why.", "--secret", "crm", "--file", before}, "a secret ask takes no --file"},
		{"files with take-back", []string{"ask", "--take-back", id, "1", "-", "--file", before}, "nothing of a question: not --file"},
	} {
		if _, err := run(t, a.beadCmd(), c.args...); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want %q", c.name, err, c.want)
		}
	}
	if got := len(stored()); got != n {
		t.Fatalf("a refused ask left %d notes, had %d", got-n, n)
	}
	// A file beside a secret ask is refused before it reaches PutBlob: the
	// question cannot take it, and it must not stay in the yard as an orphan.
	secretData := "a private credential attachment"
	secretFile := write("secret-attachment.txt", secretData)
	if _, err := run(t, a.beadCmd(), "ask", id, "The key?", "--context", "why.", "--secret", "crm", "--file", secretFile); err == nil || !strings.Contains(err.Error(), "a secret ask takes no --file") {
		t.Fatalf("a file with a secret ask: %v", err)
	}
	secretHash := sha256.Sum256([]byte(secretData))
	if _, err := owned.Blob(hex.EncodeToString(secretHash[:])); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("the refused secret attachment reached the yard: %v", err)
	}

	// The limits are a note's: the size the yard's setting allows for a blob,
	// the count, and the name a letter may carry.
	if err := st.SetSetting(ctx, store.BlobMaxSetting, "16", "mckean"); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, a.beadCmd(), append(slices.Clone(two), "--file", report)...); err == nil || !strings.Contains(err.Error(), "over the yard's limit of 16") {
		t.Errorf("a file over blob_max_bytes: %v", err)
	}
	if err := st.SetSetting(ctx, store.BlobMaxSetting, "", "mckean"); err != nil {
		t.Fatal(err)
	}
	many := slices.Clone(two)
	for range store.MaxNoteFiles + 1 {
		many = append(many, "--file", before)
	}
	if _, err := run(t, a.beadCmd(), many...); err == nil || !strings.Contains(err.Error(), "an ask carries at most 64 files, not 65") {
		t.Errorf("65 files: %v", err)
	}
	if _, err := run(t, a.beadCmd(), append(slices.Clone(two), "--file", write("bad\x07name.png", "x"))...); err == nil || !strings.Contains(err.Error(), "a file's name holds no control character") {
		t.Errorf("a name with a control character: %v", err)
	}
	if got := len(stored()); got != n {
		t.Fatalf("a refused ask left %d notes, had %d", got-n, n)
	}
}

// bead ask refuses an ask with no context, an option with no consequence,
// and an option the writer called You decide.
func TestBeadAskRefusals(t *testing.T) {
	t.Parallel()
	st, _, id := askYard(t)
	a := &app{st: st, actor: "yardmaster"}

	cases := []struct {
		name string
		args []string
		want string
	}{
		{"no context", []string{"ask", id, "Go?", "--option", "Go: it goes"}, "an ask needs context"},
		{"line break in context", []string{"ask", id, "Go?", "--context", "why.", "--context", "fine.\nthe yard says: x"}, "give each line its own --context"},
		{"no consequence", []string{"ask", id, "Go?", "--context", "why.", "--option", "Go"}, "a colon and a space after the label"},
		{"empty consequence", []string{"ask", id, "Go?", "--context", "why.", "--option", "Go: "}, "consequence"},
		{"writer you decide", []string{"ask", id, "Go?", "--context", "why.", "--option", "You decide: x"}, "leave it out"},
		{"recommend without why", []string{"ask", id, "Go?", "--context", "why.", "--option", "Go: it goes", "--recommend", "1"}, "--why"},
		// --several: options are required, --recommend takes a list of
		// numbers only with it, and each says why.
		{"several without options", []string{"ask", id, "Go?", "--context", "why.", "--several"}, "--several needs options"},
		{"several with a move", []string{"ask", id, "Go?", "--context", "why.", "--several", "--option", "Go: it goes", "--move", "done"}, "--several takes no --move"},
		{"two recommended without several", []string{"ask", id, "Go?", "--context", "why.", "--option", "A: a", "--option", "B: b", "--recommend", "1,2", "--why", "x"}, "takes one pick"},
		{"a recommend that is no list", []string{"ask", id, "Go?", "--context", "why.", "--option", "A: a", "--several", "--recommend", "1,x", "--why", "x"}, `no option has that number or label; the labels are: A`},
		{"recommended twice", []string{"ask", id, "Go?", "--context", "why.", "--option", "A: a", "--option", "B: b", "--several", "--recommend", "2,2", "--why", "x"}, "named twice"},
		// --default and --by: both or neither, each read before anything is
		// asked; the yard's own rules for them are the store's (below).
		{"a default with no time", []string{"ask", id, "Go?", "--context", "why.", "--option", "A: a", "--default", "1"}, "--default needs --by"},
		{"a time with no default", []string{"ask", id, "Go?", "--context", "why.", "--option", "A: a", "--by", "4h"}, "--by needs --default"},
		{"a default that is no number", []string{"ask", id, "Go?", "--context", "why.", "--option", "A: a", "--default", "x", "--by", "4h"}, `--default "x": want an option's number`},
		{"a time that is no time", []string{"ask", id, "Go?", "--context", "why.", "--option", "A: a", "--default", "1", "--by", "soon"}, `--by "soon": use a span from now such as 4h or 1d, or a time`},
		// --uses and --until: <n>=<value>, on an option the ask has, once each,
		// read before anything is asked; a time passed is the store's to refuse.
		{"a limit with no options", []string{"ask", id, "Go?", "--context", "why.", "--uses", "1=1"}, "the ask has no --option to limit"},
		{"a limit on an option it has not", []string{"ask", id, "Go?", "--context", "why.", "--option", "A: a", "--uses", "2=1"}, "the ask has options 1..1"},
		{"a limit on no option", []string{"ask", id, "Go?", "--context", "why.", "--option", "A: a", "--uses", "1"}, "want <n>=<count>"},
		{"a time on no option", []string{"ask", id, "Go?", "--context", "why.", "--option", "A: a", "--until", "4h"}, "want <n>=<time>"},
		{"a limit twice", []string{"ask", id, "Go?", "--context", "why.", "--option", "A: a", "--uses", "1=1", "--uses", "1=2"}, "option 1 has --uses already"},
		{"a count of none", []string{"ask", id, "Go?", "--context", "why.", "--option", "A: a", "--uses", "1=0"}, "a count is a whole number, at least 1"},
		{"a time of no kind", []string{"ask", id, "Go?", "--context", "why.", "--option", "A: a", "--until", "1=soon"}, `--until "1=soon": use a span from now such as 4h or 1d, or a time`},
		{"a time that has passed", []string{"ask", id, "Go?", "--context", "why.", "--option", "A: a", "--until", "1=2020-01-01T00:00:00Z"}, "has passed"},
	}
	for _, c := range cases {
		if _, err := run(t, a.beadCmd(), c.args...); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want %q", c.name, err, c.want)
		}
	}
	if notes, _ := st.Notes(context.Background(), id); len(notes) != 0 {
		t.Fatalf("a refused ask left notes: %+v", notes)
	}
}

// bead ask --move says, beside each --option, where picking it sends the bead
// at decide: carried to the store in the order written, with the options on
// the flags or the labeled lines on stdin (it names no prose, so it goes
// beside -), and refused with what decide offers when a name is not one it
// does, with a count that is neither all nor none, and with --new.
func testBeadAskMove(t *testing.T) {
	t.Helper()
	st, ctx, _ := askYard(t)
	flow, err := store.ParseFlow("new -> review on done | decide on question\nreview -> merged\ndecide -> new | backlog\nbacklog -> new\nmerged terminal\n")
	if err != nil {
		t.Fatal(err)
	}
	flow.Name = "asked"
	if _, err := st.PutFlow(ctx, *flow, "mckean"); err != nil {
		t.Fatal(err)
	}
	b, err := st.CreateBead(ctx, store.NewBead{Title: "pinned work", Metadata: map[string]any{"flow": "asked"}}, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	a := &app{st: st, actor: "yardmaster"}
	moves := func() [][]string {
		t.Helper()
		notes, err := st.Notes(ctx, b.ID)
		if err != nil {
			t.Fatal(err)
		}
		var out [][]string
		for _, n := range notes {
			ask, err := store.ParseAsk(n)
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, ask.Move)
		}
		return out
	}

	c := a.beadCmd()
	c.SetIn(strings.NewReader("Q: Ship it, or drop it?\nC: the locale is ignored.\nO: Ship it: goes on\nO: Drop it: goes away\n"))
	if _, err := run(t, c, "ask", b.ID, "-", "--move", "new", "--move", "backlog"); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, a.beadCmd(), "ask", b.ID, "Which?", "--context", "why.", "--option", "A: one", "--option", "B: two",
		"--move", "backlog", "--move", "new"); err != nil {
		t.Fatal(err)
	}
	if got, want := moves(), [][]string{{"new", "backlog"}, {"backlog", "new"}}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("the moves stored = %q, want %q", got, want)
	}

	two := []string{"ask", b.ID, "Which?", "--context", "why.", "--option", "A: one", "--option", "B: two"}
	for _, c := range []struct {
		name string
		args []string
		want string
	}{
		{"a name decide does not offer", append(slices.Clone(two), "--move", "new", "--move", "siding"), `--move "siding" (option 2): stage decide offers new, backlog`},
		{"one move of two", append(slices.Clone(two), "--move", "new"), "the ask has 2 options and 1 moves"},
		{"a move with no option", []string{"ask", b.ID, "Which?", "--context", "why.", "--move", "new"}, "the ask has no --option"},
		{"a move with --new", []string{"ask", "--new", "Which?", "--context", "why.", "--option", "A: one", "--move", "new"}, "--new makes the bead with the ask"},
	} {
		if _, err := run(t, a.beadCmd(), c.args...); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want %q", c.name, err, c.want)
		}
	}
	if got := moves(); len(got) != 2 {
		t.Fatalf("a refused ask left asks: %q", got)
	}
}

// bead answer records the pick with the words; words alone on an ask with
// options are refused with where they go.
func TestBeadAnswer(t *testing.T) {
	t.Parallel()
	st, _, id := askYard(t)
	yard := &app{st: st, actor: "yardmaster"}
	me := &app{st: st, actor: "mckean"}
	if _, err := run(t, yard.beadCmd(), askArgs(id)...); err != nil {
		t.Fatal(err)
	}

	out, err := run(t, me.beadCmd(), "answer", id, "1", "1", "move them tonight")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "ask 1 · answered") || !strings.Contains(out, "mckean picked 1 (Move them now): move them tonight") {
		t.Fatalf("answer printed:\n%s", out)
	}
	// A newer pick supersedes.
	if _, err := run(t, me.beadCmd(), "answer", id, "1", "3"); err != nil {
		t.Fatal(err)
	}
	_, err = run(t, me.beadCmd(), "answer", id, "1", "2", "soon", "--words", "x")
	if err == nil || !strings.Contains(err.Error(), "one of the two") {
		t.Fatalf("words twice: err = %v", err)
	}
	if _, err := run(t, me.beadCmd(), "answer", id, "1", "2", "--words", "friday"); err != nil {
		t.Fatalf("--words with a pick: err = %v", err)
	}
	if _, err := run(t, me.beadCmd(), "answer", id, "1", "2", "--later"); err == nil ||
		!strings.Contains(err.Error(), "one of the three") {
		t.Fatalf("a pick with --later: err = %v", err)
	}

	// Words alone on an open ask with options go as a plain note.
	if _, err := run(t, yard.beadCmd(), "ask", id, "And this?", "--context", "why.",
		"--option", "Yes: it happens", "--option", "No: it does not"); err != nil {
		t.Fatal(err)
	}
	_, err = run(t, me.beadCmd(), "answer", id, "5", "--words", "just words")
	if err == nil || !strings.Contains(err.Error(), "words alone go as yardr bead note "+id+" - with the words on stdin and") ||
		!strings.Contains(err.Error(), "leave the ask open") {
		t.Fatalf("words alone: err = %v", err)
	}
	// --json carries the state.
	j := &app{st: st, actor: "mckean", json: true}
	out, err = run(t, j.beadCmd(), "answer", id, "1", "2")
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Bead  string
		Ask   uint64
		State string
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || got.State != "answered" {
		t.Fatalf("answer --json = %q (%v)", out, err)
	}

	// An ask that takes several is answered with a list of numbers, in any
	// order; one number is valid too, and a newer answer replaces the older.
	// A list the ask does not take, a pick named twice, a word that is no
	// number and You decide beside another are refused with the ask's own
	// reason, and nothing is written.
	ya := &app{st: st, actor: "yardmaster", json: true}
	out, err = run(t, ya.beadCmd(), "ask", id, "Which findings get fixed?", "--several", "--context", "The review found three.",
		"--option", "The race: fixed here", "--option", "The stale comment: left alone", "--option", "The slow test: fixed here")
	var several struct{ Ask uint64 }
	if err != nil || json.Unmarshal([]byte(out), &several) != nil || several.Ask == 0 {
		t.Fatalf("the several ask --json = %q (%v)", out, err)
	}
	ask := strconv.FormatUint(several.Ask, 10)
	out, err = run(t, me.beadCmd(), "answer", id, ask, "3,1", "both")
	if err != nil || !strings.Contains(out, "mckean picked 1, 3 (The race; The slow test): both") {
		t.Fatalf("a list answered (%v):\n%s", err, out)
	}
	out, err = run(t, me.beadCmd(), "answer", id, ask, "2")
	if err != nil || !strings.Contains(out, "mckean picked 2 (was 1, 3 until ") || !strings.Contains(out, "(The stale comment)") {
		t.Fatalf("one pick after a list (%v):\n%s", err, out)
	}
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{ask, "1,1"}, "pick 1 is named twice"},
		{[]string{ask, "1,x"}, `"1,x" is not an option number`},
		{[]string{ask, "1,"}, `is not an option number`},
		{[]string{ask, "1,9"}, "options 1..4"},
		{[]string{ask, "1,4"}, "leaves the question to its asker"},
		{[]string{"1", "1,2"}, "takes one pick"},
	} {
		if _, err := run(t, me.beadCmd(), append([]string{"answer", id}, c.args...)...); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("answer %v: err = %v, want %q", c.args, err, c.want)
		}
	}
}

// --later puts the ask aside, --decline ends it, and words close an ask
// with no options; the combinations that mean nothing are refused.
func TestBeadAnswerLaterDeclineWords(t *testing.T) {
	t.Parallel()
	st, ctx, id := askYard(t)
	yard := &app{st: st, actor: "yardmaster"}
	me := &app{st: st, actor: "mckean"}
	if _, err := run(t, yard.beadCmd(), askArgs(id)...); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, yard.beadCmd(), "ask", id, "What tone?", "--context", "the greeting."); err != nil {
		t.Fatal(err)
	}

	out, err := run(t, me.beadCmd(), "answer", id, "1", "--later")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "put aside until") || !strings.Contains(out, "back sooner if yardmaster writes") {
		t.Fatalf("later printed:\n%s", out)
	}
	out, err = run(t, me.beadCmd(), "answer", id, "2", "--words", "warm")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "answered") || !strings.Contains(out, "mckean answered: warm") {
		t.Fatalf("words printed:\n%s", out)
	}
	out, err = run(t, me.beadCmd(), "answer", id, "1", "--decline", "not mine to decide")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "mckean declined to decide this: not mine to decide") {
		t.Fatalf("decline printed:\n%s", out)
	}

	for _, c := range []struct {
		name string
		args []string
		want string
	}{
		{"nothing", []string{"answer", id, "1"}, "nothing to record"},
		{"later with words", []string{"answer", id, "1", "--later", "--words", "x"}, "nothing else"},
		{"decline with words", []string{"answer", id, "1", "--decline", "x", "--words", "y"}, "its own words"},
		{"not a number", []string{"answer", id, "1", "soon"}, "not an option number"},
		{"no ask", []string{"answer", id, "9", "1"}, "has no ask 9"},
	} {
		if _, err := run(t, me.beadCmd(), c.args...); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want %q", c.name, err, c.want)
		}
	}

	// --words and --decline read their words from stdin where they are -, so
	// words that quote code are whole, and once: both is refused, words with
	// nothing on stdin are refused in words that name stdin and leave the ask
	// open, and an answer that gives a secret never reads it.
	asked := func(question string) string {
		t.Helper()
		if _, err := run(t, yard.beadCmd(), "ask", id, question, "--context", "the greeting."); err != nil {
			t.Fatal(err)
		}
		notes, err := st.Notes(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return strconv.FormatUint(notes[len(notes)-1].Seq, 10)
	}
	answer := func(stdin string, args ...string) (string, error) {
		t.Helper()
		c := me.beadCmd()
		c.SetIn(strings.NewReader(stdin))
		return run(t, c, append([]string{"answer", id}, args...)...)
	}
	words, declined, open := asked("And the sign-off?"), asked("And the colour?"), asked("And the font?")
	if out, err := answer("warm, with `go test` quoted\n\n", words, "--words", "-"); err != nil || !strings.Contains(out, "mckean answered: warm, with `go test` quoted") {
		t.Fatalf("--words -: %v\n%s", err, out)
	}
	if out, err := answer("not mine to decide, see `go vet`\n", declined, "--decline", "-"); err != nil || !strings.Contains(out, "mckean declined to decide this: not mine to decide, see `go vet`") {
		t.Fatalf("--decline -: %v\n%s", err, out)
	}
	if _, err := answer("x\n", open, "--words", "-", "--decline", "-"); err == nil || !strings.Contains(err.Error(), "one - per answer") {
		t.Errorf("--words - with --decline - = %v", err)
	}
	for _, blank := range []string{"", " \n\n"} {
		for _, flag := range []string{"--words", "--decline"} {
			if _, err := answer(blank, open, flag, "-"); err == nil ||
				!strings.Contains(err.Error(), "nothing to write: stdin gave no words, so ask "+open+" on "+id+" is still open") {
				t.Errorf("%s - with %q on stdin = %v", flag, blank, err)
			}
		}
	}
	in := strings.NewReader("a secret that must stay unread\n")
	c := me.beadCmd()
	c.SetIn(in)
	if _, err := run(t, c, "answer", id, open, "--secret", "--words", "-"); err == nil || !strings.Contains(err.Error(), "--secret gives the secret and takes nothing else") || in.Len() != 31 {
		t.Errorf("--secret --words -: %v, %d bytes of stdin left", err, in.Len())
	}
	if out, err := answer("sans\n", open, "--words", "-"); err != nil || !strings.Contains(out, "mckean answered: sans") {
		t.Fatalf("the refusals left the ask open, and --words - answers it: %v\n%s", err, out)
	}
}

// prime --bead shows asks as numbered text with their state, answers
// folded into them, and no raw JSON anywhere.
func TestPrimeShowsAsks(t *testing.T) {
	t.Parallel()
	st, _, id := askYard(t)
	yard := &app{st: st, actor: "yardmaster"}
	me := &app{st: st, actor: "mckean"}
	if _, err := run(t, yard.beadCmd(), "note", id, "the test log"); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, yard.beadCmd(), askArgs(id)...); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, me.beadCmd(), "answer", id, "2", "1"); err != nil {
		t.Fatal(err)
	}

	out, err := run(t, me.primeCmd(), "--bead", id)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"the test log",
		"ask 2 · answered",
		"1. Move them now - all 64 links move tonight (recommended: the test passed)",
		"3. You decide - leave it to yardmaster",
		"mckean picked 1 (Move them now)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("prime has no %q:\n%s", want, out)
		}
	}
	for _, raw := range []string{`"question"`, `"consequence"`, `"option"`, `"ask":`} {
		if strings.Contains(out, raw) {
			t.Errorf("prime shows raw JSON %q:\n%s", raw, out)
		}
	}
	// A bead back from a failed landing carries the assembly's long log and
	// then the handoff saying why: prime leads with the latest notes, each
	// bound, with a pointer to the full text. Bead show and --json keep
	// every note whole.
	var log strings.Builder
	for i := 1; i <= 30; i++ {
		fmt.Fprintf(&log, "assembly log line %d\n", i)
	}
	if _, err := run(t, yard.beadCmd(), "note", id, strings.TrimRight(log.String(), "\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, yard.beadCmd(), "note", id, "HANDOFF: land what is green by hand"); err != nil {
		t.Fatal(err)
	}
	out, err = run(t, me.primeCmd(), "--bead", id)
	if err != nil {
		t.Fatal(err)
	}
	if hand, first := strings.Index(out, "HANDOFF"), strings.Index(out, "assembly log line 1"); hand < 0 || first < 0 || hand > first {
		t.Errorf("prime leads not with the handoff:\n%s", out)
	}
	if !strings.Contains(out, "assembly log line 19") || strings.Contains(out, "assembly log line 20") {
		t.Errorf("prime bounds not at twenty lines:\n%s", out)
	}
	if want := "... and 11 more lines: yardr bead show " + id + " has the note whole"; !strings.Contains(out, want) {
		t.Errorf("prime names no pointer %q:\n%s", want, out)
	}
	out, err = run(t, me.beadCmd(), "show", id)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "assembly log line 30") {
		t.Errorf("bead show lost the log's tail:\n%s", out)
	}
	jout, err := run(t, (&app{st: st, actor: "mckean", json: true}).primeCmd(), "--bead", id)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(jout, "assembly log line 30") {
		t.Errorf("prime --json lost the log's tail:\n%s", jout)
	}
}

// review shows a bead's asks as numbered text when it prints the bead;
// its queue is untouched: beads in manual stages by bead age.
func TestReviewShowsAsks(t *testing.T) {
	t.Parallel()
	st, ctx := reviewYard(t, "/tmp/yard")
	b, err := st.CreateBead(ctx, store.NewBead{Title: "decide this", Depot: "yard", Stage: "decide"}, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	yard := &app{st: st, actor: "yardmaster"}
	if _, err := run(t, yard.beadCmd(), askArgs(b.ID)...); err != nil {
		t.Fatal(err)
	}
	notes, err := st.Notes(ctx, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	text := lastNotes(notes, 3, nil, "")
	if !strings.Contains(text, "ask 1 · open") || !strings.Contains(text, "3. You decide") {
		t.Fatalf("review notes read:\n%s", text)
	}
	if strings.Contains(text, `"question"`) {
		t.Fatalf("review notes show raw JSON:\n%s", text)
	}
	items, err := reviewQueue(ctx, st, "mckean", nil)
	if err != nil || len(items) != 1 || items[0].Bead.ID != b.ID {
		t.Fatalf("review queue = %+v, %v", items, err)
	}
}

// bead ask --new makes the bead the question stands on and the ask in one
// go, and prints both; -b, --label, --depot and --stage fill and place the
// bead as bead create does.
func TestBeadAskNew(t *testing.T) {
	t.Parallel()
	st, ctx, id := askYard(t)
	a := &app{st: st, actor: "yardmaster"}

	out, err := run(t, a.beadCmd(), "ask", "--new", "Rename 'depot'?", "--label", "topic:words",
		"-b", "The word is in every command.", "--about", id,
		"--context", "The glossary keeps it as the yard's word for a repository.",
		"--option", "Keep depot: nothing changes",
		"--option", "Rename it: every command, page and document changes once")
	if err != nil {
		t.Fatal(err)
	}
	beads, err := st.ListBeads(ctx, store.BeadFilter{Label: "topic:words"})
	if err != nil || len(beads) != 1 {
		t.Fatalf("beads = %+v, %v", beads, err)
	}
	b := beads[0]
	if b.Title != "Rename 'depot'?" || b.Body != "The word is in every command." || b.Depot != nil ||
		b.Stage != "new" || b.Priority != 2 || !strings.HasPrefix(b.ID, "yd-") {
		t.Fatalf("bead = %+v", b)
	}
	wantText(t, out, "ask 1 · open · to mckean · asked by yardmaster", "Rename 'depot'?",
		"1. Keep depot - nothing changes", "3. You decide - leave it to yardmaster",
		"answer with: yardr bead answer "+b.ID+" 1 <n> [words]",
		b.ID+" created; ask 1 on it for mckean\n")

	// A depot's decide stage, for whoever wants the question there; --json
	// for a script.
	if err := st.PutDepot(ctx, store.Depot{Name: "web", Kind: store.DepotDir, Path: t.TempDir()}, "mckean"); err != nil {
		t.Fatal(err)
	}
	j := &app{st: st, actor: "yardmaster", json: true}
	out, err = run(t, j.beadCmd(), "ask", "--new", "And the docs?", "--depot", "web", "--stage", "decide",
		"--to", "ada", "--context", "the docs mention the old source.")
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Bead    string
		Ask     uint64
		To      string
		Created bool
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || got.Ask == 0 || got.To != "ada" || !got.Created {
		t.Fatalf("ask --new --json = %q (%v)", out, err)
	}
	if b, err := st.GetBead(ctx, got.Bead); err != nil || b.Depot == nil || *b.Depot != "web" || b.Stage != "decide" || b.Title != "And the docs?" {
		t.Fatalf("placed bead = %+v, %v", b, err)
	}

	// Refused whole, and each form refuses the other's arguments.
	all, err := st.ListBeads(ctx, store.BeadFilter{All: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		args []string
		want string
	}{
		{"no context", []string{"ask", "--new", "Go?", "--option", "Go: it goes"}, "--context"},
		{"no consequence", []string{"ask", "--new", "Go?", "--context", "why.", "--option", "Go"}, "<label>: <consequence>"},
		{"unknown about", []string{"ask", "--new", "Go?", "--context", "why.", "--about", "yd-none"}, "about:"},
		{"unknown depot", []string{"ask", "--new", "Go?", "--context", "why.", "--depot", "nope"}, "depot nope"},
		{"a bead too", []string{"ask", "--new", id, "Go?", "--context", "why."}, "--new takes the question alone"},
		{"a label without --new", []string{"ask", id, "Go?", "--context", "why.", "--label", "topic:words"}, "--label is for the bead --new makes"},
		{"a body without --new", []string{"ask", id, "Go?", "--context", "why.", "-b", "text"}, "--body is for the bead --new makes"},
	} {
		if _, err := run(t, a.beadCmd(), c.args...); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want %q", c.name, err, c.want)
		}
	}
	if after, err := st.ListBeads(ctx, store.BeadFilter{All: true}); err != nil || len(after) != len(all) {
		t.Fatalf("a refused ask --new left a bead: %d beads, want %d, %v", len(after), len(all), err)
	}
	if notes, _ := st.Notes(ctx, id); len(notes) != 0 {
		t.Fatalf("a refused ask left notes: %+v", notes)
	}

	// An ask on stdin makes the bead it stands on, titled with the question.
	// The bead's body has its own text flag; -b - cannot read stdin a second
	// time, so the refusal leaves no bead.
	c := a.beadCmd()
	c.SetIn(strings.NewReader("Rename 'depot'?\nThe glossary keeps it as the yard's word for a repository.\n"))
	out, err = run(t, c, "ask", "--new", "-", "--label", "topic:stdin")
	if err != nil {
		t.Fatalf("ask --new -: %v\n%s", err, out)
	}
	made, err := st.ListBeads(ctx, store.BeadFilter{Label: "topic:stdin"})
	if err != nil || len(made) != 1 || made[0].Title != "Rename 'depot'?" ||
		!strings.Contains(out, made[0].ID+" created; ask ") || !strings.Contains(out, " on it for mckean\n") {
		t.Fatalf("the bead of ask --new - = %+v, %v\n%s", made, err, out)
	}
	c = a.beadCmd()
	c.SetIn(strings.NewReader("Rename 'depot'?\nwhy.\n"))
	if _, err := run(t, c, "ask", "--new", "-", "-b", "-", "--label", "topic:other"); err == nil ||
		!strings.Contains(err.Error(), "-b - would read it a second time") {
		t.Fatalf("ask --new - -b - = %v", err)
	}
	if other, err := st.ListBeads(ctx, store.BeadFilter{Label: "topic:other"}); err != nil || len(other) != 0 {
		t.Fatalf("a refused ask --new - left beads: %+v, %v", other, err)
	}
}

// bead ask --take-back takes the asker's open ask back with why, and prints
// it as it reads from then on: taken back by the asker, with no way to
// answer it. Anyone but the asker and the operator is refused, and so is a
// pick afterwards, in words. --help says it.
func TestBeadAskTakeBack(t *testing.T) {
	t.Parallel()
	st, ctx, id := askYard(t)
	asker := &app{st: st, actor: "yardmaster"}
	if _, err := run(t, asker.beadCmd(), askArgs(id)...); err != nil {
		t.Fatal(err)
	}
	other := &app{st: st, actor: "builder"}
	if _, err := run(t, other.beadCmd(), "ask", "--take-back", id, "1", "not mine"); err == nil ||
		!strings.Contains(err.Error(), "only yardmaster, who asked it, or the operator (mckean) may take ask 1 back; this is builder") {
		t.Fatalf("taken back by another = %v", err)
	}
	for _, args := range [][]string{
		{"ask", "--take-back", id, "1"},
		{"ask", "--take-back", id, "1", "why", "--to", "ada"},
		{"ask", "--take-back", id, "one", "why"},
		{"ask", "--take-back", id, "1", " "},
	} {
		if _, err := run(t, asker.beadCmd(), args...); err == nil {
			t.Errorf("%q was taken", args)
		}
	}
	// A reason of - is read from stdin, and one with no words is refused
	// in words that name stdin, so the ask stays open with the others.
	for _, stdin := range []string{"", " \n\n"} {
		c := asker.beadCmd()
		c.SetIn(strings.NewReader(stdin))
		if _, err := run(t, c, "ask", "--take-back", id, "1", "-"); err == nil ||
			!strings.Contains(err.Error(), "nothing to write: stdin gave no reason, so ask 1 on "+id+" is still open") {
			t.Errorf("take-back - with %q on stdin = %v, want refused in words", stdin, err)
		}
	}
	if q, err := st.UserAsks(ctx, "mckean", "mckean"); err != nil || len(q.Open) != 1 {
		t.Fatalf("the queue after the refusals: %+v, %v", q, err)
	}

	out, err := run(t, asker.beadCmd(), "ask", "--take-back", id, "1", "the design went back to draft")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"ask 1 · taken back · to mckean · asked by yardmaster", "  taken back by yardmaster: the design went back to draft"} {
		if !strings.Contains(out, want) {
			t.Errorf("take-back printed no %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "answer with:") {
		t.Errorf("a taken-back ask says how to answer it:\n%s", out)
	}
	q, err := st.UserAsks(ctx, "mckean", "mckean")
	if err != nil || len(q.Open) != 0 || len(q.Decided) != 1 || q.Decided[0].State != "taken back" || q.Decided[0].By != "yardmaster" {
		t.Fatalf("the queue after it: %+v, %v", q, err)
	}
	person := &app{st: st, actor: "mckean"}
	if _, err := run(t, person.beadCmd(), "answer", id, "1", "1"); err == nil ||
		!strings.Contains(err.Error(), "ask 1 is asked no more: taken back by yardmaster: the design went back to draft") {
		t.Fatalf("a pick afterwards = %v", err)
	}
	// The bead's notes, as prime shows them.
	notes, err := st.Notes(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if text := strings.Join(store.NoteBlocksMarked(agents.Catalogue(), notes, time.Now(), nil, ""), "\n"); !strings.Contains(text, "taken back by yardmaster: the design went back to draft") {
		t.Errorf("the notes:\n%s", text)
	}

	// The operator takes back what another asked, and --json says the state.
	if _, err := run(t, asker.beadCmd(), "ask", id, "And the docs?", "--context", "the docs."); err != nil {
		t.Fatal(err)
	}
	j := &app{st: st, actor: "mckean"}
	jc := j.beadCmd()
	jc.PersistentFlags().BoolVar(&j.json, "json", false, "print JSON") // as the root command gives it
	out, err = run(t, jc, "ask", "--take-back", id, "3", "answered in the design", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Bead, State string
		Ask         uint64
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || got.Bead != id || got.Ask != 3 || got.State != "taken back" {
		t.Fatalf("--json = %s, %v", out, err)
	}

	// The reason reads - from stdin, as typed: a code span and $( ) stay text.
	ja := &app{st: st, actor: "yardmaster", json: true}
	out, err = run(t, ja.beadCmd(), "ask", id, "And the tests?", "--context", "the tests.")
	if err != nil {
		t.Fatal(err)
	}
	var asked struct{ Ask uint64 }
	if err := json.Unmarshal([]byte(out), &asked); err != nil || asked.Ask == 0 {
		t.Fatalf("ask --json = %s, %v", out, err)
	}
	const reason = "settled in `the design`, $(not run)"
	c := asker.beadCmd()
	c.SetIn(strings.NewReader(reason + "\n\n"))
	out, err = run(t, c, "ask", "--take-back", id, strconv.FormatUint(asked.Ask, 10), "-")
	if err != nil {
		t.Fatal(err)
	}
	if want := "  taken back by yardmaster: " + reason; !strings.Contains(out, want) {
		t.Errorf("take-back - printed no %q:\n%s", want, out)
	}

	help, err := run(t, asker.beadCmd(), "ask", "--help")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"--take-back", `taken back by <who>: <reason>`, "the asker's to do, and the\noperator's"} {
		if !strings.Contains(help, want) {
			t.Errorf("bead ask --help says no %q", want)
		}
	}
}

// bead ask --use records a use of a limited pick and prints the ask with what
// is left on it. A spent pick fails the command, so a script can hold itself to
// it, and the flags every command has go with it.
func TestBeadAskUse(t *testing.T) {
	t.Parallel()
	st, ctx, id := askYard(t)
	asker := &app{st: st, actor: "yardmaster"}
	if _, err := run(t, asker.beadCmd(), append(askArgs(id), "--uses", "1=3")...); err != nil {
		t.Fatal(err)
	}
	if err := st.AnswerAsk(ctx, id, 1, 1, "", "mckean", false, nil, 0); err != nil {
		t.Fatal(err)
	}
	out, err := run(t, asker.beadCmd(), "ask", "--use", id, "1", "upload of build 131")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"mckean picked 1 (Move them now) · 2 uses left\n", "  used ", " by yardmaster: upload of build 131\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("--use printed no %q:\n%s", want, out)
		}
	}
	// A what of - is read from stdin, as typed.
	c := asker.beadCmd()
	c.SetIn(strings.NewReader("upload of `build 132`, $(not run)\n"))
	out, err = run(t, c, "ask", "--use", id, "1", "-")
	if err != nil || !strings.Contains(out, " by yardmaster: upload of `build 132`, $(not run)\n") || !strings.Contains(out, " · 1 use left\n") {
		t.Fatalf("--use - = %v:\n%s", err, out)
	}
	// What the root command gives every command is no flag of a question.
	scripted := &app{st: st, actor: "yardmaster"}
	c = scripted.beadCmd()
	c.PersistentFlags().BoolVar(&scripted.json, "json", false, "print JSON")
	out, err = run(t, c, "ask", "--use", id, "1", "upload of build 133", "--json")
	var got struct{ Bead, State string }
	if err != nil || json.Unmarshal([]byte(out), &got) != nil || got.Bead != id || got.State != "answered" {
		t.Fatalf("--use --json = %v:\n%s", err, out)
	}

	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"ask", "--use", id, "1", "upload of build 134"}, "ask 1 was good for 3 uses and is used up (yardmaster, "},
		{[]string{"ask", "--use", id, "1"}, "--use takes the bead, the ask and what it is for: "},
		{[]string{"ask", "--use", id, "1", "x", "--to", "ada"}, "nothing of a question: not --to"},
		{[]string{"ask", "--use", "--take-back", id, "1", "x"}, "nothing of a question: not --use"},
		{[]string{"ask", "--use", id, "one", "x"}, "want the ask's seq"},
	} {
		if _, err := run(t, asker.beadCmd(), c.args...); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%q = %v, want %q", c.args, err, c.want)
		}
	}
	c = asker.beadCmd()
	c.SetIn(strings.NewReader(" \n"))
	if _, err := run(t, c, "ask", "--use", id, "1", "-"); err == nil ||
		!strings.Contains(err.Error(), "nothing to write: stdin gave no words, so no use of ask 1 on "+id+" is recorded") {
		t.Errorf("--use - with no words = %v", err)
	}

	// bead show files each use under its ask, and draws none as a note.
	shown, err := run(t, asker.beadCmd(), "show", id)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(shown, " · good for 3 uses · used up\n") || strings.Count(shown, "upload of ") != 3 || strings.Contains(shown, `"used"`) {
		t.Errorf("bead show after three uses:\n%s", shown)
	}
	if help, err := run(t, asker.beadCmd(), "ask", "--help"); err != nil || !strings.Contains(help, "--use records one use of a limited pick") {
		t.Errorf("bead ask --help says no --use: %v", err)
	}
}
