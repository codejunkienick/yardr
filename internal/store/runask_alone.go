// What is the operator's alone, as a run ask is refused it (askedRun):
// commands the yard refuses anyone but the operator that no card may
// propose. Alone are what defines what the yard runs or whom it trusts,
// takes a file path, or reaches another yard. What a linked yard may do
// through a link that is made already is not: what the link carries, where
// its beads go and who its crew is here are the rows of runList, and the
// approval of one that came through that peer's own reach is refused
// (runCommand.link). Nor is a link itself: adding one, removing one and
// moving its address are rows of runList.
package store

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

// aloneRefusal renders an operator-only refusal with the alone mark as a
// run ask's refusal: what it is, is the check's own words, and that it is
// never proposed is the yard's.
func aloneRefusal(err error) error {
	return fmt.Errorf("%s; it is the operator's alone, typed in a terminal and never proposed as a run ask", err.Error())
}

// needsNoApproval refuses a proposed command the asker may run themselves,
// as the yard's own check said so. No pack is read, so a setup is said as
// a connector's and any other pack verb as a line's.
func needsNoApproval(argv []string) error {
	if argv[0] == "pack" {
		argv = append([]string{map[bool]string{true: "connector", false: "line"}[argv[1] == "setup"]}, argv[1:]...)
	}
	return fmt.Errorf("%s needs no approval: run it yourself", runCommandLine(argv))
}

// aloneCommand is a command the yard recognizes to refuse as a run ask:
// the operator's alone, or the asker's own to run. It is never stored and
// never runs from a card.
type aloneCommand struct {
	// words begin the command.
	words []string
	// parse reads the words after words: handled says they are this
	// command, and argv is them as the refusal names them. It reads no
	// record of the yard.
	parse func(rest []string) (argv []string, handled bool, err error)
	// check is the command's own permission check, the same the store
	// function refuses with, run as the asker: nil says the asker may
	// run it themselves, an operator-only error with the alone mark
	// says so, and anything else is refused as the reason the command
	// would not run.
	check func(ctx context.Context, w *wtx, argv []string, actor string) error
}

// aloneList are the commands askedRun refuses with whose they are, past
// the rows of the list. Each check is the store function's own, so the
// refusal is the yard's and cannot drift from it; the two that consult
// none (pack apply, group set with a command) say what the command does
// instead. Group set's words name the same settings the store holds to the
// operator in checkGroupDefine. Group add is no entry of this list: it is
// a row of runList (runask_groupadd.go), which proposes what defines a new
// group and refuses the rest in its own words.
//
// aloneGroupKeys are those settings: group set refuses one in words,
// before any stored group is read.
var aloneGroupKeys = []string{"cmd", "dir", "env_file", "kind", "args", "prompt", "worktrees", GroupExit}

var aloneList = []aloneCommand{{
	words: []string{"source", "add"},
	parse: aloneArgs("yardr source add <file>", 1, 1),
	check: func(ctx context.Context, w *wtx, argv []string, actor string) error {
		return w.may(ctx, actor, ActAddSource, Object{Kind: KindSource})
	},
}, {
	words: []string{"source", "key"},
	parse: aloneArgs("yardr source key <name> [NAME...]", 1, -1),
	check: func(ctx context.Context, w *wtx, argv []string, actor string) error {
		return w.may(ctx, actor, ActSetSourceKey, Object{Kind: KindSource, Name: argv[2]})
	},
}, {
	words: []string{"user", "device", "add"},
	parse: aloneArgs("yardr user device add <user> <device>", 2, 2),
	check: func(ctx context.Context, w *wtx, argv []string, actor string) error {
		if err := w.may(ctx, actor, ActAddDevice, Object{Kind: KindUser, Name: argv[3]}); err != nil {
			return err
		}
		return deviceFree(w.Tx, argv[3], argv[4])
	},
}, {
	words: []string{"user", "device", "pair"},
	parse: aloneArgs("yardr user device pair <user> <device>", 0, -1),
	check: func(ctx context.Context, w *wtx, argv []string, actor string) error {
		for _, word := range argv[3:] {
			if word == "--end" || strings.HasPrefix(word, "--end=") {
				return w.may(ctx, actor, ActEndDevicePairing, Object{Kind: KindDevice})
			}
		}
		if len(argv) != 5 {
			return fmt.Errorf("yardr user device pair <user> <device>: two names, not %d words", len(argv)-3)
		}
		if err := w.may(ctx, actor, ActAddDevice, Object{Kind: KindUser, Name: argv[3]}); err != nil {
			return err
		}
		return deviceFree(w.Tx, argv[3], argv[4])
	},
}, {
	words: []string{"pair"},
	parse: aloneArgs("yardr pair [<address> <code>]", 0, -1),
	check: func(ctx context.Context, w *wtx, argv []string, actor string) error {
		return w.may(ctx, actor, ActPair, Object{Kind: KindPeer})
	},
}, {
	words: []string{"pack", "apply"},
	parse: aloneArgs("yardr line apply <name>", 0, -1),
	check: func(ctx context.Context, w *wtx, argv []string, actor string) error {
		// No one check: applying a pack is many changes at once, each
		// with its own check, and the pack is read from the machine it
		// is applied on.
		return fmt.Errorf("applying a line or connector changes many things at once, from files of this machine: it is the operator's alone, typed in a terminal and never proposed as a run ask")
	},
}, {
	words: []string{"crew", "add"},
	parse: aloneArgs("yardr crew add <name> --set <key>=<value>", 0, -1),
	check: func(ctx context.Context, w *wtx, argv []string, actor string) error {
		// What the crew add row carries (kind, model, preset, dir and
		// the role text beside argv) is no longer the operator's alone:
		// the row proposes it. Everything else keeps the refusal below.
		if _, err := parseCrewAdd(argv[2:]); err == nil {
			return errNotRow
		}
		// Without a grant the definition is the asker's to type, if it
		// is theirs to make at all; with one on a member that is there
		// the grants are proposed apart, as crew set.
		sets, name := crewAddSets(argv[2:])
		if name == "" {
			return errNotRow
		}
		parsed, err := ParseSets(sets)
		if err != nil {
			return err
		}
		config, err := MergeConfig(name, map[string]any{}, parsed, nil)
		if err != nil {
			return err
		}
		added := crewGrantsAdded(CrewMember{}, CrewMember{Name: name, Config: config})
		if len(added) == 0 {
			return errNotRow
		}
		var r CrewMember
		if ok, err := get(w.Tx, bCrew, name, &r); err != nil {
			return err
		} else if ok {
			return fmt.Errorf("crew add defines the member whole: to change one's grants propose %s apart", runCommandLine([]string{"crew", "set", name, grantSetOf(sets)}))
		}
		return w.may(ctx, actor, ActGrantCrew, Object{Kind: KindCrew, Name: name, Does: added[0]})
	},
}, {
	words: []string{"group", "set"},
	parse: aloneArgs("yardr group set <name> [key=value ...]", 0, -1),
	check: func(ctx context.Context, w *wtx, argv []string, actor string) error {
		// The store holds the same settings to the operator in
		// checkGroupDefine; a proposal names them in words, before any
		// stored group is read, and is refused in these words.
		for i, word := range argv[2:] {
			if slices.Contains(aloneGroupKeys, word) && i > 0 && argv[1+i] == "--unset" {
				return fmt.Errorf("group set with --unset %s defines what the yard runs: it is the operator's alone, typed in a terminal and never proposed as a run ask", word)
			}
			key, value, ok := strings.Cut(word, "=")
			if !ok {
				continue
			}
			if slices.Contains(aloneGroupKeys, key) || key == "--unset" && slices.Contains(aloneGroupKeys, value) || key == "runner" && value == "exec" {
				return fmt.Errorf("group set with %s defines what the yard runs: it is the operator's alone, typed in a terminal and never proposed as a run ask", word)
			}
		}
		return errNotRow
	},
}}

// aloneArgs parses the rest of an alone command with min to max words
// (max below zero: any number), answering them whole as the refusal
// names them. The command is always handled: what it is refused as is
// the check's.
func aloneArgs(use string, min, max int) func(rest []string) ([]string, bool, error) {
	return func(rest []string) ([]string, bool, error) {
		if len(rest) < min || max >= 0 && len(rest) > max {
			return nil, true, fmt.Errorf("--run takes %s", use)
		}
		return rest, true, nil
	}
}

// crewAddSets reads a crew add's --set values and its name: the name is
// the first word that is no flag, and the sets are the values of --set,
// whole.
func crewAddSets(rest []string) (sets []string, name string) {
	for i := 0; i < len(rest); i++ {
		word := rest[i]
		if word == "--set" && i+1 < len(rest) {
			i++
			sets = append(sets, rest[i])
		} else if value, ok := strings.CutPrefix(word, "--set="); ok {
			sets = append(sets, value)
		} else if !strings.HasPrefix(word, "-") && name == "" {
			name = word
		}
	}
	return sets, name
}

// grantSetOf is the sets that name grants, as a crew set proposes them.
func grantSetOf(sets []string) string {
	var out []string
	for _, set := range sets {
		if key, _, ok := strings.Cut(set, "="); ok {
			switch key {
			case OpenThreads, SetState, MailPeers:
				out = append(out, set)
			}
		}
	}
	return strings.Join(out, " ")
}

// matchAlone refuses the words when they name what is the operator's
// alone or the asker's own to run, and answers nil for none the yard
// names so: verbatim says the words are a general card's, never joined
// and split, so a comma in one is data, the group-set entry is skipped
// (its keys ride the general card) and a form no entry reads whole is
// no match, which the carrying out refuses through the CLI's own
// validation. It reads the yard's records through the commands' own
// checks, as askedRun reads them for a row.
func (w *wtx) matchAlone(ctx context.Context, words []string, actor string, verbatim bool) error {
	for i := range aloneList {
		e := &aloneList[i]
		if verbatim && slices.Equal(e.words, []string{"group", "set"}) {
			continue
		}
		if len(words) < len(e.words) || !slices.Equal(words[:len(e.words)], e.words) {
			continue
		}
		rest, handled, err := e.parse(words[len(e.words):])
		if err != nil {
			if verbatim {
				continue
			}
			return err
		}
		if !handled {
			continue
		}
		argv := append(slices.Clone(e.words), rest...)
		if err := e.check(ctx, w, argv, actor); err != nil {
			if err == errNotRow {
				continue
			}
			if ask, ok := IsOperatorOnly(err); ok && ask == Alone {
				return aloneRefusal(err)
			}
			return err
		}
		return needsNoApproval(argv)
	}
	return nil
}

// checkAlone refuses the words as a run ask when they name what is the
// operator's alone or the asker's own to run, and answers errNotRow for
// none the yard runs from a card. It reads the yard's records through
// the commands' own checks, as askedRun reads them for a row.
func (w *wtx) checkAlone(ctx context.Context, sent []string, actor string) error {
	words := strings.Fields(strings.Join(sent, " "))
	if len(words) > 0 && words[0] == "yardr" {
		words = words[1:]
	}
	comma := strings.Contains(strings.Join(sent, " "), ",")
	if err := w.matchAlone(ctx, words, actor, false); err != nil {
		return err
	}
	if comma {
		return runNoneChar(',')
	}
	return unknownRun()
}
