package store

import "strings"

// AskRan is what an approved run ask ran: the command, which is the one the
// ask stored, and what it prints at a terminal, made by the server.
type AskRan struct {
	Argv   []string `json:"argv"`
	Result string   `json:"result"`
	// PendingReason says why a carrying out still waits, when one of its
	// external reports was refused with ask again later. It is cleared
	// when the carrying out finishes.
	PendingReason string `json:"pending_reason,omitempty"`
	// Failed says the carrying out of an approved apply failed: Result
	// then holds the failure in words, and the card reads as failed, not
	// as ran. Absent on every approval that ran in its own write.
	Failed bool `json:"failed,omitempty"`
}

// CommandOf is the command that ran, whole, as its card says it: a pack command
// is stored as pack, said with the noun its card opens with, else as stored.
func (r AskRan) CommandOf(run *AskRun) string {
	argv := r.Argv
	if run != nil && run.Shell { // a shell card's line, never cut, in its directory
		dir, line, _ := strings.Cut(strings.Join(run.General, "\x00"), "\x00")
		return "cd " + shellQuote(dir) + " && " + line
	}
	if run != nil && len(argv) > 1 && argv[0] == "pack" && len(run.Does) > 0 {
		if noun, _, _ := strings.Cut(run.Does[0], " "); noun == "line" || noun == "connector" {
			argv = append([]string{noun}, argv[1:]...)
		}
	}
	if run != nil && run.Cmd != "" { // carried beside argv, and quoted so it pastes as one word
		set := map[bool]string{true: " --set"}[argv[1] == "add"]
		return runCommandLine(argv) + set + " " + shellQuote("cmd="+run.Cmd)
	}
	return runCommandLine(argv)
}

func (r AskRan) resultLines() []string {
	result := r.Result
	if result == CarryPending {
		result = r.PendingReason
		if result == "" {
			return nil
		}
	}
	lines := strings.Split(result, "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		if r.Result == CarryPending && line == "" {
			continue
		}
		out = append(out, "      "+NoteLetters(line))
	}
	return out
}
