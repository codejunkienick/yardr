package herdr

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"unicode"

	"yardr.dev/yardr/internal/peer"
	"yardr.dev/yardr/internal/runner"
	"yardr.dev/yardr/internal/store"
)

// interruptKinds are the harnesses whose turn Escape is known to cancel.
var interruptKinds = map[string]bool{"claude": true, "codex": true, "agy": true}

// ownsPane checks that the pane of handle is still the session's: the
// herdr session the pane was recorded in is the one this runner talks to,
// and the shell recorded for it is the pane's shell now. A reused pane (or
// another herdr session's pane of the same id) fails it, and a handle that
// recorded neither cannot be checked, so it fails too.
func (h *Herdr) ownsPane(ctx context.Context, handle map[string]any) error {
	pane, _ := handle["pane"].(string)
	if pane == "" {
		return fmt.Errorf("handle has no pane")
	}
	if err := h.followSetting(ctx); err != nil {
		return err
	}
	rec, _ := handle[store.HandleHerdrSession].(string)
	if rec == "" || rec != sessionForSocket(h.SocketPath()) {
		return fmt.Errorf("pane %s is not recorded in the herdr session the yard uses", pane)
	}
	pid, ok := runner.UintOf(handle["shell_pid"])
	if !ok || pid == 0 || uint64(h.shellPID(ctx, pane)) != pid {
		return fmt.Errorf("pane %s no longer runs the shell recorded for the session", pane)
	}
	if start, ok := runner.UintOf(handle["shell_start"]); ok && peer.HaveStat() && !peer.Alive(int(pid), start) {
		return fmt.Errorf("pane %s no longer runs the shell recorded for the session", pane)
	}
	return nil
}

// InterruptAgent presses Escape once in the pane of the working agent of
// handle (store.Interrupter), and reports whether it did: false, with
// nothing sent, for an agent a fresh read does not show working or a
// harness without a proven interrupt key, or whose pane shows a dialog or
// login screen in place of its input, or that does not offer the key (the
// turn ended after the status read). The pane is checked to be the
// session's before anything is read and again as the last step before the
// key, so a pane reused meanwhile gets none.
func (h *Herdr) InterruptAgent(ctx context.Context, handle map[string]any) (bool, error) {
	if kind, _ := handle[harnessKind].(string); !interruptKinds[kind] {
		return false, nil
	}
	if err := h.ownsPane(ctx, handle); err != nil {
		return false, err
	}
	if s, err := h.Status(ctx, handle); err != nil || s != "working" {
		return false, err
	}
	pane, _ := handle["pane"].(string)
	// A pane can read working while it draws a dialog or login screen that
	// Escape would answer (cancel) instead of interrupting the turn.
	kind, _ := handle[harnessKind].(string)
	styled, err := h.readPaneStyled(ctx, pane, promptScan)
	if err != nil {
		return false, err
	}
	if dialog, _ := inputDialog(styled, kind); dialog != "" || loginLine(styled, kind) != "" {
		return false, nil
	}
	// The status can read working after the turn ended: only a pane that
	// still draws the harness's offer of the key (not an idle prompt, where
	// Escape opens Claude Code's rewind menu) is sent it.
	if !interruptOffered(styled, kind) {
		return false, nil
	}
	if err := h.ownsPane(ctx, handle); err != nil {
		return false, err
	}
	if err := h.sendKey(ctx, pane, "escape"); err != nil {
		return false, err
	}
	return true, nil
}

var (
	codexInterruptOffer = regexp.MustCompile(`^[•◦] .+ \([0-9hms ]+ • esc to interrupt\)$`)
	agyInterruptOffer   = regexp.MustCompile(`^(esc to cancel|Press up to edit queued messages)( .+)?$`)
)

// interruptOffered looks for Codex's styled status in the nearest nonblank
// row above the input and Antigravity's styled footer below the input. The
// transcript can contain the same words when the turn is already over.
func interruptOffered(styled, kind string) bool {
	plain, plainOnly := unstyledBy(styled, func(faint bool, fg string) bool { return faint || fg != "" })
	last := len(plain) - 1
	for last >= 0 && strings.TrimSpace(plain[last]) == "" {
		last--
	}
	if last < 0 {
		return false
	}
	if kind == "claude" {
		return strings.Contains(plain[last], "esc to interrupt")
	}
	input, _ := inputLine(plain, kind)
	if input < 0 {
		return false
	}
	switch kind {
	case "codex":
		for i := input - 1; i >= 0; i-- {
			if row := strings.TrimSpace(plain[i]); row != "" {
				return codexInterruptOffer.MatchString(row) && endsStyled(plain[i], plainOnly[i])
			}
		}
	case "agy":
		if !agyInterruptOffer.MatchString(strings.TrimSpace(plain[last])) || !endsStyled(plain[last], plainOnly[last]) {
			return false
		}
		for i := input + 1; i < last; i++ {
			if strings.TrimSpace(plain[i]) == "" || isRule(plain[i]) {
				return true
			}
		}
	}
	return false
}

// endsStyled tests the last letter or digit, which the harness draws faint
// or in color. plainOnly has spaces in the positions drawn with either style.
func endsStyled(row, plainOnly string) bool {
	chars, plainChars := []rune(row), []rune(plainOnly)
	for i := len(chars) - 1; i >= 0; i-- {
		if unicode.IsLetter(chars[i]) || unicode.IsDigit(chars[i]) {
			return plainChars[i] == ' '
		}
	}
	return false
}

var _ store.Interrupter = (*Herdr)(nil)
