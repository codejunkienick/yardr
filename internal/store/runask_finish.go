// The last write of a phased run approval (runask.go): the command ran
// between writes, and this records its answer as an approval does.
package store

import (
	"context"
	"encoding/json"
)

// finishPhasedRun is the last write of a phased approval
// (approveHookRegister, approveSourceCheck): it records the approval's
// answer, as approveAsk does, holding that the ask is still open. The
// command ran between the writes, so a taken-back or answered ask here
// refuses the recording, not the run.
func (w *wtx) finishPhasedRun(ctx context.Context, id string, seq uint64, actor, asker string, argv, does []string, result string) (*AskApproved, error) {
	who, err := paneAuthor(w.Tx, callerOf(ctx), actor)
	if err != nil {
		return nil, err
	}
	actor = who
	row, err := w.loadBead(id)
	if err != nil {
		return nil, err
	}
	notes, err := beadNotes(w.Tx, row.UUID)
	if err != nil {
		return nil, err
	}
	ask, err := findAsk(row.ID, notes, seq, now())
	if err != nil {
		return nil, err
	}
	if err := expectedAskTurn(ctx).check(row, ask); err != nil {
		return nil, err
	}
	if err := closedAskErr(seq, ask, "a command runs once for one ask"); err != nil {
		return nil, err
	}
	text, err := json.Marshal(Answer{Ask: seq, Ran: &AskRan{Argv: argv, Result: result}})
	if err != nil {
		return nil, err
	}
	if _, err := w.addWitnessed(row, string(text), actor, ask.Ask.Weight); err != nil {
		return nil, err
	}
	return &AskApproved{Bead: row.ID, Ask: seq, Asker: asker, Argv: argv, Does: does, Result: result, Command: AskRan{Argv: argv}.CommandOf(ask.Ask.Run)}, nil
}

func sameMap(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || w != v {
			return false
		}
	}
	return true
}
