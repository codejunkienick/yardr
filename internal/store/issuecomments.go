package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	bolt "go.etcd.io/bbolt"
)

// bIssueComments holds the questions still to comment on an issue:
// <event seq>\x00<hook>.
var bIssueComments = []byte("issue_comments")

func init() { allBuckets = append(allBuckets, bIssueComments) }

// CommentCall is the name of the call a source declares for a comment on an
// issue: the call an agent is granted to post one, the grant the crew member a
// hook acts as must hold for the yard to post one in its name, and the call
// the daemon makes to post it where the source has no thread commands.
const CommentCall = "comment"

// IssueComment is a question to put on the issue a bead tracks. The bead
// came to a stage on the outcome question, and the yard put a card there for
// its person (putStageAsks); a person who lives in the issue's source sees the
// question there as well, and answers on the card. It is kept as an IssueMove
// is and for the same reasons: written with the bead's event, so that none is
// missed and none is made twice, posted afterwards by the daemon, which alone
// reads the crew member's credential, and gone once IssueCommented or
// IssueCommentSkipped has logged how it ended. Until then it survives any
// restart.
//
// The words are fixed when the card is put, so that the comment says what the
// card does however long it waits for the source, and so is the key: the
// comment's own id where the source takes one, so a retry after an answer was
// lost finds the comment the first try left and posts nothing again.
type IssueComment struct {
	// ID is "<seq>/<hook>": one comment per entry of the bead and hook.
	ID   string `json:"id"`
	Seq  uint64 `json:"seq"` // the bead's event that entered the stage
	Hook string `json:"hook"`
	As   string `json:"as"`
	Bead string `json:"bead"` // stored as the UUID, returned as the handle
	// Stage is the stage the question was asked in: a comment is not posted
	// once the bead has left it.
	Stage  string `json:"stage"`
	Source string `json:"source"`
	URL    string `json:"url"`
	Thread string `json:"thread,omitempty"`
	Key    string `json:"key"`
	Body   string `json:"body"`
	// At is when the question was asked.
	At time.Time `json:"at"`
	// Attempts counts the posts that failed, Error is what the last one
	// said, and RetryAt when the next is due.
	Attempts int        `json:"attempts,omitempty"`
	Error    string     `json:"error,omitempty"`
	RetryAt  *time.Time `json:"retry_at,omitempty"`
}

// SkipStale is why a comment was not posted when it had stopped being the
// yard's to post before it could be: the bead left the stay the question was
// asked in, so a person who read it on the issue would read one already
// answered, or the hook that asked it was removed, and what a hook had still
// to do is not done behind the back of whoever removed it.
const SkipStale = "stale"

// reportedEntry is who reported the question or failed outcome that brought
// the bead into the stay entry names, the outcome, the group that owned it
// then and the stage it left, all "" where the stay began otherwise. Both are
// for the person to read; only a question is told to the issue.
func reportedEntry(tx *bolt.Tx, entry uint64) (actor, outcome, group, from string, err error) {
	var e Event
	if ok, err := get(tx, bEvents, seqKey(entry), &e); err != nil || !ok {
		return "", "", "", "", err
	}
	if outcome, _ := e.Data["outcome"].(string); outcome == questionOutcome || outcome == failedOutcome {
		group, _ = e.Data["group"].(string)
		from, _ = e.Data["from"].(string)
		return e.Actor, outcome, group, from, nil
	}
	return "", "", "", "", nil
}

// askComment says an ask on an issue, for a reader who has the issue and not
// the card: the question the card has, the lines it quotes under it, each
// option with what picking it does, and where the answer is given. The card's
// first context line is the bead's header with its branch, which is the
// yard's and no use there; the bead's id is in the question. Answering on the
// issue is not offered: nothing reads a comment as an answer to a card.
func askComment(id string, ask Ask) string {
	var b strings.Builder
	fmt.Fprintf(&b, "**%s**\n", OneLine(ask.Question))
	for _, line := range ask.Context[min(1, len(ask.Context)):] {
		fmt.Fprintf(&b, "\n- %s", OneLine(line))
	}
	if len(ask.Options) > 0 {
		b.WriteString("\n\nThe options:\n")
		for i, o := range ask.Options {
			fmt.Fprintf(&b, "\n%d. **%s**", i+1, OneLine(o.Label))
			if o.Consequence != "" {
				fmt.Fprintf(&b, ": %s", OneLine(o.Consequence))
			}
		}
	}
	fmt.Fprintf(&b, "\n\nAnswer on the yard's card for %s: `yardr review` at the yard, or in footplate. A reply on this issue does not answer it.", id)
	return b.String()
}

// queueAskComments writes, as the event seq that put row in stage is logged,
// one IssueComment of ask for every issue row tracks whose source has a hook
// that acts as a crew member. The first hook by name makes it: a second would
// comment twice. A bead tracks at most one issue per source, so one comment
// goes to each.
func (w *wtx) queueAskComments(row *beadRow, seq uint64, stage string, ask Ask) error {
	links, err := beadLinks(w.Tx, row.UUID)
	if err != nil {
		return err
	}
	links = slices.DeleteFunc(links, func(l linkRow) bool { return l.Kind != LinkTracks })
	if len(links) == 0 {
		return nil
	}
	body := askComment(row.ID, ask)
	// Collected first: a hook is not read under the cursor a put moves.
	var comments []IssueComment
	err = each(w.Tx, bHooks, "", func(_ []byte, h *Hook) error {
		if h.As == "" {
			return nil
		}
		for _, l := range links {
			if l.Source != h.Source || slices.ContainsFunc(comments, func(c IssueComment) bool { return c.Source == l.Source }) {
				continue
			}
			comments = append(comments, IssueComment{ID: fmt.Sprintf("%d/%s", seq, h.Name), Seq: seq, Hook: h.Name, As: h.As,
				Bead: row.UUID, Stage: stage, Source: l.Source, URL: l.URL, Thread: l.Thread,
				Key: newReplyKey(), Body: body, At: now()})
		}
		return nil
	})
	for _, c := range comments {
		if err == nil {
			err = put(w.Tx, bIssueComments, issueMoveKey(c.Seq, c.Hook), c)
		}
	}
	return err
}

// IssueComments lists the comments still to post, oldest event first.
func (s *Store) IssueComments(ctx context.Context) ([]IssueComment, error) {
	out := []IssueComment{}
	err := s.read(func(tx *bolt.Tx) error {
		h := handlesIn(tx)
		return each(tx, bIssueComments, "", func(_ []byte, c *IssueComment) error {
			c.Bead = h.of(c.Bead)
			out = append(out, *c)
			return nil
		})
	})
	return out, err
}

// changeIssueComment reads the comment id names for fn, which ends it (done)
// or leaves a changed record to keep.
func (s *Store) changeIssueComment(id string, fn func(w *wtx, c *IssueComment) (done bool, err error)) error {
	key, err := issueMoveID(id)
	if err != nil {
		return fmt.Errorf("issue comment %q: want <event seq>/<hook>", id)
	}
	return s.write(func(w *wtx) error {
		var c IssueComment
		if ok, err := get(w.Tx, bIssueComments, key, &c); err != nil {
			return err
		} else if !ok {
			return fmt.Errorf("issue comment %s: %w", id, ErrNotFound)
		}
		done, err := fn(w, &c)
		if err != nil {
			return err
		}
		if done {
			return w.Bucket(bIssueComments).Delete([]byte(key))
		}
		return put(w.Tx, bIssueComments, key, c)
	})
}

// IssueCommentFailed records a post that failed and when the next is due. No
// event is logged for a try: the comment shows its last error while it waits
// (IssueComments), and thread_comment_skipped tells of one given up.
func (s *Store) IssueCommentFailed(ctx context.Context, id, reason string, retryAt time.Time) error {
	return s.changeIssueComment(id, func(_ *wtx, c *IssueComment) (bool, error) {
		at := retryAt.UTC()
		c.Attempts, c.Error, c.RetryAt = c.Attempts+1, reason, &at
		return false, nil
	})
}

// commentGrant refuses a post when the crew member is gone, the source
// declares no comment call, or the member holds no explicit grant of it. A
// general read grant cannot authorize a write, even when the source
// misdeclares its comment call as a read. Only the operator gives a grant for
// a comment on this source. A zero IssueSkip means the member may post.
func commentGrant(tx *bolt.Tx, c *IssueComment) (IssueSkip, error) {
	var r CrewMember
	if ok, err := get(tx, bCrew, c.As, &r); err != nil {
		return IssueSkip{}, err
	} else if !ok {
		return IssueSkip{Reason: SkipNoGrant, Detail: fmt.Sprintf("crew member %s, which hook %s acts as, is gone", c.As, c.Hook)}, nil
	}
	_, d, err := sourceIn(tx, c.Source)
	if errors.Is(err, ErrNotFound) {
		return IssueSkip{Reason: SkipFailed, Detail: fmt.Sprintf("source %s is declared by no line or connector of this yard, so it has no %s call and the yard cannot post in it", c.Source, CommentCall)}, nil
	} else if err != nil {
		return IssueSkip{}, err
	}
	_, ok := d.Call(CommentCall)
	if !ok {
		return IssueSkip{Reason: SkipFailed, Detail: fmt.Sprintf("source %s declares no %s call, so the yard cannot post in it", c.Source, CommentCall)}, nil
	}
	var g SourceGrant
	if _, err := get(tx, bSourceGrants, grantKey(d.Name, Grantee{Crew: r.Name}, ""), &g); err != nil {
		return IssueSkip{}, err
	}
	if !slices.Contains(g.Calls, CommentCall) {
		return IssueSkip{Reason: SkipNoGrant, Detail: fmt.Sprintf("crew member %s may not comment in %s: it holds no grant of the %s call. The operator allows it with yardr source grant %s %s --crew %s",
			c.As, c.Source, CommentCall, c.Source, CommentCall, c.As)}, nil
	}
	return IssueSkip{}, nil
}

// IssueCommentAllowed says why the comment id names may not be posted: the
// crew member's refusal (commentGrant), or that the bead is no longer in the
// stay the question was asked in. A zero IssueSkip when it may. The daemon
// asks before it calls the source.
func (s *Store) IssueCommentAllowed(ctx context.Context, id string) (IssueSkip, error) {
	key, err := issueMoveID(id)
	if err != nil {
		return IssueSkip{}, fmt.Errorf("issue comment %q: want <event seq>/<hook>", id)
	}
	var skip IssueSkip
	err = s.read(func(tx *bolt.Tx) error {
		var c IssueComment
		if ok, err := get(tx, bIssueComments, key, &c); err != nil {
			return err
		} else if !ok {
			return fmt.Errorf("issue comment %s: %w", id, ErrNotFound)
		}
		if tx.Bucket(bHooks).Get([]byte(c.Hook)) == nil {
			skip = IssueSkip{Reason: SkipStale, Detail: fmt.Sprintf("hook %s was removed before the question was commented", c.Hook)}
			return nil
		}
		// The stay is what the question was about: the bead may have gone on,
		// or come back to the stage with a question of its own.
		entry, err := latestStayEntry(tx, c.Bead)
		if err != nil {
			return err
		}
		if entry != c.Seq {
			skip = IssueSkip{Reason: SkipStale, Detail: fmt.Sprintf("bead %s has left the stay the question was asked in (%s), so the issue is not told it", handlesIn(tx).of(c.Bead), c.Stage)}
			return nil
		}
		skip, err = commentGrant(tx, &c)
		return err
	})
	return skip, err
}

// data is what both of a comment's events say: the hook that caused it, the
// crew member acted as, the issue, the stage the question was asked in and
// the event that put the bead there.
func (c *IssueComment) data(extra map[string]string) map[string]any {
	data := map[string]any{"hook": c.Hook, "crew": c.As, "source": c.Source, "url": c.URL,
		"stage": c.Stage, "cause": c.Seq}
	if c.Thread != "" {
		data["thread"] = c.Thread
	}
	for k, v := range extra {
		if v != "" {
			data[k] = v
		}
	}
	return data
}

// PostedComment is what the source answered of a comment it took: its id, the
// one the claim stage leaves out of the words it copies, and where it stands.
type PostedComment struct {
	ID  string `json:"id"`
	URL string `json:"url,omitempty"`
}

// commentNote is the note a posted comment leaves on its bead. Its first line
// is "comment <id>", the form the Result: note of a post has, so that whoever
// reads the issue's comments back can tell the yard's from the person's by the
// ids in the bead's notes.
func commentNote(c *IssueComment, p PostedComment) string {
	text := fmt.Sprintf("comment %s\nThe question asked of the person was commented on %s", p.ID, c.URL)
	if p.URL != "" {
		text += " (" + p.URL + ")"
	}
	return text + "."
}

// IssueCommented ends the comment id names: it was posted. It logs
// thread_comment on the bead with the hook as the actor, the way IssueMoved
// logs thread_state, and adds the note that has the comment's id on its first
// line. A comment whose crew member may not post it (commentGrant) is
// refused, so nothing is on record that it was not allowed. Whether the bead
// is still in the stay is not asked: the comment is on the issue already.
func (s *Store) IssueCommented(ctx context.Context, id string, posted PostedComment) error {
	if posted.ID == "" {
		return fmt.Errorf("issue comment %s: the id of the comment posted is required", id)
	}
	return s.changeIssueComment(id, func(w *wtx, c *IssueComment) (bool, error) {
		if skip, err := commentGrant(w.Tx, c); err != nil {
			return false, err
		} else if skip.Reason != "" {
			return false, fmt.Errorf("issue comment %s: %s", id, skip.Detail)
		}
		actor := "hook:" + c.Hook
		if err := w.event(c.Bead, "thread_comment", actor, c.data(map[string]string{"comment": posted.ID, "comment_url": posted.URL})); err != nil {
			return false, err
		}
		return true, w.addNote(c.Bead, NoteNote, commentNote(c, posted), actor)
	})
}

// IssueCommentSkipped ends the comment id names without it having been
// posted, and logs thread_comment_skipped on the bead with the reason.
func (s *Store) IssueCommentSkipped(ctx context.Context, id string, skip IssueSkip) error {
	if !slices.Contains([]string{SkipNoGrant, SkipFailed, SkipStale}, skip.Reason) {
		return fmt.Errorf("issue comment %s: %q is no reason to skip it", id, skip.Reason)
	}
	return s.changeIssueComment(id, func(w *wtx, c *IssueComment) (bool, error) {
		data := c.data(map[string]string{"reason": skip.Reason, "detail": skip.Detail})
		if c.Attempts > 0 {
			data["attempts"] = c.Attempts
		}
		return true, w.event(c.Bead, "thread_comment_skipped", "hook:"+c.Hook, data)
	})
}
