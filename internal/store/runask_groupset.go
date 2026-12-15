// The group set row of the run list (runList): a group's prompt, an exec
// group's command, a permission preset that never asks, its reasoning
// effort or its model, changed on a card and set only on the operator's
// approval (design yardr-m90n 3.5). What a later session of the group runs
// is what the change sets, so the prompt, command, preset and effort are
// never told after they run: the delegated leg refuses all four. A model
// it carries (groupDelegates), told after it runs as any delegated change
// is; the card is the door that asks first. The card shows each whole,
// what stands now and what will, and is weighed code, but for an effort
// alone, which brings no program. The words
// ride as the terminal's own, so the card's command pastes into a terminal,
// except the preset, which a terminal reads into the kind's flags and the
// card names by its label (runask_strong.go), and the word effort=default,
// which a terminal reads as --unset effort: a card takes no flags, so that is
// how it returns a group's effort to its harness's own (EffortDefault). A
// prompt is a file under the yard's home as group add's is: its path rides
// argv and its text rides beside it (AskRun.Role), held to the file at the
// card and again at the approval, which writes the text to a file of the
// yard's own and sets that (runask_promptfile.go). Every other setting of a
// group is not this card's, and refuses beside it in words that say where it
// goes instead.
//
// The row is registered here, beside its functions, as the peer set row is
// (runask_peerset.go), and not in runList's literal: runask.go stands at the
// file-size ceiling the test gate holds (.yardr/test).
package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// groupSetUse is how a refusal names the group set row.
const groupSetUse = "yardr group set <name> prompt=<file> | cmd=<command> | preset=<preset> | effort=<level> | model=<model>"

// groupSetKeys are the settings the row carries, in the order its stored
// form writes them.
var groupSetKeys = []string{"prompt", "cmd", "preset", "effort", "model"}

func init() {
	runList = append(runList, runCommand{
		words:       []string{"group", "set"},
		use:         groupSetUse,
		description: "Change some settings of a group and keep the rest",
		parse:       parseGroupSet,
		checkRun:    checkGroupSet,
		cardRun:     (*wtx).groupSetCard,
		stale:       (*wtx).groupSetStale,
		weigh:       groupSetWeight,
		runRun:      runGroupSet,
	})
}

// parseGroupSet reads the words of group set <name> that carry the strong
// few. It reads no record of the yard. Words that carry none are not this
// row's: the other settings of a group are the operator's alone, or the
// yardmaster's for the operator, and askedRun refuses them in those words.
func parseGroupSet(rest []string) ([]string, error) {
	if len(rest) == 1 && !strings.HasPrefix(rest[0], "-") && !strings.Contains(rest[0], "=") {
		return rest, nil // its cmd rides beside it (AskRun.Cmd), held by groupSetProposal
	}
	name, sets, err := strongSetWords(groupSetUse, "group set", "group", groupSetKeys, rest)
	if err != nil {
		return nil, err
	}
	return strongSetArgv(name, sets, groupSetKeys), nil
}

// groupSetSpec is a group set proposal as the yard holds it: the group as it
// stands and as the approval would leave it, the config keys the approval
// writes and those it removes, the prompt text its file was held to, and the
// preset resolved to the flags of the kind the group starts.
type groupSetSpec struct {
	name   string
	have   Group
	want   Group
	set    map[string]any
	unset  []string
	prompt string
	kind   string
	preset Permission
}

// changed are the config keys the card sets and those it unsets, as the keys
// of one map, which is all strongBack reads of it: it puts each back to what
// the group held.
func (s groupSetSpec) changed() map[string]any {
	out := maps.Clone(s.set)
	for _, key := range s.unset {
		out[key] = nil
	}
	return out
}

// groupSetProposal holds a group set ask to the yard as it stands: the group
// is there, a prompt is a file under the yard's home that holds the text the
// ask carries, a preset is one of its kind's that never asks, a model is no
// flag, the word default for an effort names a group that sets one, and the
// config that results is one the store would save (configProblems, as
// putGroup holds it),
// so a command on a runner that reads none of it is refused here in the
// store's words.
func (w *wtx) groupSetProposal(run AskRun) (groupSetSpec, error) {
	name, sets := strongSetOf(run.Argv)
	spec := groupSetSpec{name: name, set: map[string]any{}}
	if ok, err := get(w.Tx, bGroups, name, &spec.have); err != nil {
		return groupSetSpec{}, err
	} else if !ok {
		return groupSetSpec{}, fmt.Errorf("group %s: %w", name, ErrNotFound)
	}
	subject := "group " + name
	if err := carriedCmd(subject, run.Cmd, sets); err != nil {
		return groupSetSpec{}, err
	} else if len(sets) == 0 {
		return groupSetSpec{}, fmt.Errorf("--run takes %s: it sets nothing: name a setting, or carry the cmd beside it (--run-cmd)", groupSetUse)
	}
	if path, ok := sets["prompt"]; ok {
		saved, err := w.heldPrompt(name, subject, path, run.Role, promptWords{
			otherwise: "the prompt is set in a terminal, with yardr group set " + name + " prompt=<file>", spelled: "prompt=<path>"})
		if err != nil {
			return groupSetSpec{}, err
		}
		spec.set["prompt"], spec.prompt = saved, run.Role
	} else if run.Role != "" {
		return groupSetSpec{}, fmt.Errorf("%s: the ask carries prompt text but names no prompt: name the file it was read from as prompt=<path>", subject)
	}
	if cmd, ok := sets["cmd"]; ok {
		spec.set["cmd"] = cmd
	}
	if level, ok := sets["effort"]; ok && level == EffortDefault {
		// A card takes no --unset, so this word is the key removed. A group
		// that sets none has nothing to return, and the word would sit on
		// the card beside another change as a line that changes nothing.
		if _, stands := spec.have.Config["effort"]; !stands {
			return groupSetSpec{}, fmt.Errorf("%s: it sets no effort, so effort=%s, which returns its agents to their harness's own, would change nothing", subject, EffortDefault)
		}
		spec.unset = append(spec.unset, "effort")
	} else if ok {
		// Whether it is a level of the group's kind is the config's to
		// say, below, in the store's own words.
		spec.set["effort"] = level
	}
	if model, ok := sets["model"]; ok {
		if err := checkCardModel(subject, model); err != nil {
			return groupSetSpec{}, err
		}
		spec.set["model"] = model
	}
	if label, ok := sets["preset"]; ok {
		kind, err := w.kindOf(spec.have.Config)
		if err != nil {
			return groupSetSpec{}, err
		}
		p, err := strongPreset(w.catalogue(), subject, kind, label)
		if err != nil {
			return groupSetSpec{}, err
		}
		args := make([]any, len(p.Args))
		for i, a := range p.Args {
			args[i] = a
		}
		spec.kind, spec.preset, spec.set["args"] = kind, p, args
	}
	// Merged as the approval merges (setGroup), so what the card shows is
	// what is saved.
	config, err := MergeConfig(name, spec.have.Config, spec.set, spec.unset)
	if err != nil {
		return groupSetSpec{}, err
	}
	spec.want = spec.have
	spec.want.Config = config
	if ps := configProblems(w.catalogue(), GroupConfig, name, spec.have.Runner, spec.want.Config, spec.have.Config); len(ps) > 0 {
		return groupSetSpec{}, ps[0]
	}
	return spec, nil
}

// checkGroupSet is setting a group as the asker: what defines what the yard
// runs is the operator's, which a run ask may propose. The proposal is held
// first, so a prompt, preset or config the yard would refuse is refused in
// its own words whoever asks. The gate then is the store's own
// (checkGroupDefine), which marks what it holds to the operator alone: this
// row is what proposes it, so the mark is changed here and nowhere else.
func checkGroupSet(ctx context.Context, w *wtx, run AskRun, actor string) error {
	spec, err := w.groupSetProposal(run)
	if err != nil {
		return err
	}
	// The gate lets a change of nothing through as it lets anyone's, which
	// would read as a command to run yourself.
	if reflect.DeepEqual(asStored(spec.have.Config), asStored(spec.want.Config)) {
		return fmt.Errorf("group %s is set so already, so the command would change nothing", spec.name)
	}
	err = checkGroupDefine(ctx, w, spec.have, spec.want, actor)
	var o *OperatorOnlyError
	if errors.As(err, &o) {
		return &OperatorOnlyError{msg: o.msg, ask: Askable}
	}
	return err
}

// groupSetFingerprint is what a card of the strong few rests on of a group:
// the runner and the settings the card says something of.
func groupSetFingerprint(g Group) string {
	c := asStored(g.Config)
	return seen(g.Runner, c["prompt"], c["cmd"], c["kind"], c["args"], c["effort"], c["model"])
}

// groupSetCard is the card of group set <name>: the group, then for each
// setting the card carries what stands now and what the approval sets, each
// whole. Asking refuses a proposal the yard would refuse and one that would
// change nothing (checkGroupSet); an approval reads it again, and stale says
// what moved. The card holds the group's fingerprint and the new prompt's
// SHA-256 in Seen, and the prompt text in Role.
func (w *wtx) groupSetCard(run AskRun, _ bool) (AskRun, error) {
	spec, err := w.groupSetProposal(run)
	if err != nil {
		return AskRun{}, err
	}
	_, sets := strongSetOf(run.Argv)
	does := []string{fmt.Sprintf("changes the group %s on the %s runner: what each of its sessions runs, as the lines below say, and nothing else of it.", spec.name, spec.have.Runner)}
	seenMap := map[string]string{"group " + spec.name: groupSetFingerprint(spec.have)}
	if _, ok := sets["prompt"]; ok {
		was, _ := spec.have.Config["prompt"].(string)
		path, _ := spec.set["prompt"].(string)
		does = append(does, w.promptLines(was, path, spec.prompt)...)
		sum := sha256.Sum256([]byte(spec.prompt))
		seenMap["prompt "+path] = hex.EncodeToString(sum[:])
	}
	if cmd, ok := spec.set["cmd"].(string); ok {
		if was, _ := spec.have.Config["cmd"].(string); was != "" {
			does = append(does, fmt.Sprintf("Each session runs sh -c with %s now.", strconv.Quote(was)))
		} else {
			does = append(does, "It runs no command now.")
		}
		does = append(does, fmt.Sprintf("Each session will run sh -c with %s, as its program stands when the session starts.", strconv.Quote(cmd)))
	}
	if level, ok := spec.set["effort"].(string); ok {
		does = append(does, effortLines(w.catalogue(), spec.have.Config, level)...)
	} else if slices.Contains(spec.unset, "effort") {
		does = append(does, effortUnsetLines(spec.have.Config)...)
	}
	if model, ok := spec.set["model"].(string); ok {
		does = append(does, modelLines(spec.have.Config, model)...)
	}
	if _, ok := sets["preset"]; ok {
		does = append(does, presetLines(w.catalogue(), spec.kind, spec.kind, spec.have.Config["args"], spec.preset)...)
	}
	return AskRun{
		Argv:   run.Argv,
		Does:   does,
		Back:   strongBack("group set", spec.name, spec.have.Config, spec.changed()),
		BackBy: "only the operator",
		Seen:   seenMap,
		Role:   spec.prompt,
		Cmd:    run.Cmd,
	}, nil
}

// carriedCmd puts the cmd an ask carries beside argv into sets, where it
// carries one: one line a card shows whole, and text, as an inline cmd= is.
func carriedCmd(subject, cmd string, sets map[string]string) error {
	var js any
	switch _, dup := sets["cmd"]; {
	case cmd == "":
		return nil
	case dup:
		return fmt.Errorf("%s: the ask gives cmd twice, in the command and beside it (--run-cmd): give it once", subject)
	case strings.TrimSpace(cmd) == "" || len(cmd) > MaxRunDepotTest || strings.ContainsFunc(cmd, unicode.IsControl) || NoteLetters(cmd) != cmd:
		return fmt.Errorf("%s: the cmd beside the command is one line of at most %d bytes with no control character, which a card shows whole", subject, MaxRunDepotTest)
	case json.Unmarshal([]byte(cmd), &js) == nil:
		return fmt.Errorf("%s: cmd %s reads as JSON, which the terminal stores as a value of its own type and not as text: name a command that is plain text", subject, cmd)
	}
	sets["cmd"] = cmd
	return nil
}

// effortLines are the card's lines for an effort set where the config old
// holds the group's now: what each session is told at its start now and what
// it will be, the flags the group's kind takes it by, quoted as the card shows
// flags. The card sets no kind, so it is the one the group has, and the config
// it would leave has been held to that kind's levels (groupSetProposal).
func effortLines(cat Catalogue, old map[string]any, level string) []string {
	e, _ := cat.effort(cat.configKind(old))
	return []string{effortNow(old), fmt.Sprintf("Each session will start at the effort %s: %s are added after its other flags.", level, quotedWords(e.Words(level)))}
}

// effortUnsetLines are the card's lines for the effort removed: what each
// session is told now, and that it will be told none, so that the harness's
// own stands.
func effortUnsetLines(old map[string]any) []string {
	return []string{effortNow(old), "It will set no effort, so each session will start at its harness's own: no flag for an effort is added."}
}

// effortNow is the card's line for the effort the config old holds now.
func effortNow(old map[string]any) string {
	if was, ok := old["effort"].(string); ok {
		return fmt.Sprintf("Each session starts at the effort %s now.", was)
	}
	return "It sets no effort now, so each session starts at its harness's own."
}

// modelLines are the card's lines for a model set where the config old
// holds the group's now: what each session starts with now and what it
// will, the name going to its agent as its model flag. A group that sets
// none starts each session at its harness's own default.
func modelLines(old map[string]any, model string) []string {
	now := "It sets no model now, so each session starts with its harness's own default."
	if was, ok := old["model"].(string); ok {
		now = fmt.Sprintf("Each session starts with model %s now.", was)
	}
	return []string{now, fmt.Sprintf("Each session will start with model %s.", model)}
}

// groupSetStale says why the ask seq for group set is approved no more: the
// group was set since, or the yard would not write its card as it stands now.
func (w *wtx) groupSetStale(seq uint64, was, now AskRun) error {
	name := was.Argv[2]
	if key := "group " + name; was.Seen[key] != now.Seen[key] {
		e := lastEvent(w.Tx, "group_set", naming("name", name))
		return fmt.Errorf("ask %d was written when the group %s was another: it was set since%s. %s", seq, name, since(e), nothingRan)
	}
	return staleCard(seq, was, now)
}

// groupSetWeight weighs a group set card: its sessions run a program the
// card shows, the group's prompt, command, model or the flags that never
// ask. A card of an effort alone changes how hard they think and no
// program, so it is routine.
func groupSetWeight(_ *wtx, run AskRun) ([]AskWeight, error) {
	name, sets := strongSetOf(run.Argv)
	_ = carriedCmd("", run.Cmd, sets) // held already, at the card
	if len(strongChanged(sets)) == 0 {
		return nil, nil
	}
	return []AskWeight{weighs(WeightCode, fmt.Sprintf("%s of the group %s, which each session the yard starts for it then runs as the card shows", strings.Join(strongChanged(sets), " and "), name))}, nil
}

// runGroupSet sets the group as actor, through the store function the
// terminal's group set calls (setGroup), so the checks that function makes
// are the same: the approver is the operator, who may define a group. The
// proposal is held once more in this write, so what is saved is what the
// card showed. It answers the lines the command prints for what changed.
func runGroupSet(ctx context.Context, w *wtx, run AskRun, actor string, _ *approvedOn) (string, error) {
	spec, err := w.groupSetProposal(run)
	if err != nil {
		return "", err
	}
	ch, err := w.setGroup(ctx, spec.name, GroupEdit{Set: spec.set, Unset: spec.unset}, actor, nil)
	if err != nil {
		return "", err
	}
	if path, ok := spec.set["prompt"].(string); ok {
		if err := w.writePrompt("group "+spec.name, path, spec.prompt); err != nil {
			return "", err
		}
	}
	lines := []string{fmt.Sprintf("group %s saved", spec.name)}
	for _, key := range []string{"args", "cmd", "effort", "model", "prompt"} {
		was, had := ch.Was.Config[key]
		is, has := ch.Is.Config[key]
		if a, b := grantSettingText(was, had), grantSettingText(is, has); had != has || a != b {
			lines = append(lines, fmt.Sprintf("  %s: %s -> %s", key, or(a, "(not set)"), or(b, "(dropped)")))
		}
	}
	return strings.Join(lines, "\n"), nil
}
