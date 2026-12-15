package packs_test

import (
	"io/fs"
	"reflect"
	"slices"
	"strings"
	"testing"

	"yardr.dev/yardr/internal/pack"
	"yardr.dev/yardr/internal/source"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/packs"
)

// Each google pack suggests three grants: read for the reads, a middle
// preset for the reads and some updates, and everything for all the pack
// lists. The test holds each preset's calls to the declaration's: read
// grants read and each call that answers with a file, which a read grant
// does not cover and which is granted by its name; everything grants
// those and every update call the declaration names but what
// everythingExcludes reserves for a single grant; and the middle preset
// stands between the two.
func TestGooglePresetsMatchDeclarations(t *testing.T) {
	middle := map[string]string{
		"google-mail":     "drafts",
		"google-calendar": "create",
		"google-docs":     "append",
		"google-drive":    "make",
		"google-sheets":   "append",
	}
	middleExcludes := map[string][]string{
		"google-drive": {"copy", "rename", "move"},
	}
	// everythingExcludes names update calls no preset grants:
	// google-docs' edit, which the operator grants singly, by its name
	// (TestGoogleDocsEditInNoPreset pins that no preset names it).
	everythingExcludes := map[string][]string{
		"google-docs": {"edit"},
	}
	for _, name := range []string{"google-mail", "google-calendar", "google-docs", "google-drive", "google-sheets"} {
		t.Run(name, func(t *testing.T) {
			sub, err := fs.Sub(packs.FS, name)
			if err != nil {
				t.Fatal(err)
			}
			p, err := pack.Load(sub, packs.Embedded)
			if err != nil {
				t.Fatal(err)
			}
			// The file order is the ladder: pack show numbers them as
			// they stand.
			var names []string
			byName := map[string]pack.Preset{}
			for _, pr := range p.Presets {
				names = append(names, pr.Name)
				byName[pr.Name] = pr
				if pr.About == "" || strings.Contains(pr.About, "\n") {
					t.Errorf("preset %s: about %q, want one line saying what it grants", pr.Name, pr.About)
				}
			}
			if want := []string{"read", middle[name], "everything"}; !reflect.DeepEqual(names, want) {
				t.Fatalf("presets = %v, want %v", names, want)
			}
			decls := map[string]*source.Declaration{}
			for _, d := range p.Declared {
				decls[d.Name] = d.Declaration
			}
			words := func(pr pack.Preset, source string) []string {
				for _, g := range pr.Grants {
					if g.Source == source {
						return g.Calls
					}
				}
				return nil
			}
			if name == "google-docs" {
				for _, pr := range p.Presets {
					for _, g := range pr.Grants {
						if g.Source == "google-docs" && slices.Contains(g.Calls, "edit") {
							t.Errorf("preset %s grants edit of google-docs, want edit in no preset", pr.Name)
						}
					}
				}
				if want := "Read and append to documents and decks, replace document text in place, place a picture in a document, and lay a table out and style text in one"; byName["everything"].About != want {
					t.Errorf("preset everything says %q, want %q", byName["everything"].About, want)
				}
				if got, want := words(byName["everything"], "google-docs"), []string{"read", "write", "replace", "image", "table", "style"}; !reflect.DeepEqual(got, want) {
					t.Errorf("preset everything grants %v of google-docs, want the six it had", got)
				}
			}
			var between, narrower bool
			for _, d := range p.Declared {
				var updates []string
				reads := []string{store.GrantRead}
				for _, c := range d.Declaration.Calls {
					switch {
					case c.Kind == source.Update:
						updates = append(updates, c.Name)
					case c.Answer.File:
						reads = append(reads, c.Name)
					}
				}
				for _, excluded := range everythingExcludes[d.Name] {
					if !slices.Contains(updates, excluded) {
						t.Errorf("%s excludes %s from everything, which is no update call it declares", d.Name, excluded)
					}
				}
				if got := words(byName["read"], d.Name); !reflect.DeepEqual(got, reads) {
					t.Errorf("preset read of %s grants %v, want %v alone", d.Name, got, reads)
				}
				want := slices.Clone(reads)
				for _, u := range updates {
					if !slices.Contains(everythingExcludes[d.Name], u) {
						want = append(want, u)
					}
				}
				all := words(byName["everything"], d.Name)
				if !reflect.DeepEqual(all, want) {
					t.Errorf("preset everything of %s grants %v, want %v: every update call the declaration names but what no preset grants", d.Name, all, want)
				}
				mid := words(byName[middle[name]], d.Name)
				if mid == nil {
					t.Errorf("preset %s grants nothing of %s", middle[name], d.Name)
					continue
				}
				for _, excluded := range middleExcludes[name] {
					if slices.Contains(mid, excluded) {
						t.Errorf("preset %s of %s grants %s, which is reserved for everything", middle[name], d.Name, excluded)
					}
				}
				for _, r := range reads {
					if !slices.Contains(mid, r) {
						t.Errorf("preset %s of %s grants %v, without %s", middle[name], d.Name, mid, r)
					}
				}
				for _, w := range mid {
					switch {
					case slices.Contains(reads, w):
					case slices.Contains(all, w):
						between = true
					default:
						t.Errorf("preset %s of %s grants %s, which everything does not", middle[name], d.Name, w)
					}
				}
				for _, w := range all {
					if !slices.Contains(mid, w) {
						narrower = true
					}
				}
			}
			if !between {
				t.Errorf("preset %s grants no update call: it is read again", middle[name])
			}
			if !narrower {
				t.Errorf("preset %s grants all everything grants: it is everything again", middle[name])
			}
		})
	}
}
