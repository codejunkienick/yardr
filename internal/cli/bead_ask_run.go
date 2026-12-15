// How a bead ask carries a --run command's bytes beside argv: whether the
// command is a depot test ask, whose command --run-test carries, the role
// file a crew add ask carries, the prompt file a group add, group set or
// crew set ask carries, and the declaration file a source add ask carries.
package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"yardr.dev/yardr/internal/pack"
	"yardr.dev/yardr/internal/source"
	"yardr.dev/yardr/internal/store"
)

// checkShellAskFlags enforces the --run-shell and --run-dir rules: neither
// goes beside another run, depot-push or secret flag, and each needs the
// other. Clashes are checked first so either flag beside another card's
// flag names the clash rather than asking for its pair.
func checkShellAskFlags(c *cobra.Command) error {
	shell := c.Flags().Changed("run-shell")
	dir := c.Flags().Changed("run-dir")
	if !shell && !dir {
		return nil
	}
	which := "--run-shell"
	if !shell {
		which = "--run-dir"
	} else if dir {
		which = "--run-shell/--run-dir"
	}
	switch {
	case c.Flags().Changed("depot-push") || c.Flags().Changed("depot-push-off"):
		return fmt.Errorf("--depot-push turns a depot's push on or off and %s files a shell card: one of the two", which)
	case c.Flags().Changed("run"):
		return fmt.Errorf("--run proposes a command of the list and %s files a shell card: one of the two", which)
	case c.Flags().Changed("run-word"):
		return fmt.Errorf("--run-word gives a general card's words and %s files a shell card: one of the two", which)
	case c.Flags().Changed("secret") || c.Flags().Changed("secret-login") || c.Flags().Changed("secret-hook"):
		return fmt.Errorf("%s files a shell card and a secret flag asks for a value: one of the two", which)
	case c.Flags().Changed("run-test") || c.Flags().Changed("run-cmd") || c.Flags().Changed("run-role") || c.Flags().Changed("run-says") || c.Flags().Changed("run-makes") || c.Flags().Changed("run-flow") || c.Flags().Changed("run-flow-line"):
		return fmt.Errorf("%s files a shell card: --run-test, --run-cmd, --run-role, --run-says, --run-makes, --run-flow and --run-flow-line go beside --run, not beside it", which)
	case shell && !dir:
		return fmt.Errorf("--run-shell needs --run-dir <dir>: the absolute directory the line runs in (D: on stdin)")
	case dir && !shell:
		return fmt.Errorf("--run-dir names the directory a shell card runs in: it goes with --run-shell <line> (X: on stdin)")
	}
	return nil
}

// askRunCarried is the run ask --run names, as it is sent: the command as
// typed, in one string, for the yard to split and parse, and what that
// command carries beside it, each read once here so the store holds the
// bytes the card shows. test and role are the values of --run-test and
// --run-role, and testSet and roleSet say whether they were given; says
// and makes are the values of --run-says and --run-makes. Words given
// (the --run-word values, in order) make a general run ask instead: the
// verbatim words whole, with nothing read beside them, and the two
// forms together are refused. A leading line or connector word (after an
// optional yardr) is turned into pack for both --run and --run-word, so the
// store matches its pack rows, never-list and alone rules and the card shows
// yardr pack. A pack apply of a relative directory is sent absolute, against
// the directory the ask is typed in, since a relative path means nothing to
// the yard's server.
func askRunCarried(command string, words []string, test string, testSet bool, role string, roleSet bool, says, makes []string, flow string, flowSet bool, flowLines []string) (*store.AskRun, error) {
	if len(words) > 0 {
		if command != "" {
			return nil, fmt.Errorf("--run proposes a command of the list and --run-word gives a general card's words: one of the two")
		}
		return &store.AskRun{General: normalizePackWords(words)}, nil
	}
	command = normalizePackCommand(command)
	command, err := packApplyAbsDir(command)
	if err != nil {
		return nil, err
	}
	run := &store.AskRun{Argv: []string{command}}
	// Source add carries its file: read once here, beside the ask, so the
	// store holds the bytes the card shows.
	carried, err := sourceAddCarried(command)
	if err != nil {
		return nil, err
	}
	run.Carried = carried
	// Depot test carries its command from --run-test, beside the ask: --run
	// quotes nothing, so it never goes there.
	if depotTestCommand(command) {
		if !testSet {
			return nil, fmt.Errorf("the run ask depot test <depot> carries its command beside the ask, in --run-test <command> (T: on stdin)")
		}
		run.Test = test
	}
	// Depot add carries its test command from --run-test too, where it
	// names one: the depot is added with none where it names none.
	if depotAddCommand(command) && testSet {
		run.Test = test
	}
	// Crew add carries its role text from --run-role, or from the file
	// prompt= names: read once here, beside the ask, so the store holds the
	// bytes the card shows and a file changed after the ask changes nothing.
	if crewAddCommand(command) {
		if run.Role, err = crewAddRole(command, role, roleSet); err != nil {
			return nil, err
		}
	}
	// Group add carries the text of the prompt file its --set prompt=
	// names, the same way: the store holds the approval to a file that
	// still holds those bytes, and the yard reads no file for the card.
	if groupAddCommand(command) {
		if run.Role, err = groupAddPrompt(command); err != nil {
			return nil, err
		}
	}
	// Group set and crew set carry the text of the prompt file their prompt=
	// names the same way, when they name one.
	if setPromptCommand(command) {
		if run.Role, err = promptFileText(command); err != nil {
			return nil, err
		}
	}
	// Hook add carries its says and makes lines beside the command: a
	// line needs spaces, -> and free-text notes, none of which a --run
	// word holds. Each is shape-read here, and the card holds it to the
	// yard's records.
	if hookAddCommand(command) {
		if run.HookTable, err = hookTableCarried(says, makes); err != nil {
			return nil, err
		}
	}
	// Flow set carries its flow beside the command, from the file
	// --run-flow names or from the F: lines in order: a flow line needs
	// spaces and ->, none of which a --run word holds.
	if flowSetCommand(command) {
		if run.Flow, err = flowSetCarried(flow, flowSet, flowLines); err != nil {
			return nil, err
		}
	}
	// Flow copy-repo carries a proposed replacement for one place beside
	// its depot and optional place.
	if flowCopyRepoCommand(command) {
		if run.Flow, err = flowCopyRepoCarried(flow, flowSet); err != nil {
			return nil, err
		}
	}
	// Flow set-stage carries a stage file's text the same way, from the
	// file alone: F: lines are trimmed and lose their blank lines, which
	// a stage file's text does not.
	if flowSetStageCommand(command) {
		if run.Flow, err = flowSetStageCarried(flow, flowSet); err != nil {
			return nil, err
		}
	}
	return run, nil
}

// flowSetStageCommand reports whether command is the run ask flow set-stage
// <flow> <stage> ...: those words, with or without the leading yardr. The
// store parses it; this only says the ask may carry a stage file's text
// beside it.
func flowSetStageCommand(command string) bool {
	words := strings.Fields(command)
	if len(words) > 0 && words[0] == "yardr" {
		words = words[1:]
	}
	return len(words) >= 4 && words[0] == "flow" && words[1] == "set-stage"
}

// flowSetStageCarried reads what a run ask of flow set-stage carries: the
// file --run-flow names, read once, so the store holds the bytes the card
// shows. One longer than a card shows is refused here, naming the terminal
// command that sets it.
func flowSetStageCarried(file string, fileSet bool) (string, error) {
	if !fileSet {
		return "", fmt.Errorf("the run ask flow set-stage <flow> <stage> carries its text beside the ask, in --run-flow <file>")
	}
	data, err := readCardText(file, store.MaxRunFlow, "stage file")
	if err != nil {
		return "", err
	}
	if len(data) > store.MaxRunFlow {
		return "", fmt.Errorf("%s exceeds %d bytes: a run ask carries at most that, so set it with yardr flow set-stage in a terminal", store.OneLine(file), store.MaxRunFlow)
	}
	return string(data), nil
}

// flowSetCommand reports whether command is the run ask flow set
// <name>: those words, with or without the leading yardr. The store
// parses it; this only says the ask may carry a flow beside it.
func flowSetCommand(command string) bool {
	words := strings.Fields(command)
	if len(words) > 0 && words[0] == "yardr" {
		words = words[1:]
	}
	return len(words) == 3 && words[0] == "flow" && words[1] == "set"
}

// flowSetCarried reads what a run ask of flow set <name> carries: the
// F: lines joined in order, or the file --run-flow names, read once,
// so the store holds the bytes the card shows. It answers "" for a
// command that carries neither, which the store then refuses for
// carrying no flow; the two forms together are refused.
func flowSetCarried(flow string, flowSet bool, flowLines []string) (string, error) {
	switch {
	case len(flowLines) > 0 && flowSet:
		return "", fmt.Errorf("the run ask flow set <name> carries its flow in --run-flow <file> or in F: lines: one of the two")
	case len(flowLines) > 0:
		return strings.Join(flowLines, "\n"), nil
	case !flowSet:
		return "", fmt.Errorf("the run ask flow set <name> carries its flow beside the ask, in --run-flow <file> (F: on stdin)")
	}
	data, err := readFlowFile(flow)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func flowCopyRepoCommand(command string) bool {
	words := strings.Fields(command)
	if len(words) > 0 && words[0] == "yardr" {
		words = words[1:]
	}
	return len(words) >= 3 && words[0] == "flow" && words[1] == "copy-repo"
}

func flowCopyRepoCarried(flow string, flowSet bool) (string, error) {
	if !flowSet {
		return "", nil
	}
	data, err := readFlowFile(flow)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func readFlowFile(file string) ([]byte, error) {
	if file == "" {
		return nil, fmt.Errorf("--run-flow needs a flow file: the file whose text the flow set ask carries")
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, fmt.Errorf("%s: %s", store.OneLine(file), store.OneLine(err.Error()))
	}
	if len(data) > store.MaxRunFlow {
		return nil, fmt.Errorf("%s exceeds %d bytes: a run ask carries at most that, so set it with yardr flow set in a terminal", store.OneLine(file), store.MaxRunFlow)
	}
	return data, nil
}

// hookAddCommand reports whether command is the run ask hook add <name>
// ...: those words, with or without the leading yardr. The store parses
// it; this only says the ask may carry says and makes lines beside it.
func hookAddCommand(command string) bool {
	words := strings.Fields(command)
	if len(words) > 0 && words[0] == "yardr" {
		words = words[1:]
	}
	return len(words) >= 3 && words[0] == "hook" && words[1] == "add"
}

// hookTableCarried reads what a run ask of hook add ... carries: the
// --run-says and --run-makes lines, each in the order given. A line of
// no shape is refused here, in the parser's words, and nothing is
// stored; what the yard's records refuse is the card's. It answers nil
// where the ask carries no line, so a safe-shape ask carries nothing.
func hookTableCarried(says, makes []string) (*store.AskHookTable, error) {
	if len(says) == 0 && len(makes) == 0 {
		return nil, nil
	}
	for _, line := range says {
		if _, err := store.ParseSay(line); err != nil {
			return nil, fmt.Errorf("--run-says %w", err)
		}
	}
	for _, line := range makes {
		if _, err := store.ParseMake(line); err != nil {
			return nil, fmt.Errorf("--run-makes %w", err)
		}
	}
	return &store.AskHookTable{Says: says, Makes: makes}, nil
}

// normalizePackWords clones words and turns a leading "line" or "connector"
// word (after an optional "yardr") into "pack" so the store reads and stores
// the pack words its run-ask rules key on.
func normalizePackWords(words []string) []string {
	out := slices.Clone(words)
	at := 0
	if len(out) > 0 && out[0] == "yardr" {
		at = 1
	}
	if at < len(out) && (out[at] == "line" || out[at] == "connector") {
		out[at] = "pack"
	}
	return out
}

// normalizePackCommand rewrites a leading "line" or "connector" word (after
// an optional "yardr") in command to "pack", leaving the rest of the line
// untouched so any shape the store refuses stays refused.
func normalizePackCommand(command string) string {
	nextWord := func(pos int) (start, end int) {
		s := strings.IndexFunc(command[pos:], func(r rune) bool { return !unicode.IsSpace(r) })
		if s < 0 {
			return -1, -1
		}
		start = pos + s
		e := strings.IndexFunc(command[start:], unicode.IsSpace)
		if e < 0 {
			return start, len(command)
		}
		return start, start + e
	}
	start, end := nextWord(0)
	if start < 0 {
		return command
	}
	if command[start:end] == "yardr" {
		start, end = nextWord(end)
		if start < 0 {
			return command
		}
	}
	if w := command[start:end]; w == "line" || w == "connector" {
		return command[:start] + "pack" + command[end:]
	}
	return command
}

// packApplyAbsDir is a pack apply run ask's command with a relative
// directory made absolute, against the directory the ask is typed in: the
// yard stores the command as its server reads it, and a relative path
// means nothing there. A bare name, a URL and an absolute directory stand
// as typed, as does any other command, and a line the store will refuse
// is refused there, rewritten or not.
func packApplyAbsDir(command string) (string, error) {
	if !plainRunLine(command) {
		return command, nil
	}
	words := strings.Fields(command)
	at := 0
	if len(words) > 0 && words[0] == "yardr" {
		at = 1
	}
	if len(words)-at < 3 || words[at] != "pack" || words[at+1] != "apply" {
		return command, nil
	}
	dir := words[at+2]
	if !store.IsPackDir(dir) || pack.IsURL(dir) || filepath.IsAbs(dir) {
		return command, nil
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	words[at+2] = abs
	return strings.Join(words, " "), nil
}

// plainRunLine reports whether command has only the characters a run ask's
// line takes (the store's parseRow). A command the store will refuse is
// refused there, carried or not, so no file is read for it.
func plainRunLine(command string) bool {
	if strings.ContainsRune(command, ',') {
		return false
	}
	for _, r := range command {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune(" \t._/=-@:[]", r) {
			continue
		}
		return false
	}
	return true
}

// groupAddCommand reports whether command is the run ask group add <name>
// ...: those words, with or without the leading yardr. The store parses
// it; this only says the ask may carry a prompt file's text beside it.
func groupAddCommand(command string) bool {
	words := strings.Fields(command)
	if len(words) > 0 && words[0] == "yardr" {
		words = words[1:]
	}
	return len(words) >= 3 && words[0] == "group" && words[1] == "add"
}

// groupSetCommand reports whether command is the run ask group set <name>
// ...: those words, with or without the leading yardr.
func groupSetCommand(command string) bool {
	words := strings.Fields(command)
	if len(words) > 0 && words[0] == "yardr" {
		words = words[1:]
	}
	return len(words) >= 3 && words[0] == "group" && words[1] == "set"
}

// groupAddPrompt reads what a run ask of group add ... carries: the text
// of the file its --set prompt=<file> names, once, so the store holds the
// bytes the card shows. It answers "" for any other command, and for a
// group add that names no prompt. A file that cannot be read is refused
// here, and nothing is stored.
func groupAddPrompt(command string) (string, error) {
	if !groupAddCommand(command) {
		return "", nil
	}
	return promptFileText(command)
}

// setPromptCommand reports whether command is the run ask group set <name>
// ... or crew set <name> ...: those words, with or without the leading
// yardr. The store parses it; this only says the ask may carry a prompt
// file's text beside it, when it names one.
func setPromptCommand(command string) bool {
	words := strings.Fields(command)
	if len(words) > 0 && words[0] == "yardr" {
		words = words[1:]
	}
	return len(words) >= 3 && (words[0] == "group" || words[0] == "crew") && words[1] == "set"
}

// promptFileText is the text of the file the prompt= of a --run command
// names, once, so the store holds the bytes the card shows. It answers ""
// for a command that names no prompt, and for one the store will refuse
// before it reads any file. A file that cannot be read is refused here, and
// nothing is stored.
func promptFileText(command string) (string, error) {
	if !plainRunLine(command) {
		return "", nil
	}
	file := crewPromptFile(command)
	if file == "" {
		return "", nil
	}
	data, err := readCrewRoleFile(file)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// crewAddCommand reports whether command is the run ask crew add <name>
// ...: those words, with or without the leading yardr. The store parses
// it; this only says the ask carries a role file beside it.
func crewAddCommand(command string) bool {
	words := strings.Fields(command)
	if len(words) > 0 && words[0] == "yardr" {
		words = words[1:]
	}
	return len(words) >= 3 && words[0] == "crew" && words[1] == "add"
}

// crewAddRole reads what a run ask of crew add ... carries: the role
// file --run-role names, or the file prompt= names in the command,
// once, so the store holds the bytes the card shows. It answers "" for
// any other command, and for a crew add that names neither, which the
// store then refuses for carrying no role text. A file that cannot be
// read is refused here, and nothing is stored.
func crewAddRole(command, runRole string, runRoleSet bool) (string, error) {
	if !plainRunLine(command) || !crewAddCommand(command) {
		return "", nil
	}
	file := runRole
	if !runRoleSet {
		file = crewPromptFile(command)
		if file == "" {
			return "", nil
		}
	}
	if file == "" {
		return "", fmt.Errorf("--run-role needs a role file: the file whose text the crew add ask carries")
	}
	data, err := readCrewRoleFile(file)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// crewPromptFile is the file prompt= names in a crew add command, as
// typed: a bare prompt=<file>, or the terminal's --set prompt=<file>.
// "" where the command names none.
func crewPromptFile(command string) string {
	words := strings.Fields(command)
	if len(words) > 0 && words[0] == "yardr" {
		words = words[1:]
	}
	for i := 0; i < len(words); i++ {
		word := words[i]
		if word == "--set" && i+1 < len(words) {
			i++
			word = words[i]
		} else if v, ok := strings.CutPrefix(word, "--set="); ok {
			word = v
		}
		if v, ok := strings.CutPrefix(word, "prompt="); ok {
			return v
		}
	}
	return ""
}

func readCrewRoleFile(file string) ([]byte, error) {
	return readCardText(file, store.MaxRunCrewRole, "role")
}

// readCardText reads the file a card carries as text, named what in its
// refusals: a regular file, opened without blocking so that a pipe cannot
// hold the ask, and no more than limit bytes and one more, so that the
// caller can tell a file that fits from one that does not. What fits is
// held to be UTF-8, which a card shows whole.
func readCardText(file string, limit int, what string) ([]byte, error) {
	f, err := os.OpenFile(file, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, fmt.Errorf("%s: %s", store.OneLine(file), store.OneLine(err.Error()))
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("%s: %s", store.OneLine(file), store.OneLine(err.Error()))
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s: the %s is not a regular file", store.OneLine(file), what)
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err != nil {
		return nil, fmt.Errorf("%s: %s", store.OneLine(file), store.OneLine(err.Error()))
	}
	if len(data) <= limit && !utf8.Valid(data) {
		return nil, fmt.Errorf("the %s in %s is not valid UTF-8 text: a card carries text only", what, store.OneLine(file))
	}
	return data, nil
}

// depotAddCommand reports whether command is the run ask depot add
// <name> ...: those words, with or without the leading yardr. The store
// parses it; this only says the ask may carry a test command beside it.
func depotAddCommand(command string) bool {
	words := strings.Fields(command)
	if len(words) > 0 && words[0] == "yardr" {
		words = words[1:]
	}
	return len(words) >= 3 && words[0] == "depot" && words[1] == "add"
}

// depotTestCommand reports whether command is the run ask depot test
// <depot>: exactly those three words, with or without the leading yardr. The
// store parses it; this only says the ask carries --run-test beside it,
// so no character gate goes here: a command the store refuses is refused
// there, carried or not.
func depotTestCommand(command string) bool {
	words := strings.Fields(command)
	if len(words) > 0 && words[0] == "yardr" {
		words = words[1:]
	}
	return len(words) == 3 && words[0] == "depot" && words[1] == "test"
}

// sourceAddCarried reads what a run ask of source add <file> carries:
// the declaration file once, resolved as yardr source add resolves it
// (a name yardr carries a source under, where no file stands), and each
// relative program's bytes from beside it as CopyCommandFiles reads
// them, each with its SHA-256. It answers nil for any other command. A
// file that cannot be read or does not parse is refused here, in the
// parser's words, and nothing is stored.
func sourceAddCarried(command string) ([]store.AskSource, error) {
	// Match parseRow's character gate before touching a path: a command
	// the store will reject must not make the CLI read a file first.
	if strings.ContainsRune(command, ',') {
		return nil, nil
	}
	for _, r := range command {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune(" \t._/=-@:[]", r) {
			continue
		}
		return nil, nil
	}
	words := strings.Fields(command)
	if len(words) > 0 && words[0] == "yardr" {
		words = words[1:]
	}
	if len(words) != 3 || words[0] != "source" || words[1] != "add" {
		return nil, nil
	}
	file := words[2]
	text, known, err := sourceAskDeclaration(file)
	if err != nil {
		return nil, err
	}
	d, err := source.Parse(file, text)
	if err != nil {
		return nil, fmt.Errorf("%s", store.OneLine(err.Error()))
	}
	abs, err := filepath.Abs(file)
	if err != nil {
		return nil, err
	}
	declDir := filepath.Dir(abs)
	total := len(text)
	var programs []string
	seen := map[string]bool{}
	for _, c := range d.Commands() {
		if c.Relative() && !seen[c.Argv[0]] {
			seen[c.Argv[0]] = true
			programs = append(programs, c.Argv[0])
		}
	}
	var files []store.AskFile
	for _, prog := range programs {
		data, err := sourceAskCommandFile(known, declDir, prog, d.Name)
		if err != nil {
			return nil, fmt.Errorf("source %s: a command's program %s is a file beside the declaration's file: %v", d.Name, store.OneLine(prog), err)
		}
		total += len(data)
		if total > store.MaxRunSourceTexts {
			return nil, fmt.Errorf("source %s: its declaration with command files exceeds %d bytes together: a card carries at most that, so add it with yardr source add %s in a terminal", d.Name, store.MaxRunSourceTexts, file)
		}
		sum := sha256.Sum256(data)
		files = append(files, store.AskFile{Program: prog, Text: string(data), SHA256: hex.EncodeToString(sum[:])})
	}
	return []store.AskSource{{Name: d.Name, Text: string(text), Files: files}}, nil
}

// sourceAskDeclaration reads the declaration a source add ask names the way
// yardr source add reads its argument: the file, or where no file stands,
// the source yardr carries under that name, whose command files stand in
// known. A file is read as an ask reads one (readSourceAskFile), since this
// runs in a pane on a path the crew member chose.
func sourceAskDeclaration(file string) (text []byte, known fs.FS, err error) {
	if text, known, ok := knownFor(file); ok {
		return text, known, nil
	}
	text, err = readSourceAskFile(file, store.MaxRunSourceDeclaration, "the declaration")
	return text, nil, err
}

// sourceAskCommandFile reads the file the program prog of the source name
// names: from the source yardr carries (known), else from beside the
// declaration's file.
func sourceAskCommandFile(known fs.FS, declDir, prog, name string) ([]byte, error) {
	if known != nil {
		return fs.ReadFile(known, prog)
	}
	return readSourceAskFile(filepath.Join(declDir, prog), store.MaxRunSourceCommandFile, "source "+name+" command file "+store.OneLine(prog))
}

func readSourceAskFile(file string, limit int, what string) ([]byte, error) {
	f, err := os.OpenFile(file, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, fmt.Errorf("%s: %s", store.OneLine(file), store.OneLine(err.Error()))
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("%s: %s", store.OneLine(file), store.OneLine(err.Error()))
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s: %s is not a regular file", store.OneLine(file), what)
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err != nil {
		return nil, fmt.Errorf("%s: %s", store.OneLine(file), store.OneLine(err.Error()))
	}
	if len(data) > limit {
		return nil, fmt.Errorf("%s exceeds %d bytes: a run ask carries at most that, so add it with yardr source add %s in a terminal", what, limit, store.OneLine(file))
	}
	return data, nil
}

// followsArg reads --follows <ask>[:<option>]: the lead's ask, and the option
// whose pick runs the follow-on, 0 for a lead that is a run ask.
func followsArg(arg string) (*store.AskFollows, error) {
	lead, option, picked := strings.Cut(arg, ":")
	f := &store.AskFollows{}
	var err error
	if f.Lead, err = strconv.ParseUint(lead, 10, 64); err != nil || f.Lead == 0 {
		return nil, fmt.Errorf("--follows %q: want <ask>[:<option>], the lead's ask on this bead and the option whose pick runs this one", arg)
	}
	if picked {
		if f.Option, err = strconv.Atoi(option); err != nil || f.Option < 1 {
			return nil, fmt.Errorf("--follows %q: want <ask>[:<option>], the lead's ask on this bead and the option whose pick runs this one", arg)
		}
	}
	return f, nil
}
