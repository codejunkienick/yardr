package store

import (
	"context"
	"fmt"
	"slices"
)

// What a bead's agent or a crew member's pane (prAgent) may not say on a pull
// request's bead. The contributors pack's pr flow lets the yard act on a pull
// request on the strength of a few records on its bead: the label merge-ok and
// the head commits a maintainer's yes, a reviewer, the yard's CI and a
// maintainer's acceptance wrote. The agent that reads a pull request's text is
// exactly the one a pull request would try to talk into writing them, and a
// crew member's pane reads it too, so the checks here refuse both the writes
// that would make the yard trust a head nobody accepted, read, ran or merged,
// or post a review nobody wrote. Each runs inside UpdateBead's write, and the
// creation of a bead is refused them in checkAgentCreate.

// labelMergeOK says the yard may merge the pull request a pr bead tracks
// (the contributors pack's approved stage, merge-pr); metaMergeHead is the
// head commit a maintainer's yes recorded for it.
const (
	labelMergeOK  = "merge-ok"
	metaMergeHead = "merge_head"
)

// askBeside is all a stage card's pick may write (records:, labels:, stagehead.go).
var askBeside = map[string][]string{"records": {metaAcceptedHead, metaMergeHead}, "labels": {labelMergeOK}}

// prAgent holds records from a bead's agent (beadAgent) or a crew member's
// pane. A crew member owns no bead, so its pane reaches no own-bead exception;
// other caller classes keep beadAgent's existing treatment.
func (w *wtx) prAgent(ctx context.Context, beadID, key string) (*Session, error) {
	sess, err := beadAgent(w.Tx, ctx)
	if err != nil || sess != nil || key == "" {
		return sess, err
	}
	if kind, _, err := callerIn(w.Tx, ctx); err != nil || kind != CallerCrew {
		return nil, err
	}
	crew, err := paneCrew(w.Tx, callerOf(ctx))
	if err != nil || crew == nil {
		return nil, err
	}
	where := "new bead"
	if beadID != "" {
		where = "bead " + beadID
	}
	return nil, fmt.Errorf("%s: %s is a person's or the yard's to write on a pull request's bead, and this is the crew member %s's pane, whatever actor the command names; ask the operator: yardr bead ask <bead> - with the question on stdin (what should be written, and why)", where, key, crew.Name)
}

// checkMergeOK refuses a bead's agent or a crew member's pane (prAgent) a patch
// that records merge_head, on any bead, its own included, and one that grants
// or takes the merge-ok label on a bead its session does not own. merge_head is
// the commit a maintainer said yes to, so it is a person's to write; the
// reviewer's part is the label, for a bot's bump, which merge-pr merges at the
// head it has. The label is the whole of the permission to merge the pull
// request, so an agent that could say it on another bead could have the yard
// merge a pull request nobody cleared. check alone lets a pane write any bead
// no session owns, which a pull request waiting at approved is.
func (w *wtx) checkMergeOK(ctx context.Context, b *beadRow, p BeadPatch) error {
	_, yes := p.Metadata[metaMergeHead]
	if !yes && !slices.Contains(p.AddLabels, labelMergeOK) && !slices.Contains(p.RemoveLabel, labelMergeOK) {
		return nil
	}
	sess, err := w.prAgent(ctx, b.ID, labelMergeOK+" or "+metaMergeHead)
	if err != nil || sess == nil || (sess.Bead == b.UUID && !yes) {
		return err
	}
	return fmt.Errorf("bead %s: the session %s of a bead's agent may say merge-ok only on its own bead %s and may not record merge_head on any, whatever actor the command names; the reviewer says merge-ok on the pull request it read, and a maintainer's yes is theirs: yardr bead note %s - with the words on stdin (why it is merge-ok)",
		b.ID, sess.ID, handlesIn(w.Tx).of(sess.Bead), b.ID)
}

// metaReviewedHead is the commit a reviewer read, as the reviewer records it
// on the pull request's bead before it reports done (the contributors pack's
// review stage): pr-ci runs the depot's tests on the head the bead names and
// on no other.
const metaReviewedHead = "reviewed_head"

// checkReviewedHead refuses a bead's agent (prAgent) a patch that records
// reviewed_head on a bead its session does not own, as checkMergeOK does for
// merge-ok. pr-ci runs a pull request's code only on the head the bead says
// was read, so an agent that could say it on another bead could have the yard
// run a head nobody read, as the operator. On its own bead the agent may: what
// the field answers is a push between the read and the run, not a reviewer
// that lies about what it read. A person may write it anywhere, a maintainer
// who read the head themselves included.
func (w *wtx) checkReviewedHead(ctx context.Context, b *beadRow, p BeadPatch) error {
	if _, ok := p.Metadata[metaReviewedHead]; !ok {
		return nil
	}
	sess, err := w.prAgent(ctx, b.ID, metaReviewedHead)
	if err != nil || sess == nil || sess.Bead == b.UUID {
		return err
	}
	return fmt.Errorf("bead %s: the session %s of a bead's agent may record reviewed_head only on its own bead %s, whatever actor the command names; it says which head the reviewer read, and the reviewer records it on the pull request it read: yardr bead note %s - with the words on stdin (which head should be read)",
		b.ID, sess.ID, handlesIn(w.Tx).of(sess.Bead), b.ID)
}

// metaReview is the review a reviewer stored on the bead it read, as the
// public line's reviewers do (the flow yardr.public): post-review posts it
// on the bead's pull request as the yard's bot and sends the bead on the way
// its outcome says, giving merge-ok with an approval.
const metaReview = "review"

// checkReview refuses a bead's agent (prAgent) a patch that records review
// on a bead its session does not own, as checkReviewedHead does for
// reviewed_head. The stored review is posted in public as the yard's bot and
// decides the bead's way on, so an agent that could say it on another bead
// could put its own words on another bead's pull request and have the yard
// merge a head its reviewers rejected. On its own bead the agent may: the
// review is the reviewer's own to write. A person may write it anywhere, and
// the posting script empties it once posted, as no bead's agent.
func (w *wtx) checkReview(ctx context.Context, b *beadRow, p BeadPatch) error {
	if _, ok := p.Metadata[metaReview]; !ok {
		return nil
	}
	sess, err := w.prAgent(ctx, b.ID, metaReview)
	if err != nil || sess == nil || sess.Bead == b.UUID {
		return err
	}
	return fmt.Errorf("bead %s: the session %s of a bead's agent may record review only on its own bead %s, whatever actor the command names; it is the review the yard posts on the pull request it read, and the reviewer stores it on the pull request it read: yardr bead note %s - with the words on stdin (which review should be stored)",
		b.ID, sess.ID, handlesIn(w.Tx).of(sess.Bead), b.ID)
}

// labelFixOK is the maintainer's pick of a pull request's bead for a fix
// round (the contributors pack's fix stage): with metaFixHead it says which
// reviewed head the yard may fix and push back onto the pull request.
// metaFixCommit is the commit the fix builder made on that head, which the
// push script pushes.
const (
	labelFixOK    = "fix-ok"
	metaFixHead   = "fix_head"
	metaFixCommit = "fix_commit"
)

// checkPicks refuses a bead's agent (prAgent) a patch that grants or
// takes a maintainer's pick label on any bead, its own included: fix-ok,
// the pick of a pull request to fix, and ci-ok, the pick of one to run the
// yard's CI on again. The pick is a maintainer's, in the merge-ok shape but
// stricter: checkMergeOK lets a session say the label on its own bead, and a
// self-pick here would route the bead to fix, whose push script pushes as the
// App, or back to ciwait, spending a reviewer's changes verdict. fix_head
// rides with the yard's heads (yardHeads), refused on any bead with the same
// write. fix_commit is the builder's own to write, as reviewed_head is the
// reviewer's: what the field answers is a push between the fix and the push,
// not a builder that lies about what it committed. The push script writes it
// too, as the session on its own bead, once the push is out: it makes the
// builder's commit again as the App's own, and the commit it pushed is then
// the one on the branch.
func (w *wtx) checkPicks(ctx context.Context, b *beadRow, p BeadPatch) error {
	for _, pick := range []struct{ label, why, note string }{
		{labelFixOK, "the pick of a pull request to fix is a maintainer's", "why it should be fixed"},
		{labelCIOK, "the pick of a pull request to run CI on again is a maintainer's", "why CI should run again"},
	} {
		if slices.Contains(p.AddLabels, pick.label) || slices.Contains(p.RemoveLabel, pick.label) {
			sess, err := w.prAgent(ctx, b.ID, pick.label)
			if err != nil || sess == nil {
				return err
			}
			return fmt.Errorf("bead %s: the session %s of a bead's agent may not say %s on any bead, whatever actor the command names; %s: yardr bead note %s - with the words on stdin (%s)",
				b.ID, sess.ID, pick.label, pick.why, b.ID, pick.note)
		}
	}
	if _, ok := p.Metadata[metaFixCommit]; !ok {
		return nil
	}
	sess, err := w.prAgent(ctx, b.ID, metaFixCommit)
	if err != nil || sess == nil || sess.Bead == b.UUID {
		return err
	}
	return fmt.Errorf("bead %s: the session %s of a bead's agent may record fix_commit only on its own bead %s, whatever actor the command names; it says which commit the fix made, and the builder records it on the pull request it fixed: yardr bead note %s - with the words on stdin (which commit should be pushed)",
		b.ID, sess.ID, handlesIn(w.Tx).of(sess.Bead), b.ID)
}

// labelCIOK is a maintainer's pick of a pull request's bead to run the yard's
// CI on again (the contributors pack's ciwait stage): on a bead waiting in
// contributor it lets a hand move it back to ciwait at the head its reviewer
// read, and pr-ci spends it when its run starts, so each run takes a fresh
// pick.
const labelCIOK = "ci-ok"

// flowContributorsPR is the flow of a pull request from outside, as an import
// of the contributors pack names it.
const flowContributorsPR = "contributors.pr"

// checkCIOK refuses moving row, a pull request's bead waiting in contributor,
// back to ciwait without its maintainer's pick, the ci-ok label. The stage's
// group has no members, so the move is ungated without it, and any agent
// could spend a reviewer's changes verdict without a maintainer's override;
// pr-ci's head checks stop wrong heads, not skipped re-reviews. With the
// label the move goes, and pr-ci spends it when its run starts. Any other
// flow or move is allowed, as a bead no flow governs is.
func checkCIOK(f *Flow, row *beadRow, stage string) error {
	if f == nil || f.Name != flowContributorsPR || row.Stage != "contributor" || stage != "ciwait" {
		return nil
	}
	if slices.Contains(row.Labels, labelCIOK) {
		return nil
	}
	return fmt.Errorf("bead %s: contributor -> ciwait is a maintainer's pick of the pull request to run CI on again at the head its reviewer read, and needs the label ci-ok and a note saying who decided and why: yardr bead update %s --add-label ci-ok, then yardr bead note %s - with the words on stdin (who decided and why). pr-ci spends the label when its run starts, so each run takes a fresh pick",
		row.ID, row.ID, row.ID)
}

// agentCreateLabels are the labels a bead's agent may not create a bead
// with, and agentCreateMeta the metadata keys, each with the words the
// refusal gives for who writes it instead. createRecord asks them as one
// loop; the yard's heads (yardHeads) are asked beside them.
var agentCreateLabels = []struct{ key, why string }{
	{labelMergeOK, "a reviewer says it on the pull request it read"},
	{labelFixOK, "a maintainer's pick is theirs"},
	{labelCIOK, "a maintainer's pick is theirs"},
}

var agentCreateMeta = []struct{ key, why string }{
	{metaMergeHead, "a maintainer's yes is theirs"},
	{metaCIHead, "the script that ran the tests writes it"},
	{metaReviewedHead, "a reviewer records it on the pull request it read"},
	{metaFixCommit, "the builder records it on the pull request it fixed"},
	{metaReview, "a reviewer stores it on the pull request it read"},
}

// createRecord is the first record above that b carries, and why; "" for none.
func createRecord(b Bead) (key, why string) {
	for _, no := range agentCreateLabels {
		if slices.Contains(b.Labels, no.key) {
			return no.key, no.why
		}
	}
	for _, no := range agentCreateMeta {
		if _, ok := b.Metadata[no.key]; ok {
			return no.key, no.why
		}
	}
	return yardHead(b.Metadata)
}

// checkReviewRecords runs the two checks on what a reviewer records of the
// pull request it read: the head (checkReviewedHead) and the review of it
// (checkReview), which the reviewer writes in one update.
func (w *wtx) checkReviewRecords(ctx context.Context, b *beadRow, p BeadPatch) error {
	if err := w.checkReviewedHead(ctx, b, p); err != nil {
		return err
	}
	return w.checkReview(ctx, b, p)
}

// metaCIHead is the commit the yard's own CI passed on, as the script that runs
// the depot's tests on a pull request's head records it (the contributors
// pack's ciwait stage, pr-ci), and as merge-pr takes it: the whole of the
// pull request's CI.
const metaCIHead = "ci_head"

// checkCIHead refuses a bead's agent (prAgent) a patch that records ci_head,
// on any bead, its own included. merge-pr merges on ci_head as it finds it, so
// an agent that could write it could have the yard merge a pull request nothing
// ran the tests of, and the agent that reads a pull request's text is exactly
// the one a pull request would try to talk into it. The script that ran the
// tests writes it, as a person may.
func (w *wtx) checkCIHead(ctx context.Context, b *beadRow, p BeadPatch) error {
	if _, ok := p.Metadata[metaCIHead]; !ok {
		return nil
	}
	sess, err := w.prAgent(ctx, b.ID, metaCIHead)
	if err != nil || sess == nil {
		return err
	}
	return fmt.Errorf("bead %s: the session %s of a bead's agent may not record ci_head, whatever actor the command names; it says which head the yard's CI passed on, and the script that ran the tests writes it: yardr bead note %s - with the words on stdin (why CI should run again)",
		b.ID, sess.ID, b.ID)
}

// metaAcceptedHead is the commit a maintainer accepted a pull request at, as
// the dispatcher records it when the source says accepted (the contributors
// pack's triage stage), as the yard records it when a maintainer picks the
// accepting option of the card that showed the commit (stagehead.go), and as
// a maintainer records it by hand: pr-ci runs the depot's tests on the head
// of a pull request that waited in triage only when it is this commit.
const metaAcceptedHead = "accepted_head"

// yardHeads are the head records of a pull request's bead that a bead's agent
// may not write on any bead, its own included, each with what writes it:
// accepted_head, which says what a maintainer accepted, fix_head, which says
// what a maintainer picked to fix, and pr_head and pr_head_told, which the
// card a maintainer says yes on shows the head by (stagehead.go). An agent
// that could write them could show a maintainer a head the pull request never
// had, and who pushed it, and the agent that reads a pull request's text is
// exactly the one a pull request would try to talk into it.
var yardHeads = []struct{ key, why string }{
	{metaAcceptedHead, "it says which head a maintainer accepted, and the maintainer writes it"},
	{metaFixHead, "it says which head a maintainer picked to fix, and the maintainer writes it"},
	{MetaPRHead, "it is the head the pull request's deliveries told, which the dispatcher records and the card a maintainer says yes on shows"},
	{MetaPRHeadTold, "it is what the delivery that told the head said of it, which the dispatcher records and the card a maintainer says yes on shows"},
}

// yardHead is the first of the yard's head records that meta holds, and why a
// bead's agent may not write it; "" for none.
func yardHead(meta map[string]any) (key, why string) {
	for _, h := range yardHeads {
		if _, ok := meta[h.key]; ok {
			return h.key, h.why
		}
	}
	return "", ""
}

// checkAcceptedHead refuses a bead's agent (prAgent) a patch that records
// the yard's heads (yardHeads: accepted_head, fix_head, pr_head, pr_head_told),
// on any bead, its own included. accepted_head says which commit a person judged
// before the yard ran
// any of it, so an agent that could write it could make the head it was handed
// the accepted one. The dispatcher records the heads for the source's word, and
// a person may; a maintainer's pick of a card records accepted_head too, past
// this check, which is of an agent's patch alone.
func (w *wtx) checkAcceptedHead(ctx context.Context, b *beadRow, p BeadPatch) error {
	key, why := yardHead(p.Metadata)
	if key == "" {
		return nil
	}
	sess, err := w.prAgent(ctx, b.ID, key)
	if err != nil || sess == nil {
		return err
	}
	return fmt.Errorf("bead %s: the session %s of a bead's agent may not record %s, whatever actor the command names; %s: yardr bead note %s - with the words on stdin (which head should be recorded)",
		b.ID, sess.ID, key, why, b.ID)
}
