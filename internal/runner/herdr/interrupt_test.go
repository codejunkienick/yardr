package herdr

import (
	"context"
	"embed"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"yardr.dev/yardr/internal/store"
)

// interruptHerdr is a herdr whose pane p1 has the shell the test process
// stands for, whose agent a1 reads status, and whose process-info answers
// the other pid from the nth read on (0: never). It logs what it is asked.
func interruptHerdr(t *testing.T, status string, otherFrom int) (*Herdr, func() string) {
	t.Helper()
	return interruptHerdrScreen(t, status, otherFrom, "")
}

// interruptHerdrScreen is interruptHerdr whose pane reads as screen.
func interruptHerdrScreen(t *testing.T, status string, otherFrom int, screen string) (*Herdr, func() string) {
	t.Helper()
	dir := t.TempDir()
	calls, count, scr := filepath.Join(dir, "calls"), filepath.Join(dir, "count"), filepath.Join(dir, "screen")
	if err := os.WriteFile(scr, []byte(screen), 0o644); err != nil {
		t.Fatal(err)
	}
	h := &Herdr{Socket: SessionSocket("")}
	h.Bin = deafHerdrBin(t, `printf '%s\n' "$*" >> `+calls+`
case "$1 $2" in
  "pane process-info")
    n=$(cat `+count+` 2>/dev/null || echo 0); n=$((n+1)); echo $n > `+count+`
    pid=`+fmt.Sprint(os.Getpid())+`
    if [ `+fmt.Sprint(otherFrom)+` -gt 0 ] && [ $n -ge `+fmt.Sprint(otherFrom)+` ]; then pid=1; fi
    echo '{"result":{"process_info":{"pane_id":"p1","shell_pid":'$pid'}}}' ;;
  "agent get") echo '{"result":{"agent":{"agent":"claude","agent_status":"`+status+`"}}}' ;;
  "pane read") cat `+scr+` ;;
  "pane send-keys") ;;
  *) echo '{"result":{"type":"ok"}}' ;;
esac`)
	return h, func() string { return readCalls(t, calls) }
}

func interruptHandle(extra map[string]any) map[string]any {
	handle := map[string]any{"agent": "a1", "pane": "p1", harnessKind: "claude",
		"shell_pid": os.Getpid(), store.HandleHerdrSession: "default"}
	for k, v := range extra {
		handle[k] = v
	}
	return handle
}

// A working agent of a pane its session still owns gets Escape once.
func TestInterruptAgentPressesEscape(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ kind, screen string }{
		{"claude", "claude-working"},
		{"codex", "codex-working"},
		{"agy", "agy-working"},
		{"agy", "agy-queued"},
	} {
		t.Run(tc.screen, func(t *testing.T) {
			t.Parallel()
			h, calls := interruptHerdrScreen(t, "working", 0, capture(t, tc.screen))
			sent, err := h.InterruptAgent(context.Background(), interruptHandle(map[string]any{harnessKind: tc.kind}))
			if err != nil || !sent {
				t.Fatalf("InterruptAgent = %v, %v; want sent", sent, err)
			}
			log := calls()
			if strings.Count(log, "pane send-keys p1 escape") != 1 || strings.Count(log, "send-keys") != 1 {
				t.Fatalf("want exactly one Escape:\n%s", log)
			}
		})
	}
}

//go:embed testdata/interrupt/*.ansi
var interruptCaptures embed.FS

// capture reads a real pane capture of a working or just-interrupted agent.
func capture(t *testing.T, name string) string {
	t.Helper()
	b, err := interruptCaptures.ReadFile("testdata/interrupt/" + name + ".ansi")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A pane that reads working but no longer offers the key (the turn ended)
// is sent nothing: on an idle Claude Code Escape opens the rewind menu.
func TestInterruptAgentSendsNothingWithoutTheOffer(t *testing.T) {
	t.Parallel()
	codexAfter := capture(t, "codex-after")
	const banner = "■ Conversation interrupted - use /feedback if something went wrong"
	const quote = "• Working (3s • esc to interrupt)"
	if !strings.Contains(codexAfter, banner) {
		t.Fatalf("codex-after.ansi lacks %q", banner)
	}
	for _, tc := range []struct{ name, kind, screen string }{
		{"claude", "claude", capture(t, "claude-after")},
		{"codex", "codex", codexAfter},
		{"agy", "agy", capture(t, "agy-after")},
		{"codex quotes the hint", "codex", strings.Replace(codexAfter, banner, quote, 1)},
		{"codex hint in the transcript", "codex", strings.Replace(codexAfter, banner, "\x1b[2m"+quote+"\x1b[0m\r\n\r\n• Done.", 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h, calls := interruptHerdrScreen(t, "working", 0, tc.screen)
			sent, err := h.InterruptAgent(context.Background(), interruptHandle(map[string]any{harnessKind: tc.kind}))
			if err != nil || sent {
				t.Fatalf("InterruptAgent = %v, %v; want not sent, no error", sent, err)
			}
			if strings.Contains(calls(), "send-keys") {
				t.Fatalf("keys sent to a pane with no offer:\n%s", calls())
			}
		})
	}
}

// No key goes to a pane whose recorded shell is not the one it runs now, or
// that belongs to another herdr session, or that changed hands between the
// read and the key, though its agent reads working.
func TestInterruptAgentSendsNothingToAReusedPane(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		other int
		extra map[string]any
	}{
		"reused pane":         {1, nil},
		"reused at the key":   {2, nil},
		"other herdr session": {0, map[string]any{store.HandleHerdrSession: "other"}},
		"no recorded session": {0, map[string]any{store.HandleHerdrSession: ""}},
		"no recorded shell":   {0, map[string]any{"shell_pid": nil}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h, calls := interruptHerdrScreen(t, "working", c.other, capture(t, "claude-working"))
			sent, err := h.InterruptAgent(context.Background(), interruptHandle(c.extra))
			if err == nil || sent {
				t.Fatalf("InterruptAgent = %v, %v; want a refusal", sent, err)
			}
			if strings.Contains(calls(), "send-keys") {
				t.Fatalf("keys sent to a pane the session no longer owns:\n%s", calls())
			}
		})
	}
}

// An agent that does not read working, or a harness with no proven key,
// is sent nothing and is no error.
func TestInterruptAgentSendsNothingToAnAgentThatIsNotWorking(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		status string
		kind   string
	}{
		"idle":    {"idle", "claude"},
		"blocked": {"blocked", "claude"},
		"kimi":    {"working", "kimi"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h, calls := interruptHerdr(t, c.status, 0)
			sent, err := h.InterruptAgent(context.Background(), interruptHandle(map[string]any{harnessKind: c.kind}))
			if err != nil || sent {
				t.Fatalf("InterruptAgent = %v, %v; want not sent, no error", sent, err)
			}
			if strings.Contains(calls(), "send-keys") {
				t.Fatalf("keys sent:\n%s", calls())
			}
		})
	}
}

// A working agent whose pane draws a dialog or login screen is sent nothing:
// Escape would answer the dialog, not cancel the turn.
func TestInterruptAgentSendsNothingAtADialog(t *testing.T) {
	t.Parallel()
	const dialog = "────────────────────────────────────────────────────────────\n" +
		" Teach auto mode about your environment?\n" +
		"\n ❯ 1. Yes\n   2. Not now\n" +
		"\n Enter to confirm · Esc to cancel\n"
	const login = "Select login method:\n❯ 1. Claude account with subscription · Pro, Max, Team, or Enterprise\n"
	for name, screen := range map[string]string{"dialog": dialog, "login": login} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h, calls := interruptHerdrScreen(t, "working", 0, screen)
			sent, err := h.InterruptAgent(context.Background(), interruptHandle(nil))
			if err != nil || sent {
				t.Fatalf("InterruptAgent = %v, %v; want not sent, no error", sent, err)
			}
			if strings.Contains(calls(), "send-keys") {
				t.Fatalf("keys sent to a pane at a dialog:\n%s", calls())
			}
		})
	}
}
