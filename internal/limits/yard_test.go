package limits

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/internal/agents"
	"yardr.dev/yardr/internal/store"
)

// readerYard is a yard whose source quokka answers for kimi and whose source
// credits answers for itself, by one stand-in that appends its first
// argument and the CLAUDE_CONFIG_DIR its env carries to the asked file
// each time it runs. Group g0 burns kimi, and group night burns claude
// under the login its env_file names.
func readerYard(t *testing.T) (st *store.Store, asked string) {
	t.Helper()
	ctx := context.Background()
	home := t.TempDir()
	st, err := store.Open(filepath.Join(home, "yard.db"), agents.Catalogue())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close(context.Background()) })
	dir := t.TempDir()
	asked = filepath.Join(dir, "asked")
	program := standIn(t, "echo \"$1 ${CLAUDE_CONFIG_DIR:-}\" >>"+asked+"\n"+
		`echo '{"provider":"Kimi","windows":[{"label":"5h","used_percent":24}]}'`)
	for name, limits := range map[string]string{
		"quokka":  "  command: [" + program + ", \"{provider}\", --json]\n  kinds: { kimi: moonshot }\n",
		"credits": "  command: [" + program + ", credits]\n",
	} {
		if _, err := st.PutSource(ctx, name+".yaml", "name: "+name+"\nlimits:\n"+limits, "me"); err != nil {
			t.Fatal(err)
		}
	}
	env := filepath.Join(dir, "night.env")
	if err := os.WriteFile(env, []byte("CLAUDE_CONFIG_DIR=night\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, g := range []store.Group{
		{Name: "g0", Runner: "herdr", Config: map[string]any{"kind": "kimi"}},
		{Name: "night", Runner: "herdr", Config: map[string]any{"kind": "claude", "env_file": env}},
	} {
		if err := st.PutGroup(ctx, g, "me"); err != nil {
			t.Fatal(err)
		}
	}
	return st, asked
}

// runs are the stand-in's runs, one "<argument> <login>" each.
func runs(t *testing.T, asked string) []string {
	t.Helper()
	b, err := os.ReadFile(asked)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var out []string
	for l := range strings.Lines(string(b)) {
		out = append(out, strings.TrimSpace(l))
	}
	return out
}

// held are the keys rd holds an entry for, providers then sources, sorted.
func held(rd *Reader) (providers, sources []string) {
	rd.mu.Lock()
	defer rd.mu.Unlock()
	for k := range rd.providers {
		providers = append(providers, k)
	}
	for k := range rd.sources {
		sources = append(sources, k)
	}
	slices.Sort(providers)
	slices.Sort(sources)
	return providers, sources
}

// A kind no source lists and no source of its name answers is said at once,
// with or without a group, and holds no entry: however many such names a
// caller sends, the reader keeps none of them and runs nothing.
func TestReaderHoldsNoNameNothingAnswers(t *testing.T) {
	t.Parallel()
	st, asked := readerYard(t)
	ctx := context.Background()
	rd := NewReader()
	for i := range 50 {
		kind := "nobody" + string(rune('a'+i%26)) + strings.Repeat("x", i)
		for _, group := range []string{"", "night"} {
			out, err := rd.Read(ctx, st, st.HomeDir(), kind, group)
			if err != nil {
				t.Fatal(err)
			}
			want := ProviderLimits{Kind: kind, Group: group, Unknown: (&NoSource{Kind: kind}).Error()}
			if len(out.Limits) != 1 || len(out.Sources) != 0 || !reflect.DeepEqual(out.Limits[0], want) {
				t.Fatalf("Read %q under %q is %+v, want %+v", kind, group, out, want)
			}
		}
	}
	if p, s := held(rd); len(p) != 0 || len(s) != 0 {
		t.Errorf("the reader holds providers %q and sources %q, want nothing for names nothing answers", p, s)
	}
	if got := runs(t, asked); len(got) != 0 {
		t.Errorf("ran %q, want nothing", got)
	}
}

// A new target drops the entries whose answer no longer stands, so the
// reader holds only what was asked within Every; an answer that still
// stands is kept.
func TestReaderDropsWhatNoLongerStands(t *testing.T) {
	t.Parallel()
	st, _ := readerYard(t)
	ctx := context.Background()
	read := func(rd *Reader, kind, group string) {
		t.Helper()
		if _, err := rd.Read(ctx, st, st.HomeDir(), kind, group); err != nil {
			t.Fatal(err)
		}
	}

	standing := NewReader()
	read(standing, "kimi", "")
	read(standing, "kimi", "night")
	if p, _ := held(standing); !reflect.DeepEqual(p, []string{"kimi\x00", "kimi\x00night"}) {
		t.Errorf("within the minute the reader holds %q, want both reads", p)
	}

	gone := NewReader()
	gone.Every = time.Nanosecond
	read(gone, "kimi", "")
	read(gone, "credits", "")
	read(gone, "kimi", "night")
	if p, s := held(gone); !reflect.DeepEqual(p, []string{"kimi\x00night"}) || len(s) != 0 {
		t.Errorf("past Every the reader holds providers %q and sources %q, want the last read alone", p, s)
	}
}

// A source that answers for itself stands under one key for the whole read
// and a read naming it: the snapshot and then the source within the minute
// is one run of its command. Under a group's login it is another target.
func TestReaderAsksASourceOnceForTheSnapshotAndItsName(t *testing.T) {
	t.Parallel()
	st, asked := readerYard(t)
	ctx := context.Background()
	rd := NewReader()
	all, err := rd.Read(ctx, st, st.HomeDir(), "", "")
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(all.Sources, func(s SourceLimits) bool { return s.Source == "credits" })
	if i < 0 || all.Sources[i].Limits == nil {
		t.Fatalf("the snapshot's sources are %+v, want credits answered", all.Sources)
	}
	named, err := rd.Read(ctx, st, st.HomeDir(), "credits", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(named.Sources) != 1 || !reflect.DeepEqual(named.Sources[0], all.Sources[i]) {
		t.Errorf("the named read is %+v, want the snapshot's answer %+v", named.Sources, all.Sources[i])
	}
	if got := runs(t, asked); !reflect.DeepEqual(got, []string{"moonshot", "credits"}) {
		t.Errorf("ran %q, want credits run once for both reads", got)
	}
	night, err := rd.Read(ctx, st, st.HomeDir(), "credits", "night")
	if err != nil {
		t.Fatal(err)
	}
	if len(night.Sources) != 1 || night.Sources[0].Group != "night" {
		t.Errorf("credits under night is %+v", night.Sources)
	}
	if got := runs(t, asked); !reflect.DeepEqual(got, []string{"moonshot", "credits", "credits night"}) {
		t.Errorf("ran %q, want one more run, under night's login", got)
	}
}
