package herdr

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"yardr.dev/yardr/internal/agents"
	"yardr.dev/yardr/internal/dispatch"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
)

const (
	rule         = "\x1b[0m\x1b[38;5;7m────────────────\x1b[0m\r\n"
	claudeFooter = "  \x1b[0m\x1b[38;5;11m⏵⏵ auto mode on\x1b[0m\x1b[38;5;7m (shift+tab to cycle)\x1b[0m\r\n"
	codexFooter  = " \r\n  \x1b[0m\x1b[38;2;246;226;183mGPT-6-Astra low\x1b[0m · \x1b[0m\x1b[38;2;171;223;167m~/work\x1b[0m\r\n" +
		"  \x1b[0m\x1b[1m?\x1b[0m for shortcuts\r\n"

	claudeEmpty = rule + "❯ \r\n" + rule + claudeFooter
	codexEmpty  = "\x1b[0m\x1b[1m›\x1b[0m \r\n" + codexFooter

	agyNarrowRule   = "─────────────────────────────────────────────────────────────\r\n"
	agyNarrowFooter = "? for shortcuts                   auto · Gemini 4 Neon · high\r\n"
	agyNarrowEmpty  = agyNarrowRule + "\x1b[94m>\x1b[0m \x1b[90mAuto mode: edits & safe commands auto-approved (shift+t...\x1b[0m\r\n" +
		agyNarrowRule + agyNarrowFooter
	agyNotice = " ┃ Gemini 4 Carbon now available!\r\n" +
		" ┃ Both Carbon and Argon are now included as part of the\r\n" +
		" ┃ entire Gemini entitlement, so you can use them for much\r\n" +
		" ┃ longer.\r\n" +
		" ┃ esc to dismiss\r\n" + agyNarrowEmpty
)

// Only Copilot's bar is a rail, a mark that begins every row of an input.
func TestRailMarks(t *testing.T) {
	t.Parallel()
	for _, h := range agents.Harnesses {
		m, known := marksOf(h.Kind)
		if !known {
			continue
		}
		for _, mark := range m.input {
			if got, want := m.rail(mark), h.Kind == "copilot" && mark == '┃'; got != want {
				t.Errorf("%s: rail(%q) = %v, want %v", h.Kind, mark, got, want)
			}
		}
	}
}

// kimiPane is a Kimi pane 80 columns wide with lines typed in its input, as
// an unwrapped read gives it.
func kimiPane(joins string, lines ...string) string {
	const inner = 77
	end := func(i int) string {
		if i < len(joins) && joins[i] == 'j' {
			return ""
		}
		return "\n"
	}
	s := " ✨ earlier message\n\n ● An answer.\n\n ╭" + strings.Repeat("─", inner) + "╮ " + end(0)
	for i, l := range lines {
		l = map[bool]string{true: " > ", false: "   "}[i == 0] + l
		s += " │" + l + strings.Repeat(" ", inner-ansi.StringWidth(l)) + "│ " + end(i+1)
	}
	return s + " ╰" + strings.Repeat("─", inner) + "╯\n Never Ask  K3 thinking: high  ~\n context: 4% (34.9k/1M)\n"
}

// inputHerdr is a fake herdr whose agent is idle and takes every prompt it is sent.
func inputHerdr(t *testing.T, mark, empty string) (h *Herdr, calls func() string, screen func(string)) {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "calls")
	screen = func(s string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "screen"), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	screen(empty)
	h = &Herdr{Socket: fakeHerdrAPI(t, log), Bin: deafHerdrBin(t, `cd `+dir+`
printf '%s\n' "$*" >> calls
case "$1 $2" in
  "agent prompt") echo "`+mark+` $4" >> taken; answer working ;;
  "pane read") cat taken 2>/dev/null
    case "$*" in
      *ansi*) cat screen ;;
      *) sed "s/$(printf '\033')\[[0-9;]*m//g" screen ;;
    esac ;;
  "agent get") echo '{"result":{"agent":{"agent_status":"idle"}}}' ;;
  *) echo '{"result":{"type":"ok"}}' ;;
esac`)}
	return h, func() string { return readCalls(t, log) }, screen
}

// These harness offers are dismissed with Esc as soon as they appear, once
// per appearance.
func TestInputDialogDismissesOffersWithEsc(t *testing.T) {
	t.Parallel()
	for word, want := range map[string]bool{
		"auto_mode_setup": true, "rate_limit_switch": true, "notice": true, "cache_menu": false, "": false,
	} {
		if got := CancelsDialog(word); got != want {
			t.Errorf("CancelsDialog(%q) = %v; want %v", word, got, want)
		}
	}
	for name, tc := range map[string]struct {
		kind, offer, empty, dialog, line string
	}{
		"claude auto mode": {
			kind: "claude", empty: claudeEmpty,
			offer: "────────────────────────────────────────────────────────────\n" +
				" Teach auto mode about your environment?\n" +
				"\n Auto mode works better when it knows your environment. Takes about a minute.\n" +
				"\n ❯ 1. Yes\n   2. Not now\n   3. Don't show again\n" +
				"\n Enter to confirm · Esc to cancel\n",
			dialog: "auto_mode_setup", line: "Teach auto mode about your environment?",
		},
		"codex rate-limit switch": {
			kind: "codex", empty: codexEmpty,
			offer: "■ You’ve hit your usage limit for gpt-6-astra. Switch to another model now, or try again at Oct 28th, 2026 2:08 AM.\n" +
				"  Approaching rate limits\n" +
				"  Switch to gpt-6-luna for lower credit usage?\n\n\n" +
				"› 1. Switch to gpt-6-luna                   Fast and affordable model for easier\n" +
				"                                            tasks.\n" +
				"  2. Keep current model\n\n  enter select · esc back\n",
			dialog: "rate_limit_switch", line: "Approaching rate limits",
		},
		"agy notice": {
			kind: "agy", empty: agyNarrowEmpty, offer: agyNotice,
			dialog: "notice", line: "┃ esc to dismiss",
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			log := filepath.Join(dir, "calls")
			pane := filepath.Join(dir, "pane")
			if err := os.WriteFile(pane, []byte(tc.offer), 0o600); err != nil {
				t.Fatal(err)
			}
			bin := deafHerdrBin(t, `case "$1 $2" in
  "pane read") cat `+pane+` ;;
  "pane send-keys") echo "$3 $4" >> `+log+` ;;
esac`)
			h := &Herdr{Bin: bin}
			handle := map[string]any{"pane": "p1", harnessKind: tc.kind}
			for i := 0; i < 2; i++ {
				dialog, line, err := h.InputDialog(context.Background(), handle)
				if err != nil || dialog != tc.dialog || line != tc.line {
					t.Fatalf("InputDialog = %q, %q, %v; want %q, %q", dialog, line, err, tc.dialog, tc.line)
				}
			}
			got, err := os.ReadFile(log)
			if err != nil || strings.TrimSpace(string(got)) != "p1 escape" {
				t.Fatalf("keys sent = %q, %v; want one escape", got, err)
			}
			if err := os.WriteFile(pane, []byte(tc.empty), 0o600); err != nil {
				t.Fatal(err)
			}
			if dialog, _, err := h.InputDialog(context.Background(), handle); err != nil || dialog != "" {
				t.Fatalf("after dialog cleared, InputDialog = %q, %v", dialog, err)
			}
			if err := os.WriteFile(pane, []byte(tc.offer), 0o600); err != nil {
				t.Fatal(err)
			}
			if dialog, _, err := h.InputDialog(context.Background(), handle); err != nil || dialog != tc.dialog {
				t.Fatalf("second offer, InputDialog = %q, %v; want %q", dialog, err, tc.dialog)
			}
			if got, err := os.ReadFile(log); err != nil || strings.Count(string(got), "escape") != 2 {
				t.Fatalf("keys after second offer = %q, %v; want two escapes", got, err)
			}
		})
	}
}

func nudgedHerdr(t *testing.T) (h *Herdr, calls func() string, mode func(string)) {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "calls")
	mode = func(m string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "mode"), []byte(m), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mode("")
	h = &Herdr{Socket: fakeHerdrAPI(t, log), Bin: deafHerdrBin(t, `cd `+dir+`
printf '%s\n' "$*" >> calls
case "$1 $2" in
  "agent prompt")
    if [ "$(cat mode)" = refuse ]; then answer refused; fi
    echo "❯ $4" >> taken; answer working ;;
  "pane read") cat taken 2>/dev/null; echo "────"; echo "❯ "; echo "────"; echo "  ? for shortcuts" ;;
  "agent get") echo '{"result":{"agent":{"agent_status":"idle"}}}' ;;
  *) echo '{"result":{"type":"ok"}}' ;;
esac`)}
	return h, func() string { return readCalls(t, log) }, mode
}

// A nudge goes out with herdr's wait; an agent at a dialog is typed nothing
// and records one nudge_held until the dialog clears.
func TestNudgeGoesOutWithHerdrsWait(t *testing.T) {
	t.Parallel()
	h, calls, mode := nudgedHerdr(t)
	ctx := context.Background()
	s := storetest.New(t)
	d := &dispatch.Dispatcher{Store: s, Runners: map[string]dispatch.Runner{"herdr": h}, PromptSettle: time.Hour, PromptWait: -1}
	if _, err := s.PutCrew(ctx, store.CrewMember{Name: "yardmaster", Runner: "herdr", Dir: t.TempDir(),
		Config: map[string]any{"kind": "claude"}}, "me"); err != nil {
		t.Fatal(err)
	}
	pass := func(n int) {
		t.Helper()
		for range n {
			if err := d.Reconcile(ctx); err != nil {
				t.Fatal(err)
			}
		}
	}
	pass(3)
	r, err := s.GetCrew(ctx, "yardmaster")
	if err != nil || !r.Live() || r.Handle[store.PendingPrompt] != nil {
		t.Fatalf("crew member = %+v %v", r, err)
	}
	pane, _ := r.Handle["pane"].(string)
	nudges := func() int { return strings.Count(calls(), "agent prompt "+r.Handle["agent"].(string)+" yardr: ") }
	events := func(kind string) (n int, last store.Event) {
		t.Helper()
		evs, err := s.Events(ctx, r.Journal, 200)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range evs {
			if e.Kind == kind {
				n, last = n+1, e
			}
		}
		return n, last
	}

	mode("refuse")
	if err := s.Mail(ctx, "yardmaster", "second", "chris"); err != nil {
		t.Fatal(err)
	}
	pass(3)
	if held, ev := events("nudge_held"); held != 1 || ev.Data["pane"] != pane || !strings.Contains(fmt.Sprint(ev.Data["reason"]), "dialog") {
		t.Fatalf("at a dialog: nudge_held %d times (%+v)\n%s", held, ev.Data, calls())
	}
	asked := nudges()
	mode("")
	pass(3)
	if nudges() != asked+1 || !strings.Contains(calls(), " --wait --until working --until blocked --timeout 6000\n") {
		t.Fatalf("after dialog: nudges %d -> %d\n%s", asked, nudges(), calls())
	}
}

func idleKimi(t *testing.T) (h *Herdr, calls func() string, mode func(string)) {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "calls")
	mode = func(m string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "mode"), []byte(m), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mode("")
	h = &Herdr{Socket: fakeHerdrAPI(t, log), Bin: deafHerdrBin(t, `cd `+dir+`
printf '%s\n' "$*" >> calls
case "$1 $2" in
  "agent prompt")
    case "$(cat mode)" in
      menu) answer idle ;;
      asks) echo menu > mode; answer idle ;;
    esac
    echo " ✨ $4" >> taken; answer working ;;
  "pane read")
    cat taken 2>/dev/null
    if [ "$(cat mode)" = menu ]; then
      echo " ────────────────────────────────────────────────────────────"
      echo "  This session has been idle for 44m and is ~198k tokens."
      echo "  ↑↓ navigate · Enter select · Esc cancel"
      echo "  Cache expired — the next message re-sends the entire history at full price."
      echo "   ❯ Compact and continue    one-time compact cost · cheapest way to keep this topic"
      echo " ────────────────────────────────────────────────────────────"
    else
      echo " ╭──────────────────────────────────────╮"
      if [ "$(cat mode)" = draft ]; then echo " │ > half a thought                     │"; else echo " │ >                                    │"; fi
      echo " ╰──────────────────────────────────────╯"
    fi
    echo " Ask When Needed  K3 thinking: high  ~         ctrl+o expand" ;;
  "agent get") echo '{"result":{"agent":{"agent_status":"idle"}}}' ;;
  *) echo '{"result":{"type":"ok"}}' ;;
esac`)}
	return h, func() string { return readCalls(t, log) }, mode
}

// Kimi's idle cache menu holds nudges back and logs one nudge_held until answered.
// A nudge it was typed nothing of is typed once the menu is gone; one it
// answered with the menu stalled, so the session is held (session_stalled)
// and nothing is typed until a person lifts the hold.
func TestNudgeAtKimisCacheMenuIsToldOfOnce(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, mode string
		typed      int // nudges typed at the menu
		stalls     int // session_stalled events: the holds it sets
	}{
		{"the menu is open when the nudge is due", "menu", 0, 0},
		{"the nudge is what Kimi answers with the menu", "asks", 1, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			h, calls, mode := idleKimi(t)
			ctx := context.Background()
			s := storetest.New(t)
			d := &dispatch.Dispatcher{Store: s, Runners: map[string]dispatch.Runner{"herdr": h}, PromptSettle: time.Hour, PromptWait: -1}
			if _, err := s.PutCrew(ctx, store.CrewMember{Name: "brakeman", Runner: "herdr", Dir: t.TempDir(),
				Config: map[string]any{"kind": "kimi"}}, "me"); err != nil {
				t.Fatal(err)
			}
			pass := func(n int) {
				t.Helper()
				for range n {
					if err := d.Reconcile(ctx); err != nil {
						t.Fatal(err)
					}
				}
			}
			pass(3)
			r, err := s.GetCrew(ctx, "brakeman")
			if err != nil || !r.Live() || r.Handle[store.PendingPrompt] != nil {
				t.Fatalf("crew member = %+v %v", r, err)
			}
			pane, _ := r.Handle["pane"].(string)
			nudges := func() int { return strings.Count(calls(), "agent prompt "+r.Handle["agent"].(string)+" yardr: ") }
			keys := func() int { return strings.Count(calls(), "pane send-keys "+pane) }
			held := func() (n int, last store.Event) {
				t.Helper()
				evs, err := s.Events(ctx, r.Journal, 200)
				if err != nil {
					t.Fatal(err)
				}
				for _, e := range evs {
					if e.Kind == "nudge_held" {
						n, last = n+1, e
					}
				}
				return n, last
			}
			if err := s.Mail(ctx, "brakeman", "first", "chris"); err != nil {
				t.Fatal(err)
			}
			pass(2)
			if n, _ := held(); nudges() != 1 || n != 0 {
				t.Fatalf("without menu: nudged %d, held %d\n%s", nudges(), n, calls())
			}

			mode(c.mode)
			if err := s.Mail(ctx, "brakeman", "deploy freeze", "chris"); err != nil {
				t.Fatal(err)
			}
			pass(1)
			n, ev := held()
			if n != 1 || ev.Data["reason"] != "dialog" || ev.Data["dialog"] != "cache_menu" || ev.Data["pane"] != pane {
				t.Fatalf("at menu: held %d (%+v)\n%s", n, ev.Data, calls())
			}
			if err := s.Mail(ctx, "brakeman", "second", "chris"); err != nil {
				t.Fatal(err)
			}
			pass(3)
			if n, _ := held(); n != 1 || nudges() != 1+c.typed || keys() != 0 {
				t.Fatalf("with menu open: held %d, nudged %d, keys %d; want 1, %d, 0\n%s", n, nudges(), keys(), 1+c.typed, calls())
			}
			mode("")
			pass(2)
			stalls := 0
			evs, err := s.Events(ctx, r.Journal, 200)
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range evs {
				if e.Kind == "session_stalled" {
					stalls++
				}
			}
			// Where the menu took the nudge's place the session is held, and
			// the mail stays due: nothing is typed on the passes after the menu
			// is gone. Where nothing was typed the nudge is typed at once.
			const want = 2
			if n, _ := held(); n != 1 || nudges() != want || stalls != c.stalls || keys() != 0 {
				t.Fatalf("after menu: held %d, nudged %d (want %d), session_stalled %d (want %d), keys %d\n%s", n, nudges(), want, stalls, c.stalls, keys(), calls())
			}
			if c.stalls > 0 {
				if lifted, err := s.ClearNudgeHold(ctx, "brakeman"); err != nil || !lifted {
					t.Fatalf("ClearNudgeHold = %v, %v; want the hold lifted", lifted, err)
				}
				pass(2)
				if nudges() != want+1 || keys() != 0 {
					t.Fatalf("after the hold was lifted: nudged %d, keys %d; want %d, 0\n%s", nudges(), keys(), want+1, calls())
				}
			}
		})
	}
}

// With pre_nudge_gate unset, yardr guards no person's unfinished text: a
// nudge is typed into an input that holds some, and nothing says it was held.
func TestNudgeIsTypedOverUnfinishedTextInTheInput(t *testing.T) {
	t.Parallel()
	h, calls, mode := idleKimi(t)
	ctx := context.Background()
	s := storetest.New(t)
	d := &dispatch.Dispatcher{Store: s, Runners: map[string]dispatch.Runner{"herdr": h}, PromptSettle: time.Hour, PromptWait: -1}
	if _, err := s.PutCrew(ctx, store.CrewMember{Name: "brakeman", Runner: "herdr", Dir: t.TempDir(),
		Config: map[string]any{"kind": "kimi"}}, "me"); err != nil {
		t.Fatal(err)
	}
	pass := func(n int) {
		t.Helper()
		for range n {
			if err := d.Reconcile(ctx); err != nil {
				t.Fatal(err)
			}
		}
	}
	pass(3)
	mode("draft")
	if err := s.Mail(ctx, "brakeman", "deploy freeze", "chris"); err != nil {
		t.Fatal(err)
	}
	pass(2)
	r, err := s.GetCrew(ctx, "brakeman")
	if err != nil {
		t.Fatal(err)
	}
	held, err := s.Events(ctx, r.Journal, 200)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range held {
		if e.Kind == "nudge_held" {
			t.Fatalf("a nudge was held: %+v", e.Data)
		}
	}
	if n := strings.Count(calls(), "agent prompt "+r.Handle["agent"].(string)+" yardr: "); n != 1 {
		t.Fatalf("nudged %d times over the unfinished text, want once\n%s", n, calls())
	}
}

func TestRowsOfALineAsLongAsAnAgentLikes(t *testing.T) {
	t.Parallel()
	const width = 100000
	bottom := "╰" + strings.Repeat("─", width-2) + "╯"
	for name, row := range map[string]string{
		"edges alone": strings.Repeat("│", width-1) + "x" + strings.Repeat("│", width),
		"many rows":   strings.Repeat("│"+strings.Repeat("x", 98)+"│", 20000),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w, b := width, bottom
			if name == "many rows" {
				w, b = 100, "╰"+strings.Repeat("─", 98)+"╯"
			}
			done := make(chan int, 1)
			go func() {
				rows := rowsOf("kimi", []string{"│ > hi", row, b})
				done <- len(rows)
			}()
			select {
			case n := <-done:
				if name == "many rows" && n != 20002 {
					t.Errorf("rows of a box %d wide: %d, want 20002", w, n)
				}
			case <-time.After(20 * time.Second):
				t.Fatalf("a box %d wide was not read in 20s", w)
			}
		})
	}
}
