package herdr

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/charmbracelet/x/ansi"

	"yardr.dev/yardr/internal/agents"
	"yardr.dev/yardr/internal/dispatch"
	"yardr.dev/yardr/internal/store"
)

// HarnessScreen reports whether the pane of handle shows the screen of its
// harness, which is known by the mark of its input (dispatch.ScreenWatcher).
// known is false where yardr cannot tell: a kind whose mark it does not
// know, a handle without a pane, a pane that cannot be read.
//
// Found live (yardr-bcx5): three Codex sessions started while a release of
// Codex was out, and each upgraded itself in its pane before it drew
// anything (`brew upgrade --cask codex`, for minutes). herdr had them idle,
// and the first prompt was typed into brew's output, then three times more
// by the dispatcher in thirty seconds, and given up. A pane that has not
// shown the harness's input is no place to type: the prompt waits for it.
func (h *Herdr) HarnessScreen(ctx context.Context, handle map[string]any) (up, known bool) {
	kind, _ := handle[harnessKind].(string)
	m, ok := marksOf(kind)
	pane, _ := handle["pane"].(string)
	if !ok || pane == "" {
		return false, false
	}
	text, err := h.readPane(ctx, pane, promptScan)
	if err != nil {
		return false, false
	}
	lines := rowsOf(kind, strings.Split(text, "\n"))
	return slices.ContainsFunc(lines, m.begins), true
}

// inputMarks begin the first line of a harness's input: Claude Code's "❯"
// and Codex's "›". Both draw their input at the bottom of the pane and begin
// a message they took with the same mark, further up. They are what a pane
// is read by when the marks of its own kind do not tell.
var inputMarks = []string{"❯", "›"}

// paneMarks are the marks the pane of a harness kind is read by: input
// is a rune for each way the harness draws its input, each beginning the
// first line of it (see agents.InputMark), and message a message it took,
// which it echoes above the input. edge, for a kind that draws its input in
// a box, is the side of the box.
type paneMarks struct {
	input, message, edge string
}

// marksOf is the marks of a harness kind, and whether yardr knows them.
func marksOf(kind string) (paneMarks, bool) {
	h, _ := agents.Lookup(kind)
	m := h.Marks
	return paneMarks{input: m.Input, message: m.Message, edge: m.Edge}, m.Input != ""
}

// markOf is the mark of the input that begins line, and whether one does.
func (m paneMarks) markOf(line string) (rune, bool) {
	if m.edge != "" && !strings.HasPrefix(strings.TrimSpace(line), m.edge) {
		return 0, false
	}
	mark, _, ok := agents.InputMark(m.input, m.unboxed(line))
	return mark, ok
}

// begins reports whether line is the first of the input.
func (m paneMarks) begins(line string) bool {
	_, ok := m.markOf(line)
	return ok
}

// rail reports whether mark, one that begins a line of the input, is
// repeated on every row of it: Copilot CLI's bar "┃" is, wrapped text or
// not. A mark that begins a message the harness took too (Claude Code's
// "❯", Codex's "›") is a prompt and comes once: with it a row above the
// input is a message, never part of it. A kind that names no message mark
// has no way to tell the two, and its input is one line; one whose input is
// in a box tells its rows by the edge, and its mark is on the first row only.
func (m paneMarks) rail(mark rune) bool {
	return m.edge == "" && m.message != "" && !strings.ContainsRune(m.message, mark)
}

// firstRow is where the input that line i of lines is a row of begins: the
// first of the lines up to i that begin with the same mark, where the mark
// is a rail (see rail), else i. The input is the last line that begins with
// a mark, which for a rail is its last row, and what was typed of a prompt
// that wraps starts on the first.
func (m paneMarks) firstRow(lines []string, i int) int {
	mark, ok := m.markOf(lines[i])
	if !ok || !m.rail(mark) {
		return i
	}
	for i > 0 {
		if above, ok := m.markOf(lines[i-1]); !ok || above != mark {
			break
		}
		i--
	}
	return i
}

// unboxed is line without the white space around it and, for a kind that
// draws its input in a box, without the box's edges.
func (m paneMarks) unboxed(line string) string {
	line = strings.TrimSpace(line)
	if m.edge == "" {
		return line
	}
	return strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(line, m.edge), m.edge))
}

// rowsOf splits unwrapped lines of a boxed harness so each row of its box is
// its own line. Lines of a kind without a box edge are returned unchanged.
func rowsOf(kind string, plain []string) (rows []string) {
	m, _ := marksOf(kind)
	edge := []rune(m.edge)
	width := boxWidth(plain)
	if len(edge) != 1 || width == 0 {
		return plain
	}
	for _, l := range plain {
		rs := []rune(l)
		cuts := rowCuts(rs, edge[0], width)
		if len(cuts) < 2 {
			rows = append(rows, l)
			continue
		}
		for _, c := range cuts {
			rows = append(rows, string(rs[c[0]:c[1]]))
		}
	}
	return rows
}

// boxWidth is the width of the box a pane's input is drawn in, corner to
// corner: that of the last bottom of a box that ends a line, 0 for a pane
// with none. The input is the last box a harness draws. A bottom may have
// words in it (see isBottom), from its last "╰─" on.
func boxWidth(plain []string) int {
	for i := len(plain) - 1; i >= 0; i-- {
		rs := []rune(strings.TrimSpace(plain[i]))
		j := len(rs) - 1
		if j < 1 || rs[j] != '╯' || rs[j-1] != '─' {
			continue
		}
		for j--; j > 0 && !(rs[j] == '╰' && rs[j+1] == '─'); j-- {
		}
		if rs[j] == '╰' {
			return ansi.StringWidth(string(rs[j:]))
		}
	}
	return 0
}

// rowCuts is where the rows of a box width wide, joined in line, begin and
// end: a row runs from an edge to the edge width cells on, and the box's top
// and bottom are rules of that width. White space before a row is cut with
// it. What is neither is one last part, down to the line's end.
func rowCuts(line []rune, edge rune, width int) (cuts [][2]int) {
	for from := 0; ; {
		at := from
		for at < len(line) && unicode.IsSpace(line[at]) {
			at++
		}
		if at == len(line) {
			return cuts
		}
		end := -1
		switch {
		case line[at] == edge:
			// Cells, not runes: a row with a wide character has fewer runes
			// than the box has columns. An edge short of the width is of the
			// text. The cells are counted on from edge to edge, each part of
			// the line once: the line is an agent's to draw, as long as it
			// likes, and the daemon reads it on every pass.
			cells, last := 0, at
			for k := at + 1; k < len(line) && end < 0; k++ {
				if line[k] != edge {
					continue
				}
				cells += ansi.StringWidth(string(line[last : k+1]))
				last = k + 1
				switch {
				case cells == width:
					end = k + 1
				case cells > width:
					k = len(line)
				}
			}
		case at+width <= len(line) && isRule(string(line[at:at+width])) &&
			(at+width == len(line) || unicode.IsSpace(line[at+width])):
			end = at + width
		}
		if end < 0 {
			return append(cuts, [2]int{from, len(line)})
		}
		cuts = append(cuts, [2]int{from, end})
		from = end
	}
}

// promptPlace finds prompt in the text of a pane whose harness is of kind:
// taken when it shows above the agent's input (the harness echoed it as a
// sent message), typed when it shows only in the input. The input is what
// the pane holds from its last line that begins with an input mark (the
// first row of it, for a rail: see firstRow): a harness draws its input
// below everything it has printed, so a prompt it took has an input, empty
// or not, after it.
//
// For a kind whose marks yardr knows, only they tell. A pane without the
// input mark is of a harness that has not drawn its input yet, and a prompt
// that shows there is bare: the keys echoed by the pane before the harness
// read them, which says nothing of what the harness did with them. Such an
// echo stays in the pane, above the input the harness draws later, so above
// the input the prompt is taken only where it begins a line with the
// message mark, as a message the harness took does.
//
// A pane of any other kind without a marked line is of a harness whose
// input yardr cannot tell from its transcript; a prompt that shows there is
// taken as arrived, as it was before yardr told the two apart.
func promptPlace(text, prompt, kind string) (taken, typed, bare bool) {
	lines, input, m, known := inputOf(text, kind)
	switch {
	case input < 0 && known:
		return false, false, showsPrompt(text, prompt)
	case input < 0:
		return showsPrompt(text, prompt), false, false
	case !known:
		taken = showsPrompt(strings.Join(lines[:input], "\n"), prompt)
	default:
		for i, l := range lines[:input] {
			l = strings.TrimSpace(l)
			if !strings.HasPrefix(l, m.message) {
				continue
			}
			message := strings.TrimPrefix(l, m.message) + "\n" + strings.Join(lines[i+1:input], "\n")
			if beginsWithPrompt(message, prompt) {
				taken = true
				break
			}
		}
	}
	if taken {
		return true, false, false
	}
	// A box's edges are between the lines of a prompt it wraps.
	in := make([]string, 0, len(lines)-input)
	for _, l := range lines[input:] {
		in = append(in, m.unboxed(l))
	}
	return false, showsPrompt(strings.Join(in, "\n"), prompt), false
}

// inputLine finds, in the lines of a pane of a harness of kind, the first
// line of the agent's input and the marks it is read by; -1 for none.
func inputLine(plain []string, kind string) (input int, m paneMarks) {
	m, known := marksOf(kind)
	input = -1
	if known {
		for i, l := range plain {
			if m.begins(l) {
				input = i
			}
		}
		if input >= 0 {
			input = m.firstRow(plain, input)
		}
	}
	if input < 0 {
		for i, l := range plain {
			// A line that begins with the kind's own message mark is a
			// message it took, echoed above the input, never input being
			// typed: with no box in the read such a line is skipped, so a
			// kind whose input is drawn in a box is not read by its echo.
			// A kind with no message mark skips nothing.
			if known && m.message != "" && strings.HasPrefix(strings.TrimSpace(l), m.message) {
				continue
			}
			for _, mark := range inputMarks {
				if strings.HasPrefix(strings.TrimSpace(l), mark) {
					input, m = i, paneMarks{input: mark}
				}
			}
		}
	}
	return input, m
}

// dialogScan is how many lines above the input mark a dialog's lines are
// looked for: Kimi's cache menu has three above its first answer.
const dialogScan = 12

var _ dispatch.DialogPeeker = (*Herdr)(nil)

// PeekDialog names the harness dialog showing in handle's pane without sending Esc.
func (h *Herdr) PeekDialog(ctx context.Context, handle map[string]any) (dialog, line string, err error) {
	kind, _ := handle[harnessKind].(string)
	if hn, _ := agents.Lookup(kind); len(hn.Dialogs) == 0 {
		return "", "", nil
	}
	pane := h.livePane(ctx, handle)
	if pane == "" {
		return "", "", fmt.Errorf("handle has no pane")
	}
	text, err := h.readPane(ctx, pane, promptScan)
	if err != nil {
		return "", "", err
	}
	dialog, line = inputDialog(text, kind)
	return dialog, line, nil
}

// InputDialog names the dialog the harness of the session's agent has
// drawn where its input is, by the word its kind's file has for it
// (harnesses/<kind>.yaml, `dialogs`), and gives the dialog's first line;
// "" for a pane that shows none (dispatch.DialogReader). The pane of a
// kind with no dialog in its file is not read.
func (h *Herdr) InputDialog(ctx context.Context, handle map[string]any) (dialog, line string, err error) {
	dialog, line, err = h.PeekDialog(ctx, handle)
	if err != nil {
		return "", "", err
	}
	pane := h.livePane(ctx, handle)
	if pane == "" {
		return "", "", nil
	}
	// A dialog the runner cancels gets its Esc once per appearance: remember
	// the cancel until a read sees the dialog go away, since the pane may
	// take a pass to redraw after the key.
	h.dialogMu.Lock()
	if CancelsDialog(dialog) {
		if h.dismissedDialogs == nil {
			h.dismissedDialogs = map[string]string{}
		}
		alreadyDismissed := h.dismissedDialogs[pane] == dialog
		h.dismissedDialogs[pane] = dialog
		h.dialogMu.Unlock()
		if !alreadyDismissed {
			if err := h.sendKey(ctx, pane, "escape"); err != nil {
				h.dialogMu.Lock()
				delete(h.dismissedDialogs, pane)
				h.dialogMu.Unlock()
				return "", "", err
			}
		}
		return dialog, line, nil
	}
	delete(h.dismissedDialogs, pane)
	h.dialogMu.Unlock()
	return dialog, line, nil
}

// CancelsDialog reports whether the dialog a harness file's `dialogs` calls
// word is one the runner dismisses with Esc as soon as InputDialog reads it.
// Every dialog a file names is told of (dispatch.DialogReader); three are
// cancelled as well, and the runner answers no other. `yardr harness show`
// reads the list from here, so that what it prints is what the runner does.
// The three are Claude Code's auto mode setup, which only asks whether it may
// change the operator's settings; Codex's offer to switch models at its
// rate limit, whose picker has no cancel action, so Esc dismisses it without
// choosing and the session keeps its model (harnesses/codex.yaml); and agy's
// start-up notice, an announcement whose Esc only dismisses it and changes
// nothing in agy's settings (harnesses/agy.yaml). Esc changes nothing for
// any of them, and leaving one open can make an otherwise idle session look
// stuck, or hold its first prompt.
func CancelsDialog(word string) bool {
	return word == "auto_mode_setup" || word == "rate_limit_switch" || word == "notice"
}

var _ dispatch.LoginReader = (*Herdr)(nil)

// InputLogin names the line of the login screen the harness of the
// session's agent sits at (harnesses/<kind>.yaml, `login`); "" for a pane
// that shows none. The pane of a kind with no login screen in its file is
// not read.
func (h *Herdr) InputLogin(ctx context.Context, handle map[string]any) (line string, err error) {
	kind, _ := handle[harnessKind].(string)
	if hn, _ := agents.Lookup(kind); len(hn.Login) == 0 {
		return "", nil
	}
	pane := h.livePane(ctx, handle)
	if pane == "" {
		return "", fmt.Errorf("handle has no pane")
	}
	text, err := h.readPane(ctx, pane, promptScan)
	if err != nil {
		return "", err
	}
	return loginLine(text, kind), nil
}

// inputDialog finds, in a pane of a harness of kind read with its styling,
// the dialog the input mark stands in: the first line that one of the
// kind's dialogs matches among those around the mark, which are the lines
// above it up to a rule (dialogScan at most) and the lines of the input
// itself. A dialog's words further up, in what the agent printed, are no
// dialog: a harness draws its question where its input is, and a rule or
// the edge of a box is between its input and its transcript.
//
// A kind whose file names a notice draws it above the rule over its input
// (agy's start-up notice, harnesses/agy.yaml), so for that kind the scan
// steps over that one rule and stops at the next.
func inputDialog(text, kind string) (dialog, line string) {
	hn, _ := agents.Lookup(kind)
	if len(hn.Dialogs) == 0 {
		return "", ""
	}
	plain := strings.Split(strings.ReplaceAll(ansi.Strip(text), "\r", ""), "\n")
	plain = rowsOf(kind, plain)
	input, m := inputLine(plain, kind)
	if input < 0 {
		return "", ""
	}
	from := input
	if input > 0 && isRule(plain[input-1]) && slices.ContainsFunc(hn.Dialogs, func(d store.Dialog) bool { return d.Dialog == "notice" }) {
		from--
	}
	for from > 0 && input-from < dialogScan && !isRule(plain[from-1]) {
		from--
	}
	for i := from; i < len(plain); i++ {
		if i > input && (strings.TrimSpace(plain[i]) == "" || isRule(plain[i]) || isBottom(plain[i])) {
			break
		}
		l := m.unboxed(plain[i])
		for _, d := range hn.Dialogs {
			if d.Matches(l) {
				return d.Dialog, l
			}
		}
	}
	return "", ""
}

// loginLines is how many of the pane's last lines a login screen is looked
// for in. The screen is what the harness draws now, at the end; the same
// words further up are what the agent printed while it still worked.
const loginLines = 20

// loginLine finds, in the text of a pane whose harness is of kind, the line
// of its login screen: the last line one of the kind's login lines matches
// among the pane's end, "" for a pane that shows none.
func loginLine(text, kind string) string {
	hn, _ := agents.Lookup(kind)
	if len(hn.Login) == 0 {
		return ""
	}
	lines := strings.Split(text, "\n")
	for i, seen := len(lines)-1, 0; i >= 0 && seen < loginLines; i-- {
		l := strings.TrimSpace(lines[i])
		if l == "" {
			continue
		}
		seen++
		for _, ln := range hn.Login {
			if ln.Matches(l) {
				return l
			}
		}
	}
	return ""
}

// isBottom reports whether line is the bottom of a box with words in it,
// as Grok's input has its model and mode ("╰── Grok 4.7 (low) ─╯"): no
// rule, and still where the input ends.
func isBottom(line string) bool {
	line = strings.TrimSpace(line)
	return strings.HasPrefix(line, "╰") && strings.HasSuffix(line, "╯")
}

// isRule reports whether line is drawn of box-drawing characters and block
// elements alone (U+2500 to U+259F), as the rules above and below Claude
// Code's input are, and the top and bottom of Copilot CLI's rail, "╻▄▄▄" and
// "╹▀▀▀".
func isRule(line string) bool {
	line = strings.TrimSpace(line)
	for _, r := range line {
		if r < 0x2500 || r > 0x259f {
			return false
		}
	}
	return line != ""
}

// unstyledBy splits a styled pane read into plain lines and a copy whose
// characters matching blank are replaced by spaces (used by InterruptAgent).
func unstyledBy(styled string, blank func(faint bool, fg string) bool) (plain, typed []string) {
	var p, t strings.Builder
	faint := false
	fg := ""
	flush := func() {
		plain, typed = append(plain, p.String()), append(typed, t.String())
		p.Reset()
		t.Reset()
	}
	rs := []rune(styled)
	for i := 0; i < len(rs); i++ {
		switch r := rs[i]; {
		case r == '\n':
			flush()
		case r == '\r':
		case r == 0x1b && i+1 < len(rs) && rs[i+1] == '[':
			j := i + 2
			for j < len(rs) && (rs[j] < 0x40 || rs[j] > 0x7e) {
				j++
			}
			if j < len(rs) && rs[j] == 'm' {
				applySGR(string(rs[i+2:j]), &faint, &fg)
			}
			i = j
		case r == 0x1b && i+1 < len(rs) && rs[i+1] == ']':
			j := i + 2
			for j < len(rs) && rs[j] != 0x07 && !(rs[j] == 0x1b && j+1 < len(rs) && rs[j+1] == '\\') {
				j++
			}
			if j < len(rs) && rs[j] == 0x1b {
				j++
			}
			i = j
		case r == 0x1b:
			i++
		default:
			p.WriteRune(r)
			if blank(faint, fg) {
				r = ' '
			}
			t.WriteRune(r)
		}
	}
	flush()
	return plain, typed
}

func applySGR(params string, faint *bool, fg *string) {
	if params == "" {
		*faint, *fg = false, ""
		return
	}
	codes := strings.Split(params, ";")
	valid := func(ss ...string) bool {
		for _, s := range ss {
			if n, err := strconv.Atoi(s); err != nil || n < 0 || n > 255 {
				return false
			}
		}
		return true
	}
	for i := 0; i < len(codes); i++ {
		code, _, _ := strings.Cut(codes[i], ":")
		switch code {
		case "", "0":
			*faint, *fg = false, ""
		case "2":
			*faint = true
		case "22":
			*faint = false
		case "39":
			*fg = ""
		case "38", "48", "58":
			if codes[i] != code || i+1 >= len(codes) {
				break
			}
			if codes[i+1] == "5" {
				if code == "38" && i+2 < len(codes) && valid(codes[i+2]) {
					*fg = "5"
				}
				i += 2
			} else if codes[i+1] == "2" {
				if code == "38" && i+4 < len(codes) && valid(codes[i+2:i+5]...) {
					*fg = "2"
				}
				i += 4
			}
		}
	}
}

// inputOf finds the input in a pane's text: its rows (box rows split, see
// rowsOf), the index of the first row of the input or -1 for none, and the
// marks the pane is read by (zero, and known false, for a kind whose marks
// yardr does not know).
func inputOf(text, kind string) (lines []string, input int, m paneMarks, known bool) {
	lines = rowsOf(kind, strings.Split(text, "\n"))
	m, known = marksOf(kind)
	input = -1
	for i, l := range lines {
		if known {
			if m.begins(l) {
				input = i
			}
			continue
		}
		for _, mark := range inputMarks {
			if strings.HasPrefix(strings.TrimSpace(l), mark) {
				input = i
			}
		}
	}
	if known && input >= 0 {
		input = m.firstRow(lines, input)
	}
	return lines, input, m, known
}

// inputIs reports whether the input of a pane holds exactly prompt: no more
// and no less, white space apart (an agent wraps what it was typed to its
// width). The input is its first row without the mark and the rows after it
// down to the harness's own chrome: a rule or a box's bottom. A kind with
// neither under its input ends it at the first blank line, and then only
// the harness's own footer (isFooter) may follow: any other line is a
// second paragraph that cannot be told from chrome, and is refused. Text
// a person added or edited fails it, and so does a pane whose input is
// not told.
func inputIs(text, prompt, kind string) bool {
	got, found, clean := inputBody(text, kind)
	want := strings.Join(strings.Fields(prompt), "")
	return found && clean && want != "" && got == want
}

// inputOccupied reports whether the input of a pane holds anything past its
// mark: text, or a line below it that is not the harness's chrome. A pane
// with no input drawn holds nothing. It reads no colour, so a placeholder
// the harness draws in the input counts as text.
func inputOccupied(text, kind string) bool {
	got, found, clean := inputBody(text, kind)
	return found && (!clean || got != "")
}

// inputBody is the text of the input of a pane with its white space
// removed, found false for a pane whose input is not told. clean is false
// when a line the harness's chrome does not explain follows the input's
// first blank line (see isFooter); got then stops short of it.
func inputBody(text, kind string) (got string, found, clean bool) {
	lines, input, m, known := inputOf(text, kind)
	if input < 0 {
		return "", false, true
	}
	marks, rail := m.input, false
	if !known {
		marks = strings.Join(inputMarks, "")
	} else if mark, ok := m.markOf(lines[input]); ok {
		rail = m.rail(mark)
	}
	end := len(lines)
	for i := input + 1; i < len(lines); i++ {
		if isRule(m.unboxed(lines[i])) || isBottom(lines[i]) {
			end = i
			break
		}
	}
	bounded := end < len(lines)
	var b strings.Builder
	for i, l := range lines[input:end] {
		l = m.unboxed(l)
		if l == "" {
			if bounded {
				continue
			}
			var tail []string
			for _, rest := range lines[input+i+1 : end] {
				if rest = m.unboxed(rest); rest != "" {
					tail = append(tail, rest)
				}
			}
			return b.String(), true, isFooter(tail, kind)
		}
		if _, rest, ok := agents.InputMark(marks, l); ok && (i == 0 || rail) {
			l = rest
		}
		b.WriteString(strings.Join(strings.Fields(l), ""))
	}
	return b.String(), true, true
}

// isFooter reports whether tail, the nonempty lines under an unboxed input
// past its first blank line, is the harness's own footer: Codex draws its
// status line there, alone or with its shortcut hint under it, and nothing
// else. Any other line may be a second paragraph a person typed, even one
// shaped like the footer, and is refused.
func isFooter(tail []string, kind string) bool {
	if len(tail) == 0 {
		return true
	}
	if kind != "codex" {
		return false
	}
	if !isStatus(tail[0]) {
		return false
	}
	switch len(tail) {
	case 1:
		return true
	case 2:
		return tail[1] == "? for shortcuts"
	default:
		return false
	}
}

// isStatus reports whether line is Codex's status line: its model with its
// path or its context, each matched whole. A line with only a piece of one
// may be a second paragraph a person typed, even one that joins words with
// " · ".
func isStatus(line string) bool {
	parts := strings.Split(line, " · ")
	if len(parts) != 2 {
		return false
	}
	return isModel(parts[0]) && (isStatusPath(parts[1]) || isContext(parts[1]))
}

// isModel reports whether field is the model Codex names in its status line:
// gpt- and its version, with its reasoning effort after it. Anything longer
// may be a person's prose that starts with a model.
func isModel(field string) bool {
	words := strings.Fields(field)
	if len(words) < 1 || len(words) > 2 {
		return false
	}
	version, ok := strings.CutPrefix(strings.ToLower(words[0]), "gpt-")
	if !ok || version == "" || version[0] < '0' || version[0] > '9' {
		return false
	}
	for _, r := range version {
		switch {
		case r >= '0' && r <= '9', r >= 'a' && r <= 'z', r == '.', r == '-':
		default:
			return false
		}
	}
	if len(words) == 2 {
		switch strings.ToLower(words[1]) {
		case "low", "medium", "high", "xhigh", "max", "ultra":
		default:
			return false
		}
	}
	return true
}

// isStatusPath reports whether field is the path Codex names in its status
// line: one token under the home or the root. Anything longer may be a
// person's prose that starts with a path.
func isStatusPath(field string) bool {
	if !strings.HasPrefix(field, "~/") && !strings.HasPrefix(field, "/") {
		return false
	}
	return len(strings.Fields(field)) == 1
}

// isContext reports whether field is the context Codex names in its status
// line: its share left, or what it used. Anything longer may be a person's
// prose that names a share.
func isContext(field string) bool {
	words := strings.Fields(field)
	if len(words) == 2 {
		return isShare(words[0]) && strings.EqualFold(words[1], "left")
	}
	if len(words) != 3 {
		return false
	}
	if isShare(words[0]) {
		return strings.EqualFold(words[1], "context") && strings.EqualFold(words[2], "left")
	}
	return strings.EqualFold(words[0], "context") && isShare(words[1]) && strings.EqualFold(words[2], "used")
}

// isShare reports whether s is a whole-number share of the context: digits
// and a percent sign, nothing else.
func isShare(s string) bool {
	n, ok := strings.CutSuffix(s, "%")
	if !ok || n == "" {
		return false
	}
	for _, r := range n {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// promptLead is how much of a prompt, counted without its white space, is
// looked for in a pane: enough to tell it from anything else there, and
// short enough that an agent which shortens what it echoes still shows it.
const promptLead = 24

// showsPrompt reports whether a pane's text holds the start of prompt.
// White space is left out on both sides: an agent wraps a long prompt to
// its pane's width, in the middle of a brief's path if it must.
func showsPrompt(text, prompt string) bool {
	lead := promptLeadOf(prompt)
	return lead != "" && strings.Contains(strings.Join(strings.Fields(text), ""), lead)
}

// beginsWithPrompt is showsPrompt for a text that must begin with the
// prompt, not only hold it.
func beginsWithPrompt(text, prompt string) bool {
	lead := promptLeadOf(prompt)
	return lead != "" && strings.HasPrefix(strings.Join(strings.Fields(text), ""), lead)
}

func promptLeadOf(prompt string) string {
	lead := []rune(strings.Join(strings.Fields(prompt), ""))
	if len(lead) > promptLead {
		lead = lead[:promptLead]
	}
	return string(lead)
}
