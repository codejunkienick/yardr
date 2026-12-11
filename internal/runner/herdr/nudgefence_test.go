package herdr

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/internal/dispatch"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
)

func fakeNudgeHerdr(t *testing.T, status, paneID, screen string) (*Herdr, func() string) {
	t.Helper()
	dir := t.TempDir()
	logPath, screenPath := filepath.Join(dir, "calls"), filepath.Join(dir, "screen")
	if err := os.WriteFile(screenPath, []byte(screen), 0o600); err != nil {
		t.Fatal(err)
	}
	bin := deafHerdrBin(t, `printf '%s\n' "$*" >> `+logPath+`
case "$1 $2" in
  "agent get") printf '{"result":{"agent":{"name":"ym-1","pane_id":"%s","agent_status":"%s"}}}\n' '`+paneID+`' '`+status+`' ;;
  "pane read") cat `+screenPath+` ;;
  "agent prompt") echo '{"result":{"agent":{"agent_status":"working"}}}' ;;
  *) echo '{"result":{"type":"ok"}}' ;;
esac`)
	return &Herdr{Bin: bin}, func() string { return readCalls(t, logPath) }
}

func TestNudgeBindsLivePaneAndHonorsSendFence(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h, calls := fakeNudgeHerdr(t, "idle", "p1", "❯ \n")
	handle := map[string]any{"agent": "ym-1", "pane": "p1", harnessKind: "claude"}
	if err := h.Nudge(ctx, handle, "check inbox"); err != nil {
		t.Fatalf("default Nudge: %v", err)
	}
	if got := calls(); !strings.Contains(got, "agent prompt ym-1 check inbox --wait") || strings.Contains(got, "agent prompt p1") {
		t.Fatalf("default Nudge did not submit by agent name:\n%s", got)
	}
	okFence := dispatch.WithSendFence(ctx, func(context.Context) error { return nil })
	beforeGated := calls()
	if err := h.Nudge(okFence, handle, "gated inbox"); err != nil {
		t.Fatalf("gated Nudge: %v", err)
	}
	if got := calls()[len(beforeGated):]; !strings.Contains(got, "agent prompt p1 gated inbox --wait") || strings.Contains(got, "agent prompt ym-1") {
		t.Fatalf("gated Nudge did not bind to approved pane p1:\n%s", got)
	}
	fenced := dispatch.WithSendFence(ctx, func(context.Context) error { return errors.New("stale target") })
	before := calls()
	if err := h.Nudge(fenced, handle, "blocked"); !errors.Is(err, dispatch.ErrSendFenced) {
		t.Fatalf("fenced Nudge err = %v, want ErrSendFenced", err)
	}
	if after := calls()[len(before):]; strings.Contains(after, "agent prompt") || strings.Contains(after, "send-keys") {
		t.Fatalf("fenced calls typed into pane:\n%s", after)
	}
}

func TestDefaultNudgeAfterWorkspaceMove(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	logPath := filepath.Join(t.TempDir(), "calls")
	bin := deafHerdrBin(t, `printf '%s\n' "$*" >> "`+logPath+`"
case "$1 $2" in
  "agent get") echo '{"result":{"agent":{"name":"ym-1","agent":"claude","pane_id":"w2:p1","agent_status":"idle"}}}' ;;
  "pane read") [ "$3" = "w2:p1" ] && printf '────\n❯ \n────\n' || { echo '{"error":{"code":"pane_not_found","message":"old pane gone"}}' >&2; exit 1; } ;;
  "agent prompt") [ "$3" = "ym-1" ] && echo '{"result":{"agent":{"agent_status":"working"}}}' || { echo '{"error":{"code":"agent_not_found","message":"previous pane id is gone"}}' >&2; exit 1; } ;;
  *) echo '{"result":{"type":"ok"}}' ;;
esac`)
	h, s := &Herdr{Bin: bin}, storetest.New(t)
	handle := map[string]any{"agent": "ym-1", "pane": "w1:p1", harnessKind: "claude"}
	if _, err := s.PutCrew(ctx, store.CrewMember{Name: "yardmaster", Runner: "herdr", Dir: t.TempDir(), Config: map[string]any{"kind": "claude"}}, "me"); err != nil {
		t.Fatal(err)
	}
	for _, err := range []error{s.CrewStarted(ctx, "yardmaster", handle), s.Mail(ctx, "yardmaster", "hello after move", "chris")} {
		if err != nil {
			t.Fatal(err)
		}
	}
	d := &dispatch.Dispatcher{Store: s, Runners: map[string]dispatch.Runner{"herdr": h}, PromptSettle: time.Hour, PromptWait: -1}
	if err := d.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if got := readCalls(t, logPath); !strings.Contains(got, "agent prompt ym-1 yardr: ") || strings.Contains(got, "agent prompt w1:p1") || strings.Contains(got, "pane read w1:p1") {
		t.Fatalf("moved default nudge calls = %q", got)
	}
	if r, err := s.GetCrew(ctx, "yardmaster"); err != nil || r.Notified == 0 {
		t.Fatalf("crew after moved nudge: notified=%d err=%v", r.Notified, err)
	}
	fenced := dispatch.WithSendFence(ctx, func(fctx context.Context) error { return h.CheckNudgePane(fctx, handle) })
	if err := h.Nudge(fenced, handle, "gated"); !errors.Is(err, dispatch.ErrSendFenced) {
		t.Fatalf("gated Nudge on moved agent = %v, want ErrSendFenced", err)
	}
	if err := h.SubmitPrompt(fenced, handle); !errors.Is(err, dispatch.ErrSendFenced) {
		t.Fatalf("fenced SubmitPrompt on moved agent = %v, want ErrSendFenced", err)
	}
	if got := readCalls(t, logPath); strings.Contains(got, "send-keys") {
		t.Fatalf("fenced SubmitPrompt sent keys:\n%s", got)
	}
}
