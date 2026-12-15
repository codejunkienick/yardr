package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/internal/agents"
	"yardr.dev/yardr/internal/pack"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/packs"
)

func packReaderYard(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(t.TempDir()+"/y.db", agents.Catalogue())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close(context.Background()) })
	return st
}

func TestReadyStagesReadsNewestImportedLineAndMapsGroups(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	writeLine := func(stage string) string {
		t.Helper()
		dir := t.TempDir()
		for path, text := range map[string]string{
			"pack.yaml":              "name: starter\nkind: git\nflows:\n  default:\n    stages:\n      " + stage + ":\n        group: remote\n        file: flows/" + stage + ".md\n        outcomes: { done: agent }\n      agent: { group: agent, outcomes: { done: script } }\n      script: { group: script, outcomes: { done: people } }\n      people: { group: people, outcomes: { done: free } }\n      free: { outcomes: { done: end } }\n      end: { end: true }\ngroups:\n  remote: { agent: roles/remote.md }\n  agent: { agent: roles/agent.md }\n  script: { run: scripts/run.sh }\n  people: { people: true }\n",
			"flows/" + stage + ".md": "ask for " + stage + "\n",
			"roles/remote.md":        "remote role\n",
			"roles/agent.md":         "agent role\n",
			"scripts/run.sh":         "#!/bin/sh\n",
		} {
			path := filepath.Join(dir, filepath.FromSlash(path))
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return dir
	}

	olderDir := writeLine("older")
	newerDir := writeLine("handoff")
	missingDir := filepath.Join(t.TempDir(), "missing")
	commit := "1234567890abcdef1234567890abcdef12345678"
	records := []store.PackImport{
		{Pack: "starter", Depot: "a-newer", Source: newerDir, Commit: commit, Dirty: true,
			At:     time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
			Groups: map[string]string{"remote": "remote-yard", "agent": "missing-prompt", "script": "many-words", "people": "manual-group"}},
		{Pack: "starter", Depot: "z-older", Source: olderDir,
			At:     time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC),
			Groups: map[string]string{"remote": "remote-yard", "agent": "missing-prompt", "script": "many-words", "people": "manual-group"}},
		{Pack: "broken", Depot: "yard", Source: missingDir},
		{Pack: "connector", Source: missingDir},
	}
	groups := []store.Group{
		{Name: "remote-yard", Runner: store.PeerRunner, Config: map[string]any{store.GroupPeer: "north"}},
		{Name: "missing-prompt", Runner: "herdr", Config: map[string]any{"kind": "codex", "prompt": filepath.Join(t.TempDir(), "missing.md")}},
		{Name: "many-words", Runner: "exec", Config: map[string]any{"cmd": "make\tbuild"}},
		{Name: "manual-group", Runner: "manual", Members: []string{"mckean"}},
	}
	embedded, err := readyStages("", nil, nil, "gemini")
	if err != nil {
		t.Fatal(err)
	}
	starterPack, err := fs.Sub(packs.FS, "starter")
	if err != nil {
		t.Fatal(err)
	}
	parsedStarter, err := pack.Load(starterPack, "embedded in yardr")
	if err != nil {
		t.Fatal(err)
	}
	wantStarter := map[string]string{
		"default/backlog": "human", "default/new": "ai", "default/review": "ai",
		"default/review-security": "ai", "default/clear": "human", "default/approved": "script",
		"default/decide": "human", "train/backlog": "human", "train/open": "ai",
		"train/review": "ai", "train/review-security": "ai", "train/approved": "script",
		"train/in-pr": "human", "train/land": "script", "train/merge": "human", "train/decide": "human",
	}
	seenStarter := map[string]bool{}
	for _, row := range embedded {
		if row["line"] != "starter" {
			continue
		}
		key := row["flow"].(string) + "/" + row["stage"].(string)
		wantType, ok := wantStarter[key]
		if !ok {
			t.Errorf("embedded starter returned an unexpected stage: %+v", row)
			continue
		}
		seenStarter[key] = true
		if row["type"] != wantType {
			t.Errorf("embedded starter %s type = %v, want %s", key, row["type"], wantType)
		}
		var wantStage pack.Stage
		var wantFlowType string
		for _, flow := range parsedStarter.Flows {
			if flow.Name != row["flow"] {
				continue
			}
			wantFlowType = flow.Type
			for _, stage := range flow.Stages {
				if stage.Name == row["stage"] {
					wantStage = stage
				}
			}
		}
		if row["flow_type"] != wantFlowType || row["source"] != "embedded in yardr" {
			t.Errorf("embedded starter %s flow type/source = %v/%v, want %q/embedded in yardr", key, row["flow_type"], row["source"], wantFlowType)
		}
		wantFile := ""
		if wantStage.File != "" {
			text, err := parsedStarter.ReadFile(wantStage.File)
			if err != nil {
				t.Fatal(err)
			}
			wantFile = string(text)
		}
		if row["stage_file"] != wantFile {
			t.Errorf("embedded starter %s stage file = %q, want %q", key, row["stage_file"], wantFile)
		}
		wantOutcomes := make([]string, 0, len(wantStage.Outcomes))
		for _, outcome := range wantStage.Outcomes {
			wantOutcomes = append(wantOutcomes, outcome.Name)
		}
		slices.Sort(wantOutcomes)
		gotOutcomes, _ := row["outcomes"].([]string)
		if !slices.Equal(gotOutcomes, wantOutcomes) {
			t.Errorf("embedded starter %s outcomes = %v, want names %v", key, gotOutcomes, wantOutcomes)
		}
		group, _ := row["group"].(map[string]any)
		if group == nil {
			t.Errorf("embedded starter %s has no group", key)
		} else if wantType == "ai" && group["kind"] != "gemini" {
			t.Errorf("embedded starter %s group kind = %v, want the yard default", key, group["kind"])
		}
	}
	if len(seenStarter) != len(wantStarter) {
		t.Errorf("embedded starter stages = %v, want %v", seenStarter, wantStarter)
	}

	got, err := readyStages("", records, groups, "claude")
	if err != nil {
		t.Fatal(err)
	}
	var starter []map[string]any
	var broken map[string]any
	brokenCount := 0
	for _, row := range got {
		switch row["line"] {
		case "starter":
			starter = append(starter, row)
		case "broken":
			broken = row
			brokenCount++
		case "connector":
			t.Errorf("yard-level import was listed as a line: %+v", row)
		}
	}
	if len(starter) != 5 {
		t.Fatalf("starter stages = %+v, want only the five non-terminal stages of the newest record", starter)
	}
	wantSource := newerDir + " at 1234567890ab with uncommitted changes"
	wantTypes := map[string]string{"handoff": "peer", "agent": "ai", "script": "script", "people": "human", "free": "human"}
	for _, row := range starter {
		stage := row["stage"].(string)
		if row["source"] != wantSource || row["type"] != wantTypes[stage] {
			t.Errorf("stage %s source/type = %v/%v, want %q/%q", stage, row["source"], row["type"], wantSource, wantTypes[stage])
		}
		if stage == "free" {
			if row["group"] != nil {
				t.Errorf("ungrouped stage carries a group: %+v", row)
			}
			continue
		}
		group, _ := row["group"].(map[string]any)
		if group == nil {
			t.Errorf("stage %s has no group", stage)
			continue
		}
		for _, key := range []string{"name", "runner", "kind", "prompt", "cmd", "card"} {
			if _, ok := group[key]; !ok {
				t.Errorf("stage %s group lacks %q: %+v", stage, key, group)
			}
		}
		switch stage {
		case "handoff":
			if group["card"] != false || group["runner"] != "peer" || row["stage_file"] != "ask for handoff\n" {
				t.Errorf("peer stage = %+v, want an uncarryable peer group and its stage text", row)
			}
		case "agent":
			if group["kind"] != "codex" || group["prompt"] != "" || group["prompt_error"] == nil || group["card"] != true {
				t.Errorf("herdr stage = %+v, want kind, prompt error and a carryable group", row)
			}
		case "script":
			if group["cmd"] != "make\tbuild" || group["card"] != false {
				t.Errorf("exec stage = %+v, want its command and no card for a multiword command", row)
			}
		case "people":
			if group["runner"] != "manual" || group["card"] != false {
				t.Errorf("manual stage = %+v, want a non-carryable manual group", row)
			}
		}
	}
	if brokenCount != 1 || broken == nil || broken["error"] == nil || broken["stage"] != nil {
		t.Errorf("unreadable line = %+v, count %d; want one error entry without stages", broken, brokenCount)
	}

	ai, err := readyStages("ai", records, groups, "claude")
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range ai {
		if row["error"] == nil && row["type"] != "ai" {
			t.Errorf("AI filter returned a non-AI stage: %+v", row)
		}
	}

	st := packReaderYard(t)
	st.SetPackReader(packReaderFor(t.TempDir()))
	if err := st.SetSetting(ctx, store.OperatorSetting, "mckean", "mckean"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting(ctx, store.DefaultKindSetting, "codex", "mckean"); err != nil {
		t.Fatal(err)
	}
	fromStore, err := st.ReadyStages(ctx, "ai")
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range fromStore {
		if row["line"] == "starter" && row["stage"] == "new" {
			group, _ := row["group"].(map[string]any)
			if group == nil || group["kind"] != "codex" {
				t.Errorf("ReadyStages through the store has group %+v, want the yard's default kind", group)
			}
			return
		}
	}
	t.Error("ReadyStages through the store lacks the embedded starter new stage")
}

// The server's reading of an embedded source pack holds its declared
// sources' texts and command files from the binary itself.
func TestReadEmbeddedSourcePack(t *testing.T) {
	st := packReaderYard(t)
	r, err := readEmbeddedPack(context.Background(), "telegram", "", store.Mappings{}, st, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if r.Kind != "source" || len(r.Sources) != 1 || r.Sources[0].Name != "telegram" || r.Digest == "" || r.Plan == nil {
		t.Fatalf("the telegram reading = %+v", r)
	}
	if len(r.Plan.Objects) != 1 || r.Plan.Objects[0].Kind != "source" || r.Plan.Objects[0].Name != "telegram" || r.Plan.Objects[0].Action != "create" {
		t.Fatalf("the telegram source plan = %+v", r.Plan)
	}
	if _, err := readEmbeddedPack(context.Background(), "telegram", "", store.Mappings{Flow: "forged"}, st, t.TempDir()); err == nil {
		t.Error("a source pack accepted depot mappings")
	}
	if !strings.HasPrefix(r.Label, "embedded in yardr ") {
		t.Fatalf("its label = %q", r.Label)
	}
	progs := map[string]bool{}
	for _, f := range r.Sources[0].Files {
		progs[f.Program] = true
		if f.SHA256 == "" || f.Text == "" {
			t.Fatalf("command file %+v holds no bytes or hash", f)
		}
	}
	if !progs["telegram/thread"] || !progs["telegram/normalize"] {
		t.Fatalf("its command files = %v", progs)
	}
	r, err = readEmbeddedPack(context.Background(), "pushover", "", store.Mappings{}, st, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Sources) != 1 || len(r.Sources[0].Files) != 1 || r.Sources[0].Files[0].Program != "pushover/notify" ||
		r.Sources[0].Files[0].SHA256 == "" || r.Sources[0].Files[0].Text == "" {
		t.Fatalf("the pushover reading = %+v", r.Sources)
	}
	if _, err := readEmbeddedPack(context.Background(), "nosuchpack", "", store.Mappings{}, st, t.TempDir()); err == nil ||
		!strings.Contains(err.Error(), "yardr embeds nothing of that name") {
		t.Fatalf("a name yardr does not embed = %v", err)
	}
}

// The server's reading carries the pack's presets with their grants, in
// file order, for the setup card to count as pack show prints them.
func TestReadEmbeddedPackCarriesPresets(t *testing.T) {
	st := packReaderYard(t)
	r, err := readEmbeddedPack(context.Background(), "google-mail", "", store.Mappings{}, st, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Presets) != 3 || r.Presets[0].Name != "read" || r.Presets[1].Name != "drafts" || r.Presets[2].Name != "everything" {
		t.Fatalf("the google-mail presets = %+v", r.Presets)
	}
	want := [][]string{{"read", "attachment_file"}, {"read", "attachment_file", "draft"}, {"read", "attachment_file", "draft", "draft_edit"}}
	for i, p := range r.Presets {
		if len(p.Grants) != 1 || p.Grants[0].Source != "google-mail" {
			t.Fatalf("preset %s grants %+v", p.Name, p.Grants)
		}
		if strings.Join(p.Grants[0].Calls, ",") != strings.Join(want[i], ",") {
			t.Errorf("preset %s grants %v, want %v", p.Name, p.Grants[0].Calls, want[i])
		}
	}
}

// The server's preset reading resolves by source against the packs the
// binary embeds: the one pack of kind source declaring the source, with
// the build it is embedded in and the preset's calls of that source.
// An unknown preset and a source no pack declares are refused with the
// terminal named; two packs declaring one source is refused where it is
// resolved (internal/pack), which no two embedded packs do.
func TestPresetReaderFor(t *testing.T) {
	read := presetReaderFor()
	pr, err := read("google-mail", "drafts")
	if err != nil || pr.Pack != "google-mail" || pr.Preset != "drafts" ||
		!strings.HasPrefix(pr.Label, "embedded in yardr ") ||
		strings.Join(pr.Calls, ",") != "read,attachment_file,draft" {
		t.Fatalf("google-mail drafts = %+v, %v", pr, err)
	}
	// A pack of two sources answers each source's calls alone.
	pr, err = read("google-slides", "append")
	if err != nil || pr.Pack != "google-docs" || strings.Join(pr.Calls, ",") != "read,slide" {
		t.Fatalf("google-slides append = %+v, %v", pr, err)
	}
	if _, err := read("google-mail", "nosuch"); err == nil ||
		!strings.Contains(err.Error(), "connector google-mail has no preset nosuch") ||
		!strings.Contains(err.Error(), "yardr pack show google-mail") ||
		!strings.Contains(err.Error(), "in a terminal") {
		t.Fatalf("an unknown preset = %v", err)
	}
	if _, err := read("crm", "read"); err == nil ||
		!strings.Contains(err.Error(), "source crm: no embedded connector declares it") ||
		!strings.Contains(err.Error(), "in a terminal") {
		t.Fatalf("a source no embedded pack declares = %v", err)
	}
}

// A depot pack with no standing import, and then with one, is read
// against the record's depot with a plan.
func TestReadEmbeddedDepotPack(t *testing.T) {
	ctx := context.Background()
	st := packReaderYard(t)
	// Named with no depot, a pack no depot holds has none to re-apply to: the
	// refusal says a first install is asked with its depot named, and leaves
	// the terminal to a plan that still asks.
	_, err := readEmbeddedPack(ctx, "starter", "", store.Mappings{}, st, t.TempDir())
	if err == nil {
		t.Fatal("a first install named with no depot was read")
	}
	for _, want := range []string{
		"no standing import",
		`the run ask line apply starter --depot <depot>`,
		"a plan that still asks is the operator's to type in a terminal",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("a first install named with no depot = %v, want %q", err, want)
		}
	}
	if strings.Contains(err.Error(), "asks what a card cannot answer") {
		t.Errorf("a first install named with no depot is called a terminal's: %v", err)
	}
	if err := st.PutDepot(ctx, store.Depot{Name: "yardr", Path: t.TempDir()}, "mckean"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.RecordPack(ctx, store.PackImport{Pack: "starter", Depot: "yardr", Source: "embedded in yardr test"}, false, "mckean"); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	r, err := readEmbeddedPack(ctx, "starter", "", store.Mappings{}, st, home)
	if err != nil {
		t.Fatal(err)
	}
	if r.Depot != "yardr" || r.Plan == nil || len(r.Plan.Objects) == 0 {
		t.Fatalf("the starter reading = depot %q, plan %+v", r.Depot, r.Plan)
	}
	// The group the import would create for the assembly starts its cmd with
	// the pack's env, which the card carries.
	if i := slices.IndexFunc(r.Plan.Objects, func(o store.AskPlanObject) bool { return o.Kind == "group" && o.Name == "yardr-assembly" }); i < 0 ||
		r.Plan.Objects[i].Action != "create" || !slices.Equal(r.Plan.Objects[i].Env, []string{"YARDR_LAND=squash"}) {
		t.Fatalf("the starter reading's assembly = %+v, want a create with YARDR_LAND=squash", r.Plan.Objects)
	}

	// The plan an approval compares whole holds nothing of the label the
	// pack was loaded under: the same pack embedded by another build plans
	// the same objects, so a build that moved alone moves none of them.
	sub, err := fs.Sub(packs.FS, "starter")
	if err != nil {
		t.Fatal(err)
	}
	p, err := pack.Load(sub, packs.Embedded+" in yardr another-build")
	if err != nil {
		t.Fatal(err)
	}
	plan, err := pack.Build(ctx, st, p, pack.Options{Depot: "yardr", Home: home})
	if err != nil {
		t.Fatal(err)
	}
	other := askPlanOf(sub, plan, pack.Answers{}, nil, nil, nil)
	if len(other.Objects) != len(r.Plan.Objects) {
		t.Fatalf("under another build's label the plan has %d objects, not %d", len(other.Objects), len(r.Plan.Objects))
	}
	for i, o := range r.Plan.Objects {
		if !reflect.DeepEqual(o, other.Objects[i]) {
			t.Fatalf("under another build's label the plan's object %s %s reads otherwise:\n%+v\nnot\n%+v", o.Kind, o.Name, other.Objects[i], o)
		}
	}
	if !reflect.DeepEqual(other, r.Plan) {
		t.Fatalf("under another build's label the plan reads otherwise beyond its objects:\n%+v\nnot\n%+v", other, r.Plan)
	}

	// Named to a depot that does not hold the pack, the reading builds
	// its plan against that depot: a first install can be read at all.
	if err := st.PutDepot(ctx, store.Depot{Name: "web", Path: t.TempDir()}, "mckean"); err != nil {
		t.Fatal(err)
	}
	first, err := readEmbeddedPack(ctx, "starter", "web", store.Mappings{}, st, home)
	if err != nil {
		t.Fatal(err)
	}
	if first.Depot != "web" || first.Plan == nil || len(first.Plan.Objects) == 0 {
		t.Fatalf("the first-install reading = depot %q, plan %+v", first.Depot, first.Plan)
	}
	if i := slices.IndexFunc(first.Plan.Objects, func(o store.AskPlanObject) bool { return o.Kind == "group" && o.Name == "web-builders" }); i < 0 ||
		first.Plan.Objects[i].Action != "create" {
		t.Fatalf("the first-install reading's builders = %+v, want a create in depot web", first.Plan.Objects)
	}
	subIndex := slices.IndexFunc(first.Plan.Objects, func(o store.AskPlanObject) bool {
		return o.Kind == "subscription" && (o.Action == "create" || o.Action == "change")
	})
	if subIndex < 0 {
		t.Fatal("the first-install reading has no subscription to hold")
	}
	subObject := first.Plan.Objects[subIndex]
	var subTarget struct {
		Crew   string              `json:"crew"`
		Add    *store.Subscription `json:"add"`
		Remove *store.Subscription `json:"remove"`
	}
	if err := json.Unmarshal([]byte(first.Targets["subscription\x00"+subObject.Name]), &subTarget); err != nil ||
		subTarget.Crew == "" || subTarget.Add == nil {
		t.Fatalf("the first-install reading's subscription target = %+v, %v", subTarget, err)
	}

	// Installed roles/scripts and stage files are both present on a fresh plan.
	var roles, stages int
	for _, o := range first.Plan.Objects {
		if o.Kind != "file" || (o.Action != "create" && o.Action != "change") {
			continue
		}
		switch {
		case strings.HasPrefix(o.Name, "roles/"), strings.HasPrefix(o.Name, "scripts/"):
			roles++
		case strings.HasPrefix(o.Name, "flows/"):
			stages++
		}
	}
	if roles == 0 || stages == 0 {
		t.Fatalf("the reading holds %d roles or scripts and %d stage files, want both", roles, stages)
	}

	// The mappings answer the asks they name: a group the yard has takes
	// the pack's builders, and a bind answers the reviewers' agent.
	if err := st.PutGroup(ctx, store.Group{Name: "takers", Runner: "herdr", Config: map[string]any{"kind": "claude"}}, "mckean"); err != nil {
		t.Fatal(err)
	}
	mapped, err := readEmbeddedPack(ctx, "starter", "web", store.Mappings{
		Groups: map[string]string{"builders": "takers"},
		Binds:  []string{"reviewers=claude:opus"},
	}, st, home)
	if err != nil {
		t.Fatal(err)
	}
	if mapped.Depot != "web" || mapped.Mappings.Groups["builders"] != "takers" {
		t.Fatalf("the mapped reading = depot %q, mappings %+v", mapped.Depot, mapped.Mappings)
	}
	if i := slices.IndexFunc(mapped.Plan.Objects, func(o store.AskPlanObject) bool { return o.Kind == "group" && o.Name == "takers" }); i < 0 ||
		mapped.Plan.Objects[i].Action != "takes" {
		t.Fatalf("the mapped reading's builders = %+v, want takers to take them", mapped.Plan.Objects)
	}
	for _, answered := range []string{"group.web-reviewers.kind", "group.web-reviewers.model", "group.web-reviewers.args"} {
		for _, missing := range mapped.Plan.Missing {
			if strings.HasPrefix(missing, answered+":") {
				t.Errorf("the bind left %q still asking:\n%s", answered, strings.Join(mapped.Plan.Missing, "\n"))
			}
		}
	}
	// What no mapping names still asks: the crew member the pack wants.
	foundCrewAsk := false
	for _, missing := range mapped.Plan.Missing {
		if strings.HasPrefix(missing, "crew.yardmaster.") {
			foundCrewAsk = true
		}
	}
	if !foundCrewAsk {
		t.Errorf("the mapped reading asks nothing of the crew:\n%s", strings.Join(mapped.Plan.Missing, "\n"))
	}

	// Held by two depots, a pack named with none has no one to choose: the
	// refusal names both and says the ask names which, and an ask that does
	// reads as a re-apply to it.
	if _, err := st.RecordPack(ctx, store.PackImport{Pack: "starter", Depot: "web", Source: "embedded in yardr test"}, false, "mckean"); err != nil {
		t.Fatal(err)
	}
	if _, err = readEmbeddedPack(ctx, "starter", "", store.Mappings{}, st, home); err == nil ||
		!strings.Contains(err.Error(), "depots web, yardr") ||
		!strings.Contains(err.Error(), `the run ask line apply starter --depot <depot>`) ||
		strings.Contains(err.Error(), "to name in a terminal") {
		t.Fatalf("a pack held by two depots, named with none = %v", err)
	}
	again, err := readEmbeddedPack(ctx, "starter", "web", store.Mappings{}, st, home)
	if err != nil || again.Depot != "web" || again.Plan == nil {
		t.Fatalf("a pack held by two depots, named to one = %+v, %v", again, err)
	}
	askPlanCarriesReplacedWhole(t)
}

// askPlanFrom emits a replaced differing file as Action "change" with both
// hashes, both full texts and their diff, leaves non-replaced differing
// objects as Action "differs" with their changes and no text, and records a
// non-text replaced file in NonText.
func askPlanCarriesReplacedWhole(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	installed := func(name, text string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	read := func(rel string) ([]byte, error) { return []byte("pack " + rel + "\n"), nil }
	plan := &pack.Plan{Objects: []pack.Object{
		{Kind: "file", Name: "roles/a.md", Action: pack.Differs, Changes: []pack.Diff{{Field: "content", Old: "a", New: "b"}}, File: &pack.FileOp{To: installed("a.md", "by hand\n"), SHA256: "packsum"}},
		{Kind: "file", Name: "roles/b.md", Action: pack.Differs, Changes: []pack.Diff{{Field: "content", Old: "a", New: "b"}}, File: &pack.FileOp{To: installed("b.md", "by hand\n"), SHA256: "packsum"}},
		{Kind: "file", Name: "roles/bin", Action: pack.Differs, Changes: []pack.Diff{{Field: "content", Old: "a", New: "b"}}, File: &pack.FileOp{To: installed("bin", "\xff\xfe"), SHA256: "packsum"}},
		{Kind: "file", Name: "roles/c.md", Action: pack.Unchanged, File: &pack.FileOp{To: installed("c.md", "pack roles/c.md\n"), SHA256: "packsum"}},
		{Kind: "flow", Name: "starter.default", Action: pack.Differs, Changes: []pack.Diff{{Field: "stages", Old: "a", New: "b"}}},
	}}
	got := askPlanFrom(read, plan, pack.Answers{}, nil, nil, []string{"roles/a.md", "roles/bin", "roles/c.md"})
	byName := map[string]store.AskPlanObject{}
	for _, o := range got.Objects {
		byName[o.Kind+"/"+o.Name] = o
	}
	sum := sha256.Sum256([]byte("by hand\n"))
	if a := byName["file/roles/a.md"]; a.Action != "change" || a.FileNewSHA != "packsum" || a.FileOldSHA != hex.EncodeToString(sum[:]) ||
		a.OldText == nil || *a.OldText != "by hand\n" || a.Text != "pack roles/a.md\n" || !strings.Contains(a.Diff, "-by hand") || !strings.Contains(a.Diff, "+pack roles/a.md") {
		t.Errorf("the replaced file = %+v, want change with both texts and diff", a)
	}
	if b := byName["file/roles/b.md"]; b.Action != "differs" || len(b.Changes) != 1 || b.FileNewSHA != "" || b.FileOldSHA != "" || b.Text != "" || b.Diff != "" {
		t.Errorf("the non-replaced differing file = %+v, want differs with changes and no text", b)
	}
	if c := byName["file/roles/c.md"]; c.Action != "unchanged" || c.FileNewSHA != "" || c.Text != "" {
		t.Errorf("the unchanged file = %+v, want unchanged and no text", c)
	}
	if !slices.Equal(got.NonText, []string{"roles/bin"}) {
		t.Errorf("non-text = %q, want the replaced file whose copy is not text", got.NonText)
	}
	if f := byName["flow/starter.default"]; f.Action != "differs" || len(f.Changes) != 1 {
		t.Errorf("the differing flow = %+v, want differs with changes", f)
	}
}

// The real telegram pack, read by the server and carded by the store:
// the card shows the credential in its path and each command file's
// hash whole, and the approval records it to be carried out.
func TestPackApplyTelegramCard(t *testing.T) {
	ctx := context.Background()
	st := packReaderYard(t)
	st.SetPackReader(packReaderFor(t.TempDir()))
	if err := st.SetSetting(ctx, store.OperatorSetting, "mckean", "mckean"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.PutCrew(ctx, store.CrewMember{Name: "yardmaster", Runner: "herdr", Dir: t.TempDir()}, "mckean"); err != nil {
		t.Fatal(err)
	}
	b, err := st.CreateBead(ctx, store.NewBead{Title: "the work"}, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	var telegramSeq uint64
	for _, name := range []string{"linear", "github", "pushover", "telegram"} {
		seq, err := st.AddAsk(ctx, b.ID, store.Ask{Question: "Add the " + name + " source?", To: "mckean",
			Context: []string{"the yard has no source that tells a user outside the yard"},
			Run:     &store.AskRun{Argv: []string{"pack apply " + name}}}, "yardmaster")
		if err != nil {
			t.Fatalf("ask for embedded source pack %s: %v", name, err)
		}
		if name == "telegram" {
			telegramSeq = seq
		}
	}
	notes, err := st.Notes(ctx, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	var joined string
	var telegramRun *store.AskRun
	for _, r := range store.ResolveAsks(notes, notes[0].At) {
		if r.Note.Seq == telegramSeq && r.Ask.Run != nil {
			joined = strings.Join(r.Ask.Run.Does, "\n")
			telegramRun = r.Ask.Run
		}
	}
	if telegramRun == nil || telegramRun.Pack.Digest != "" || telegramRun.Seen["pack telegram digest"] != "" {
		t.Fatalf("the source pack's ask card gained a digest: %+v", telegramRun)
	}
	for _, want := range []string{
		"connector telegram (embedded in yardr ",
		"), into the yard: it adds 1 source and copies 2 command files (6 commands)",
		"POST /bot{credential}/sendMessage",
		"TELEGRAM_BOT_TOKEN",
		"in the request path",
		"command file telegram/thread:",
		"[telegram/thread, tell] (notify.image, handed the credential)",
		"command file telegram/normalize:",
		"still owed after it: the credential, by a secret ask for telegram",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("the telegram card lacks %q:\n%s", want, joined)
		}
	}
	done, err := st.ApproveAsk(ctx, b.ID, telegramSeq, "mckean", true, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if done.Result != "approved, to be carried out" {
		t.Fatalf("the approval recorded %q", done.Result)
	}
	if _, err := st.GetSource(ctx, "telegram"); err == nil {
		t.Fatalf("a pack approval applied the pack in its write")
	}
}

// Each google pack applies by one card: mail, drive, drive-shared, docs
// with slides, calendar and sheets each fit the card's line limit, where
// the one google pack's 75 lines did not. The count per pack is pinned,
// so a declaration that grows past the limit fails here and not at a
// person's card.
func TestPackApplyGoogleCardsFit(t *testing.T) {
	ctx := context.Background()
	st := packReaderYard(t)
	st.SetPackReader(packReaderFor(t.TempDir()))
	if err := st.SetSetting(ctx, store.OperatorSetting, "mckean", "mckean"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.PutCrew(ctx, store.CrewMember{Name: "yardmaster", Runner: "herdr", Dir: t.TempDir()}, "mckean"); err != nil {
		t.Fatal(err)
	}
	b, err := st.CreateBead(ctx, store.NewBead{Title: "the work"}, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		pack    string
		sources []string
		lines   int
	}{
		{"google-mail", []string{"google-mail"}, 23},
		{"google-drive", []string{"google-drive"}, 36},
		{"google-drive-shared", []string{"google-drive-shared"}, 14},
		{"google-docs", []string{"google-docs", "google-slides"}, 33},
		{"google-calendar", []string{"google-calendar"}, 16},
		{"google-sheets", []string{"google-sheets"}, 14},
	} {
		t.Run(tc.pack, func(t *testing.T) {
			seq, err := st.AddAsk(ctx, b.ID, store.Ask{Question: "Add the " + tc.pack + " sources?", To: "mckean",
				Context: []string{"the yard has no source for this part of Google"},
				Run:     &store.AskRun{Argv: []string{"pack apply " + tc.pack}}}, "yardmaster")
			if err != nil {
				t.Fatalf("ask for embedded source pack %s: %v", tc.pack, err)
			}
			notes, err := st.Notes(ctx, b.ID)
			if err != nil {
				t.Fatal(err)
			}
			var does []string
			for _, r := range store.ResolveAsks(notes, notes[0].At) {
				if r.Note.Seq == seq && r.Ask.Run != nil {
					does = r.Ask.Run.Does
				}
			}
			if len(does) == 0 {
				t.Fatalf("the %s card holds no lines", tc.pack)
			}
			if len(does) > store.MaxRunSourceCardLines {
				t.Fatalf("the %s card runs to %d lines, over the %d a card holds", tc.pack, len(does), store.MaxRunSourceCardLines)
			}
			if len(does) != tc.lines {
				t.Errorf("the %s card runs to %d lines, want the pinned %d", tc.pack, len(does), tc.lines)
			}
			joined := strings.Join(does, "\n")
			for _, name := range tc.sources {
				if !strings.Contains(joined, "source "+name) {
					t.Errorf("the %s card names no source %s:\n%s", tc.pack, name, joined)
				}
			}
		})
	}
}

// googleDocsPreBuildDecl is the google-docs declaration as ee8a23ae
// carried it: write with its static body, before the build key, and no
// replace call. A yard that applied the pack then re-applies today's
// pack against this declaration.
const googleDocsPreBuildDecl = `# Google Docs as a declared source: a document read, and appended to at
# the end with a style for the paragraph. One source per host, so Docs
# is its own; the empty file it fills is made by the drive source's doc
# call. No other batchUpdate request is declared.
#
# Checked against the discovery document
# (https://www.googleapis.com/discovery/v1/apis/docs/v1/rest) on 16
# October 2026: documents.get answers the document with title and body;
# documents.batchUpdate takes {requests} and answers {documentId,
# replies}. InsertText takes endOfSegmentLocation, which appends at the
# end of the body with no index; UpdateParagraphStyle takes a range, a
# paragraphStyle with namedStyleType (NORMAL_TEXT, TITLE, HEADING_1
# through HEADING_6) and fields, and styles the paragraphs the range
# overlaps.
#
# The credential mints like google-mail's: GOOGLE_ACCOUNT names the
# account (an address, no secret) and the operator sets mint_command to
# contrib/google-mint, which no pack brings. Docs takes no idempotency
# key, so the file names none: a write tried again after a lost answer
# is appended twice.
name: google-docs
about: Google Docs read and appended to, with a style for the paragraph.
base: https://docs.googleapis.com
credential:
  env: GOOGLE_TOKEN
  header: "Authorization: Bearer {credential}"
  mint: [GOOGLE_ACCOUNT]
calls:
  doc:
    kind: read
    about: Read one document, title and text
    params:
      docId: { type: string, pattern: "^[A-Za-z0-9_-]+$", max: 200, log: true }
    request:
      method: GET
      path: /v1/documents/{docId}
    answer: { select: [title, body], max: 262144 }   # the text is in body's paragraphs
  write:
    kind: update
    about: Append text at the end, styling a paragraph
    params:
      docId: { type: string, pattern: "^[A-Za-z0-9_-]+$", max: 200, log: true }
      # Free text: its value is in no event. Appended at the end of the
      # body; to start a new paragraph, begin it with a blank line.
      text: { type: string, max: 50000 }
      style: { type: enum, values: [NORMAL_TEXT, TITLE, HEADING_1, HEADING_2] }   # NORMAL_TEXT writes plain
      # The range the style applies to, from a doc read: the paragraphs
      # it overlaps are styled. Text appended to the last paragraph read
      # at endIndex E styles with start=E-1, end=E; a new paragraph begun
      # with a blank line starts at E, so start=E, end=E+1.
      start: { type: int }
      end: { type: int }
    request:
      method: POST
      path: /v1/documents/{docId}:batchUpdate
      body:
        requests:
          - insertText: { endOfSegmentLocation: {}, text: "{text}" }
          - updateParagraphStyle: { range: { startIndex: "{start}", endIndex: "{end}" }, paragraphStyle: { namedStyleType: "{style}" }, fields: "namedStyleType" }
    answer: { select: [documentId, replies] }
`

// A yard that applied google-docs before the build key re-applies
// today's pack on one card: the changed declaration cards its calls
// change and each build file's change beside the unchanged slides,
// inside the card's line limit. The count is pinned, as the
// first-install counts are above, so a declaration that grows past the
// limit fails here and not at a person's card.
func TestPackApplyGoogleDocsChangeCardFits(t *testing.T) {
	ctx := context.Background()
	st := packReaderYard(t)
	home := t.TempDir()
	st.SetPackReader(packReaderFor(home))
	if err := st.SetSetting(ctx, store.OperatorSetting, "mckean", "mckean"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.PutCrew(ctx, store.CrewMember{Name: "yardmaster", Runner: "herdr", Dir: t.TempDir()}, "mckean"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.PutSource(ctx, "google-docs.yaml", googleDocsPreBuildDecl, "mckean"); err != nil {
		t.Fatal(err)
	}
	reading, err := readEmbeddedPack(ctx, "google-docs", "", store.Mappings{}, st, home)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range reading.Sources {
		if s.Name == "google-slides" {
			if _, err := st.PutSource(ctx, "google-slides.yaml", s.Text, "mckean"); err != nil {
				t.Fatal(err)
			}
		}
	}
	b, err := st.CreateBead(ctx, store.NewBead{Title: "the work"}, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	seq, err := st.AddAsk(ctx, b.ID, store.Ask{Question: "Apply the google-docs update?", To: "mckean",
		Context: []string{"the yard's google-docs predates the build key"},
		Run:     &store.AskRun{Argv: []string{"pack apply google-docs"}}}, "yardmaster")
	if err != nil {
		t.Fatalf("ask for the google-docs re-apply: %v", err)
	}
	notes, err := st.Notes(ctx, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	var does []string
	for _, r := range store.ResolveAsks(notes, notes[0].At) {
		if r.Note.Seq == seq && r.Ask.Run != nil {
			does = r.Ask.Run.Does
		}
	}
	if len(does) == 0 {
		t.Fatalf("the google-docs change card holds no lines")
	}
	if len(does) > store.MaxRunSourceCardLines {
		t.Fatalf("the google-docs change card runs to %d lines, over the %d a card holds", len(does), store.MaxRunSourceCardLines)
	}
	// 37 of the 40 a card holds: the credential line of the change says the
	// mint command the pack now brings (yardr-66qd), each of the six build
	// files' changes has its line, the install file of the pack's needs
	// (yardr-199c) has its, and what a source lacks is one line and not
	// nine (sourceDoesChanged), which leaves room for the pack's next calls.
	if len(does) != 37 {
		t.Errorf("the google-docs change card runs to %d lines, want the pinned 37", len(does))
	}
	joined := strings.Join(does, "\n")
	for _, want := range []string{
		"replaces 2 sources",
		"it would replace the source google-docs the yard has under that name.",
		"source google-docs calls: ",
		"call replace (update)",
		"command file google-docs/build-write: [google-docs/build-write] (call.write.build, handed the credential): sha256 (none) -> sha256 ",
		"command file google-docs/build-replace: [google-docs/build-replace] (call.replace.build, handed the credential): sha256 (none) -> sha256 ",
		"source google-slides",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("the google-docs change card lacks %q:\n%s", want, joined)
		}
	}
}
