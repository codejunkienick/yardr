package cli

import (
	"context"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"

	"yardr.dev/yardr/internal/config"
	"yardr.dev/yardr/internal/pack"
	"yardr.dev/yardr/internal/source"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/version"
	"yardr.dev/yardr/packs"
)

// sourcesPart is what doctor says of the yard's declared sources: which it
// has, and what keeps a call of one from being made or answered: the file
// its credential is read from is missing, open to others or does not set
// the name; the service refused the credential at the last call; nobody is
// granted a call. It also proposes aiquokka's source, as the command that
// adds it, where aiquokka is on PATH and no source of that name is
// declared. It makes no call unless try: then the check call of each
// source that names one, as yardr source check makes it, with the
// credential read into this process and nothing of it written anywhere.
func sourcesPart(ctx context.Context, cfg *config.Config, st store.API, try bool) (optionalPart, error) {
	yardr := yardrAt(cfg.Home)
	part := optionalPart{Key: "sources", Title: "sources",
		Detail: fmt.Sprintf("no service outside the yard is declared, so no agent calls one through the yard; %s source add <file> (%s source --help, docs/integrations.md)", yardr, yardr)}
	srcs, err := st.Sources(ctx)
	if err != nil {
		return part, err
	}
	part.Notes = append(part.Notes, aiquokkaOffer(yardr, srcs)...)
	if len(srcs) == 0 {
		part.Notes = append(part.Notes, missingLineNeedNotes(ctx, st, srcs, yardr)...)
		return part, nil
	}
	grants, err := st.SourceGrants(ctx, "")
	if err != nil {
		return part, err
	}
	users, err := st.Users(ctx)
	if err != nil {
		return part, err
	}
	last, err := st.LastSourceAnswers(ctx)
	if err != nil {
		return part, err
	}
	var names []string
	for _, src := range srcs {
		d, err := src.Declaration()
		if err != nil {
			names = append(names, src.Name)
			part.Notes = append(part.Notes, fmt.Sprintf("source %s: its file is not read by this yardr (%s source show %s)", src.Name, yardr, src.Name))
			continue
		}
		names = append(names, fmt.Sprintf("%s (%s)", d.Name, plural(len(d.Calls), "call")))
		// A source that only says limits has no call anybody makes.
		if len(d.Calls) == 0 {
			continue
		}
		// The check call goes to the source's chosen base, as a call does.
		d = src.Resolved(d)
		granted := slices.ContainsFunc(grants, func(g store.SourceGrant) bool { return g.Source == d.Name })
		told := slices.ContainsFunc(users, func(u store.User) bool { return u.Notify == d.Name })
		// Looked at, not run: a mint is made only for a call below.
		sel, credErr := d.SelectCredential(src.EnvFile, source.Read, store.ReadEnvFileEntries)
		if credErr == nil && sel.Inputs != nil && len(src.Mint) == 0 {
			credErr = &source.NoMintCommand{Source: d.Name}
		}
		// A credential set up is still not sent to a host it was not given
		// for, so no call of it is made and its check call is not tried.
		held := ""
		if credErr == nil {
			held = src.CredentialHeld(d)
		}
		// A file nobody needs is not a note: with no grant or
		// notification the server makes no call of the source, and a
		// crew member holds the key its commands run with. Only its
		// check call wants the source's own file then.
		holder, _ := pack.KeyHolder(ctx, st, d)
		quiet := credErr != nil && src.EnvFile == "" && !granted && !told && holder != ""
		if credErr != nil || held != "" {
			if !quiet {
				why := held
				if credErr != nil {
					why = credErr.Error()
				}
				// The error names the commands, as they are typed for the default home.
				note := fmt.Sprintf("source %s: no call of it can be made: %s", d.Name, why)
				for _, c := range []string{"source key", "source set", "bead ask"} {
					note = strings.ReplaceAll(note, "yardr "+c, yardr+" "+c)
				}
				part.Notes = append(part.Notes, note)
			}
		} else if d.Credential != nil && d.Credential.UpdateEnv != "" && sel.Inputs == nil {
			// A read call can still be made; only its updates lack one.
			// A mint covers every kind, so this is static alone.
			if _, err := d.SelectCredential(src.EnvFile, source.Update, store.ReadEnvFileEntries); err != nil {
				part.Notes = append(part.Notes, fmt.Sprintf("source %s: an update call of it cannot be made: %v", d.Name, err))
			}
		}
		tried := false
		switch {
		case !try:
		case credErr != nil:
			part.Notes = append(part.Notes, fmt.Sprintf("not tried: source %s has no credential to make its check call with", d.Name))
		case held != "":
			part.Notes = append(part.Notes, fmt.Sprintf("not tried: source %s holds its credential back from the host its calls go to now", d.Name))
		case d.Check == "":
			part.Notes = append(part.Notes, fmt.Sprintf("not tried: the file of source %s names no check call (check: <a read call without parameters>)", d.Name))
		default:
			call, _ := d.Call(d.Check)
			cred, _, err := d.ReadCredential(ctx, src.EnvFile, src.Mint, source.Read, store.ReadEnvFileEntries)
			if err != nil {
				part.Notes = append(part.Notes, fmt.Sprintf("tried: source %s: its check call %s (%s) was not made: %v", d.Name, d.Check, call.Line(), err))
				break
			}
			// A check call that names run is run from the copy of its program
			// under the yard's home, the one place the file's commands stand.
			res, err := source.DoCheck(ctx, d, cred, cfg.Home, store.ReadSecretFile)
			switch {
			case err != nil:
				part.Notes = append(part.Notes, fmt.Sprintf("tried: source %s: its check call %s (%s) got no answer: %v", d.Name, d.Check, call.Line(), err))
			case !res.OK():
				part.Notes = append(part.Notes, fmt.Sprintf("tried: source %s: its check call %s (%s) was answered %d%s", d.Name, d.Check, call.Line(), res.Status, source.StatusHint(res.Status, d)))
			default:
				tried = true
				part.Notes = append(part.Notes, fmt.Sprintf("tried: source %s: its check call %s (%s) was answered %d in %dms", d.Name, d.Check, call.Line(), res.Status, res.Took.Milliseconds()))
			}
		}
		// A check call answered just now says more than a call made before it.
		if e, ok := last[d.Name]; ok && !tried && credErr == nil {
			if status, _ := e.Data["status"].(float64); status == 401 || status == 403 {
				env := ""
				if d.Credential != nil {
					kind, _ := e.Data["kind"].(string)
					env = fmt.Sprintf(": the service did not take what %s is set to", d.Credential.EnvOf(kind))
					if d.Credential.Minted() {
						env = fmt.Sprintf(": the service did not take its credential (minted from %s, or %s)", strings.Join(d.Credential.Mint, " and "), d.Credential.EnvOf(kind))
					}
				}
				part.Notes = append(part.Notes, fmt.Sprintf("source %s: its last call that was answered (%v, %s) was answered %d%s. %s source check %s asks it again",
					d.Name, e.Data["call"], since(e.At), int(status), env, yardr, d.Name))
			}
		}
		if !granted && !told {
			part.Notes = append(part.Notes, fmt.Sprintf("source %s: nobody is granted a call of it, so only an operator makes one (%s source grant %s %s --group <group>)",
				d.Name, yardr, d.Name, store.GrantRead))
		}
	}
	part.Notes = append(part.Notes, missingProgramNotes(ctx, st, srcs, yardr)...)
	part.Notes = append(part.Notes, missingLineNeedNotes(ctx, st, srcs, yardr)...)
	part.Configured, part.Detail = true, strings.Join(names, ", ")
	return part, nil
}

// missingLineNeedNotes are doctor's lines for the tools and connectors
// recorded on applied lines that are missing on this machine (or undeclared
// in this yard), one note per missing need, worded as yardr pack needs words
// it through the same formatter in internal/pack.
func missingLineNeedNotes(ctx context.Context, st store.API, srcs []store.Source, yardr string) []string {
	recs, err := st.Packs(ctx)
	if err != nil {
		return nil
	}
	if !slices.ContainsFunc(recs, func(r store.PackImport) bool { return r.Needs != "" }) {
		return nil
	}
	groups, err := st.Groups(ctx)
	if err != nil {
		return nil
	}
	var notes []string
	for _, rec := range recs {
		if rec.Needs == "" {
			continue
		}
		statuses, err := pack.CheckRecordNeeds(ctx, srcs, groups, rec)
		if err != nil {
			continue
		}
		for _, s := range statuses {
			if s.Status == pack.NeedMissing {
				notes = append(notes, pack.FormatLineNeedLine(rec.Pack, rec.Depot, s, yardr))
			}
		}
	}
	return notes
}

// missingProgramNotes are doctor's lines for the programs the yard's
// declared sources name under needs that this machine lacks, one per
// program and pack, each naming the command that installs them. A
// source's pack is the import that brought it, read again from where
// it was imported from; a source no pack brought names its program
// alone, since no pack installs it. A program whose need names no
// install says so and leaves the installing to the operator, with a
// pack or without. A program the machine has, by the variable its
// declaration names or on PATH, says nothing.
func missingProgramNotes(ctx context.Context, st store.API, srcs []store.Source, yardr string) []string {
	recs, err := st.Packs(ctx)
	if err != nil {
		return nil
	}
	bySource := map[string]struct{ name, noun string }{}
	for _, rec := range recs {
		var p *pack.Pack
		switch {
		case fromEmbedded(rec.Source):
			sub, err := fs.Sub(packs.FS, rec.Pack)
			if err != nil {
				continue
			}
			p, err = pack.Load(sub, packs.Embedded+" in yardr "+version.Describe())
			if err != nil {
				continue
			}
		case filepath.IsAbs(rec.Source) && !pack.IsURL(rec.Source):
			p, err = pack.LoadDir(rec.Source)
			if err != nil {
				continue
			}
		default:
			continue
		}
		for _, d := range p.Declared {
			bySource[d.Name] = struct{ name, noun string }{rec.Pack, p.Noun()}
		}
	}
	var notes []string
	seenPack := map[string]bool{}
	for _, src := range srcs {
		d, err := src.Declaration()
		if err != nil {
			continue
		}
		for _, n := range d.MissingNeeds() {
			info := bySource[d.Name]
			packed := info.name != ""
			if packed {
				key := info.name + "\x00" + n.Program
				if seenPack[key] {
					continue
				}
				seenPack[key] = true
			} else {
				info.noun, info.name = "source", d.Name
			}
			switch {
			case len(n.Install) == 0:
				notes = append(notes, fmt.Sprintf("%s %s: %s is not on this machine, and the %s names no install for it: %s", info.noun, info.name, n.Program, info.noun, noInstallHint))
			case packed:
				notes = append(notes, fmt.Sprintf("%s %s: %s is not on this machine: %s connector install %s installs it", info.noun, info.name, n.Program, yardr, info.name))
			default:
				notes = append(notes, fmt.Sprintf("source %s: %s is not on this machine", d.Name, n.Program))
			}
		}
	}
	return notes
}

const aiquokkaInstallAndAdd = "curl -fsSL https://raw.gith" +
	"ubusercontent.com/McKean/aiquokka/main/install.sh | sh, then yardr source add aiquokka"

// aiquokkaOffer is the note that proposes aiquokka's source, as the one
// command that adds it: the program is on PATH as this command finds it and
// the yard declares no source of that name. Where the program is not found
// it says nothing, since the setup's limits step already names the gap. It
// proposes and adds nothing: the source is the operator's to add.
func aiquokkaOffer(yardr string, srcs []store.Source) []string {
	if _, err := lookPath(source.Aiquokka); err != nil {
		return nil
	}
	if slices.ContainsFunc(srcs, func(s store.Source) bool { return s.Name == source.Aiquokka }) {
		return nil
	}
	return []string{fmt.Sprintf("%s is on PATH and no source named %s is declared, so the yard does not read what the subscriptions of its agents still carry: %s source add %s (docs/integrations.md)",
		source.Aiquokka, source.Aiquokka, yardr, source.Aiquokka)}
}
