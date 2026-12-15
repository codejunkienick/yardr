// What a run ask proposes and what its approval did, as commands and
// clients show them: the stored command whole, the ask's lines for a
// client, and the approval's record. Moved out of runask.go, which stands
// at the file-size ceiling the test gate holds (.yardr/test).
package store

import (
	"strings"
	"time"
)

// TakenBack is the card's line for the command that takes the change back,
// with who may run it.
func (r AskRun) TakenBack() string { return or(r.BackBy, "anyone") + " can take it back: " + r.Back }

// Command is the command whole, as typed in a terminal; no view shortens it.
func (r AskRun) Command() string { return AskRan{Argv: r.Argv}.CommandOf(&r) }

// packKindNoun is what a card calls a pack of the kind: a connector for kind
// source, else a line, as a frame alone is (package pack tells it, not the store).
func packKindNoun(kind string) string {
	if kind == "source" {
		return "connector"
	}
	return "line"
}

// CarryPending is what an approval of a pack apply, of an up, of a
// source add that names commands, or of a teammate invite or removal,
// records until the yard's server has carried it out (design
// yardr-bht9 3.5): the ask reads as being carried out while its answer
// holds these words, and as ran or failed once the carrying out
// completes it.
const CarryPending = "approved, to be carried out"

func runCommandLine(argv []string) string { return "yardr " + strings.Join(typedWords(argv), " ") }

// RunAsked is the command a run ask proposes, as a client shows it: the
// command whole, the yard's sentences for what it changes, and the command
// that takes it back. All of it is the yard's, and none of it the asker's.
type RunAsked struct {
	Argv        []string `json:"argv"`
	General     []string `json:"general,omitempty"`
	Command     string   `json:"command"`
	Description string   `json:"description,omitempty"`
	Does        []string `json:"does"`
	Back        string   `json:"back"`
	// BackBy is who may run Back, in words that stand before "can take it
	// back"; absent where that is anyone.
	BackBy string `json:"back_by,omitempty"`
	// Carried is what adding a source takes, for a client to show the
	// texts behind the card; absent on any other command.
	Carried []AskSource `json:"carried,omitempty"`
	// Pack is the pack a pack apply ask names, for a client to show
	// the plan behind the card; absent on any other command.
	Pack *AskPack `json:"pack,omitempty"`
	// Ask are the names the approval gives values for in the clear,
	// one field on the card each; absent on any other command.
	Ask []string `json:"ask,omitempty"`
	// Files is every text the ask carries beside argv, whole, for a
	// client to draw under the command without reading Does; absent on
	// an ask that carries none.
	Files []RunFile `json:"files,omitempty"`
}

// RunFile is one text a run ask carries beside argv: a name a client
// shows above it and the text whole.
type RunFile struct {
	Name string `json:"name"`
	Text string `json:"text"`
}

// proposed is the command of the ask a as a client shows it, nil for an
// ask that proposes none.
func (a Ask) proposed() *RunAsked {
	if a.Run == nil {
		return nil
	}
	return &RunAsked{Argv: a.Run.Argv, General: a.Run.General, Command: a.Run.Command(), Description: a.Run.Description,
		Does: a.Run.Does, Back: a.Run.Back, BackBy: a.Run.BackBy, Carried: a.Run.Carried, Pack: a.Run.Pack,
		Ask: a.Run.Ask, Files: runFiles(*a.Run)}
}

// runFiles is each text run carries beside argv, in the order a card
// draws them: each source's declaration then its command files, the
// role, the flow, the test command, the cmd, the hook table as the S: and M:
// lines bead ask reads on stdin, and the address.
func runFiles(run AskRun) []RunFile {
	var files []RunFile
	add := func(name, text string) {
		if text != "" {
			files = append(files, RunFile{Name: name, Text: text})
		}
	}
	for _, src := range run.Carried {
		add(src.Name+".yaml", src.Text)
		for _, f := range src.Files {
			files = append(files, RunFile{Name: f.Program, Text: f.Text})
		}
	}
	add("role", run.Role)
	add("flow", run.Flow)
	add("test", run.Test)
	add("cmd", run.Cmd)
	if t := run.HookTable; t != nil {
		var lines []string
		for _, l := range t.Says {
			lines = append(lines, "S: "+l)
		}
		for _, l := range t.Makes {
			lines = append(lines, "M: "+l)
		}
		add("hook table", strings.Join(lines, "\n"))
	}
	add("address", run.Value)
	return files
}

// AskPairing is a pairing just opened by the approval of a device pair
// ask, answered once to the approver alone: the user and device, the
// code as it is shown, the address the device reaches the yard at, the
// yard's name there where the address is the edge's, when the code runs
// out, the yard's channel public key where it has one, and the QR string
// those fields make (PairingQR). It is a return value and nothing
// else: it stands in no note, answer, event, mail, log or file, no
// later read returns it, and a client that logs its calls drops it as
// it drops a secret's values. Every other approval's is absent.
type AskPairing struct {
	User    string    `json:"user"`
	Device  string    `json:"device"`
	Code    string    `json:"code"`
	Address string    `json:"address"`
	Yard    string    `json:"yard,omitempty"`
	Expires time.Time `json:"expires"`
	// ChannelKey is the yard's channel public key, the QR string's
	// fourth field; absent where the yard has none, and the pairing is
	// then a plain one.
	ChannelKey string `json:"channel_key,omitempty"`
	QR         string `json:"qr"`
}

// AskApproved is what ApproveAsk did: the ask and who asked it, the command
// as it ran with the yard's sentences for it, and what it printed.
type AskApproved struct {
	Bead   string   `json:"bead"`
	Ask    uint64   `json:"ask"`
	Asker  string   `json:"asker"`
	Argv   []string `json:"argv"`
	Does   []string `json:"does"`
	Result string   `json:"result"`
	// Pairing is the pairing a device pair approval opened, answered to
	// the approver alone and stored nowhere (AskPairing); absent on
	// every other approval.
	Pairing *AskPairing `json:"pairing,omitempty"`
	Command string      `json:"command,omitempty"` // Command is what ran in the card's words; it is returned but not stored.
	// Follows is what the card's follow-ons did after this command ran
	// (runask_follows.go); absent on a card that carries none.
	Follows *FollowsRan `json:"follows,omitempty"`
}

// approvedOn is the ask a change was approved on, as the change's own event
// carries it, so that the events tie the change to what proposed it.
type approvedOn struct {
	Bead string `json:"bead"`
	Ask  uint64 `json:"ask"`
}
