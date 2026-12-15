// The identity rows of the run-ask list (runList): who a user or a crew
// member is in a source. They are one shape, and an identityParty holds
// what differs between them.
package store

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

// identityParty is whose identity a row says: word begins its command and
// names its events' party and its Seen key, says is the card's first
// sentence (of the name, who, the source and who) and weighs the weight's
// line (of who, the source and the name).
type identityParty struct {
	word, noun, they, have, use string
	says, heard, weight, weighs string
	act                         Action
	bucket                      []byte
}

var userParty = identityParty{
	word: "user", noun: "user", they: "They are", have: "They have", act: ActIdentify, bucket: bUsers,
	use:    "yardr user identity <user> --source <source> [--id <id>] [--key <key>]",
	says:   "says the user %s is %s in %s: a thread opened there for them is assigned to %s.",
	heard:  "heard as theirs",
	weight: WeightAsUser, weighs: "%s in %s counts as the user %s",
}

var crewParty = identityParty{
	word: "crew", noun: "crew member", they: "It is", have: "It has", act: ActMapIdentity, bucket: bCrew,
	use:    "yardr crew identity <crew> --source <source> [--id <id>] [--key <key>]",
	says:   "says the crew member %s is %s in %s: a mention or an assignment of %s there then reaches it.",
	heard:  "dropped as the yard's own post",
	weight: WeightTrust, weighs: "a mention of %s in %s reaches the crew member %s",
}

// row is the run list's row of the party's identity command. A user's is
// theirs to say beside the operator, and a crew member's is not.
func (p identityParty) row() runCommand {
	c := runCommand{
		words:       []string{p.word, "identity"},
		use:         p.use,
		description: "Who a " + p.noun + " is in a source (no --source: list)",
		parse:       p.parse,
		check:       p.check,
		card:        p.card,
		stale:       p.stale,
		weigh:       p.weigh,
		run:         p.run,
	}
	if p.word == userParty.word {
		c.whose = func(argv []string) string { return argv[2] }
	}
	return c
}

// parse reads the name with its --source and --id and --key, one of the two
// at least. Listing (--source left out) and removing (--rm) are no run ask:
// one needs no approval, and the other is typed.
func (p identityParty) parse(rest []string) ([]string, error) {
	args, values, err := runWords(p.use, p.word+" identity", "the operator's", rest, map[string]bool{"--source": true, "--id": true, "--key": true})
	if err != nil {
		return nil, err
	}
	switch {
	case len(args) != 1:
		return nil, fmt.Errorf("--run takes %s: one %s, not %d words", p.use, p.noun, len(args))
	case len(values["--source"]) != 1:
		return nil, fmt.Errorf("--run takes %s: one --source, not %d", p.use, len(values["--source"]))
	case len(values["--id"]) > 1:
		return nil, fmt.Errorf("--run takes %s: --id once, not %d times", p.use, len(values["--id"]))
	case len(values["--key"]) > 1:
		return nil, fmt.Errorf("--run takes %s: --key once, not %d times", p.use, len(values["--key"]))
	case len(values["--id"]) == 0 && len(values["--key"]) == 0:
		return nil, fmt.Errorf("--run takes %s: --id and/or --key", p.use)
	}
	out := []string{args[0], "--source", values["--source"][0]}
	for _, flag := range []string{"--id", "--key"} {
		if len(values[flag]) > 0 {
			out = append(out, flag, values[flag][0])
		}
	}
	return out, nil
}

// identityWords are the name, the source and the id and key of a parsed
// identity command, each of id and key "" when the command leaves it out.
func identityWords(argv []string) (name, source, id, key string) {
	name = argv[2]
	for i := 3; i+1 < len(argv); i += 2 {
		switch argv[i] {
		case "--source":
			source = argv[i+1]
		case "--id":
			id = argv[i+1]
		case "--key":
			key = argv[i+1]
		}
	}
	return name, source, id, key
}

// check is the command's own check as the asker (mayIdentify for a user,
// the operator's alone for a crew member): nil where the asker may say it
// themselves, which askedRun refuses as needing no approval.
func (p identityParty) check(ctx context.Context, w *wtx, argv []string, actor string) error {
	if err := w.may(ctx, actor, p.act, Object{Kind: ObjectKind(p.word), Name: argv[2]}); err != nil {
		// The asker may not say it, so the ask stands: say whose approval
		// it takes, in the gate's words.
		return &OperatorOnlyError{msg: err.Error(), ask: Askable}
	}
	return nil
}

// card says which party and source, what the mapping does and what stood.
// Where the source hears by identity it says what becomes of a delivery
// from the id or key, and where a user's mapping clears it from the
// source's ignore list it says so, as the write does. Asking refuses what
// would change nothing, or an identity another speaker of the yard holds.
func (p identityParty) card(w *wtx, argv []string, asking bool) (AskRun, error) {
	name, source, id, key := identityWords(argv)
	src, d, err := sourceIn(w.Tx, source)
	if err != nil {
		return AskRun{}, err
	}
	var held struct{ Identities map[string]Identity }
	if ok, err := get(w.Tx, p.bucket, name, &held); err != nil {
		return AskRun{}, err
	} else if !ok {
		return AskRun{}, fmt.Errorf("%s %s: %w", p.noun, name, ErrNotFound)
	}
	unfolded, folded := key, foldIdentityKey(w.Tx, source, key)
	key = folded
	who := identitySays(id, key)
	cur, had := held.Identities[source]
	if asking && had && cur.ID == id && cur.Key == key {
		return AskRun{}, fmt.Errorf("%s %s is %s in %s already: the command would change nothing", p.noun, name, who, source)
	}
	if asking {
		check := checkUserIdentityOneToOne
		if p.word == crewParty.word {
			check = checkCrewIdentityOneToOne
		}
		if err := check(w.Tx, name, source, Identity{ID: id, Key: key}); err != nil {
			return AskRun{}, err
		}
	}
	does := []string{fmt.Sprintf(p.says, name, who, source, who)}
	if d.HearsByIdentity() {
		does = append(does, fmt.Sprintf("%s hears by identity, so a delivery from %s is then %s.", source, who, p.heard))
	}
	if unfolded != folded {
		does = append(does, fmt.Sprintf("%s carries keys lowercase, so %s is stored as %s.", source, unfolded, folded))
	}
	if had {
		does = append(does, fmt.Sprintf("%s %s in %s now.", p.they, identitySays(cur.ID, cur.Key), source))
	} else {
		does = append(does, fmt.Sprintf("%s no identity in %s now.", p.have, source))
	}
	var cleared []string
	for _, ignored := range []string{id, key} {
		if p.word == userParty.word && ignored != "" && slices.Contains(src.Ignored, ignored) {
			cleared = append(cleared, ignored)
		}
	}
	if len(cleared) > 0 {
		does = append(does, fmt.Sprintf("%s is ignored in %s now, and the mapping clears that entry in the same write.", strings.Join(cleared, " and "), source))
	}
	back := []string{p.word, "identity", name, "--source", source}
	if had {
		if cur.ID != "" {
			back = append(back, "--id", cur.ID)
		}
		if cur.Key != "" {
			back = append(back, "--key", cur.Key)
		}
	} else {
		back = append(back, "--rm")
	}
	fingerprint, err := w.sourceSeen(src)
	if err != nil {
		return AskRun{}, err
	}
	backBy := "only the operator"
	if p.word == userParty.word {
		backBy = name + " or the operator"
	}
	return AskRun{
		Argv:   argv,
		Does:   does,
		Back:   runCommandLine(back),
		BackBy: backBy,
		Seen:   map[string]string{p.word + " " + name: seen(cur.ID, cur.Key), "source " + source: fingerprint},
	}, nil
}

// stale says why the ask seq is approved no more: the source is another
// under its name, or the party holds another identity there than the card
// says.
func (p identityParty) stale(w *wtx, seq uint64, was, now AskRun) error {
	name, source, _, _ := identityWords(was.Argv)
	if err := w.staleSource(seq, source, was, now); err != nil {
		return err
	}
	if key := p.word + " " + name; was.Seen[key] != now.Seen[key] {
		match := func(e Event) bool { return e.Data[p.word] == name && e.Data["source"] == source }
		set, removed := lastEvent(w.Tx, "identity_set", match), lastEvent(w.Tx, "identity_removed", match)
		switch {
		case set != nil && (removed == nil || set.Seq > removed.Seq):
			return fmt.Errorf("ask %d was written when the %s %s held another identity in %s: it was set since%s. %s", seq, p.noun, name, source, since(set), nothingRan)
		case removed != nil:
			return fmt.Errorf("ask %d was written when the %s %s held another identity in %s: it was removed since%s. %s", seq, p.noun, name, source, since(removed), nothingRan)
		}
		return fmt.Errorf("ask %d was written when the %s %s held another identity in %s. %s", seq, p.noun, name, source, nothingRan)
	}
	return staleCard(seq, was, now)
}

// weigh weighs the mapping: what the id or key says then counts as the
// user's, or widens who the yard listens to.
func (p identityParty) weigh(w *wtx, run AskRun) ([]AskWeight, error) {
	name, source, id, key := identityWords(run.Argv)
	who := identitySays(id, foldIdentityKey(w.Tx, source, key))
	return []AskWeight{weighs(p.weight, fmt.Sprintf(p.weighs, who, source, name))}, nil
}

// run says who the party is in the source as actor through the command's own
// store function, and answers the identity as it is stored, with each ignore
// entry the mapping cleared beside it.
func (p identityParty) run(ctx context.Context, w *wtx, argv []string, actor string, by *approvedOn) (string, error) {
	name, source, id, key := identityWords(argv)
	var cleared []string
	var err error
	if to := (Identity{ID: id, Key: key}); p.word == crewParty.word {
		err = w.setCrewIdentity(ctx, name, source, to, actor, by)
	} else {
		cleared, _, err = w.setUserIdentity(ctx, name, source, to, actor, by)
	}
	if err != nil {
		return "", err
	}
	out := fmt.Sprintf("%s %s is %s in %s", p.noun, name, identitySays(id, foldIdentityKey(w.Tx, source, key)), source)
	for _, held := range cleared {
		out += fmt.Sprintf("\n%s is no longer ignored in %s", held, source)
	}
	return out, nil
}
