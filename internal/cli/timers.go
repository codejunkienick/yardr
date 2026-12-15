package cli

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"io"
	"yardr.dev/yardr/internal/store"
)

// A timer is how a crew member or a user asks the yard to tell someone later
// (docs/timers.md). The records and their firing are the store's and the
// daemon's; this file is the commands and how a timer is printed.

func (a *app) timerCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "timer", Short: "Ask the yard to tell you, or a user, something later, unless an event came first",
		Long: `A timer tells someone something at a later time: once (--in, --at) or again
and again (--every), and not at all when what it waited for came first
(--unless). It lives in the yard and the daemon fires it, so it outlives the
session that set it (docs/timers.md).

Prefer an event: a subscription or a bead's done (yardr bead watch <id>
--done) is heard when it happens, with no clock. A timer is the fallback for
when the event does not come, or for a check by the clock.

A crew member and a user set timers; an agent working a bead does not. A timer
is for whoever set it, or, set by a crew member, for a user (--to). To a
crew member it is an event of kind timer in its inbox, which it is nudged for
when idle. To a user it is mail from whoever set it, beginning "timer:", in
yardr inbox and yardr chat, and nobody is woken for it.

The yard's limits are settings (yardr settings get): timer_limit, the live
timers one setter may have (default 5), and timer_min_every, the shortest
--every (default 1h). A one-shot is at most 30d ahead. A recurring timer
runs 7 days unless --for says otherwise (at most 30d), and its last firing
says it was the last.`}

	var in, at, every, runs, to, unless string
	add := &cobra.Command{
		Use:   `add (--in <duration> | --at <time> | --every <duration>) [--to <user>] [--unless bead=<id>[,stage=<stage>]] <reason|->`,
		Short: "Set a timer; the reason is what the receiver reads",
		Long: `Sets a timer. The reason is required: it is what the receiver reads when
the timer fires, with who set it and when. It may be - to read it from
stdin, which is how to write a reason that quotes code or file names: inside
a double-quoted argument the shell runs every backtick span and $( ) and puts
what it prints in the reason, where a heredoc with a quoted delimiter expands
nothing. A reason with no words on stdin is refused, and no timer is set.

--in 40m fires once, that long from now. --at fires once at a time: RFC 3339
(2026-10-06T09:00:00+02:00), or 15:04 for the next time the local clock
shows it. --every 1d fires each period, first one period from now, for 7
days or --for <duration>. Durations are Go's (90s, 40m, 12h) or whole days
(7d).

--unless bead=<id> drops the timer, with a timer_dropped event and nothing
for the receiver, when the bead closes before it fires. With ,stage=<stage>
it is dropped when the bead has entered that stage: it is there, was there,
is in a stage its flow orders after it, or is closed. A recurring timer with
--unless ends when that holds. A firing says what was awaited and where the
bead stands.`,
		Example: `  yardr timer add --in 40m - <<'TIMER'
  look at the deploy again
  TIMER
  yardr timer add --in 30m --to mckean --unless bead=yardr-1a2b,stage=review - <<'TIMER'
  yardr-1a2b is stuck in new
  TIMER
  yardr timer add --at 09:00 - <<'TIMER'
  read the night's CI
  TIMER
  yardr timer add --every 1d --for 14d --unless bead=yardr-1a2b - <<'TIMER'
  yardr-1a2b is still open
  TIMER`,
		Args: cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			nt, err := timerWhen(c, args[0], in, at, every, runs, true)
			if err != nil {
				return err
			}
			nt.To = to
			if nt.UnlessBead, nt.UnlessStage, err = parseUnless(unless); err != nil {
				return err
			}
			st, err := a.store(c.Context())
			if err != nil {
				return err
			}
			t, err := st.AddTimer(c.Context(), nt, a.who())
			if err != nil {
				return err
			}
			return a.out(c.OutOrStdout(), t, func(w io.Writer) { fmt.Fprintf(w, "timer %s set: %s\n", t.ID, timerLine(*t, a.who(), time.Now())) })
		},
	}
	whenFlags := func(f *pflag.FlagSet) {
		f.StringVar(&in, "in", "", "fire once, this long from now: 40m, 12h, 2d")
		f.StringVar(&at, "at", "", "fire once at this time: RFC 3339, or 15:04 (the next such local time)")
		f.StringVar(&every, "every", "", "fire each period: 1h, 1d (no shorter than the timer_min_every setting)")
		f.StringVar(&runs, "for", "", "with --every: how long it runs (default 7d, at most 30d)")
	}
	f := add.Flags()
	whenFlags(f)
	f.StringVar(&to, "to", "", "whom it tells: yourself (the default), or as a crew member a user of the yard")
	f.StringVar(&unless, "unless", "", "drop it when this came first: bead=<id> (it closed) or bead=<id>,stage=<stage> (it entered the stage)")

	var all bool
	list := &cobra.Command{
		Use: "list", Short: "List your live timers: those you set and those that tell you (--all: the yard's, for the operator)",
		Args: cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			st, err := a.store(c.Context())
			if err != nil {
				return err
			}
			name := a.who()
			if all {
				if err := st.May(c.Context(), a.who(), store.ActListAllTimers, store.Object{Kind: store.KindTimer}); err != nil {
					return err
				}
				name = ""
			}
			ts, err := st.Timers(c.Context(), name)
			if err != nil {
				return err
			}
			settings, err := st.Settings(c.Context())
			if err != nil {
				return err
			}
			limit, mine := store.DefaultTimerLimit, 0
			if n, err := strconv.Atoi(settings[store.TimerLimitSetting]); err == nil && n > 0 {
				limit = n
			}
			for _, t := range ts {
				if t.By == name {
					mine++
				}
			}
			return a.out(c.OutOrStdout(), ts, func(w io.Writer) {
				now := time.Now()
				rows := [][]string{}
				for _, t := range ts {
					unless := "-"
					if t.Unless != nil {
						unless = t.Unless.String()
					}
					rows = append(rows, []string{t.ID, t.By, t.To, timerDue(t, now), or(t.Every, "-"), unless, firstLine(t.Reason)})
				}
				table(w, "ID\tBY\tTO\tDUE\tEVERY\tUNLESS\tREASON", rows)
				if !all {
					fmt.Fprintf(w, "%d of %d live timers set by you (%s)\n", mine, limit, store.TimerLimitSetting)
				}
			})
		},
	}
	set := &cobra.Command{
		Use:   `set <id> [--in <duration> | --at <time> | --every <duration> [--for <duration>]] [<reason|->]`,
		Short: "Change the reason or the time of a timer you set, keeping its id",
		Long: `Changes a timer you set. Give a new time (--in, --at, --every with --for, as
timer add takes them), a new reason (or - to read it from stdin), or both;
what you leave out stays: --every without --for keeps how long it runs. The
id, whom it tells and --unless stay as set.`,
		Example: `  yardr timer set t3 --in 2h
  yardr timer set t3 - <<'TIMER'
  look at the deploy and the logs
  TIMER`,
		Args: cobra.RangeArgs(1, 2),
		RunE: func(c *cobra.Command, args []string) error {
			nt, err := timerWhen(c, append(args, "")[1], in, at, every, runs, false)
			if err != nil {
				return err
			}
			if nt.Reason == "" && nt.Due.IsZero() && nt.Every == 0 {
				return errors.New("timer set: give a new time (--in, --at or --every), a new reason, or both")
			}
			st, err := a.store(c.Context())
			if err != nil {
				return err
			}
			nt.ID = args[0]
			t, err := st.AddTimer(c.Context(), nt, a.who())
			if err != nil {
				return err
			}
			return a.out(c.OutOrStdout(), t, func(w io.Writer) { fmt.Fprintf(w, "timer %s set: %s\n", t.ID, timerLine(*t, a.who(), time.Now())) })
		},
	}
	whenFlags(set.Flags())

	list.Flags().BoolVar(&all, "all", false, "every timer of the yard (the operator's to ask)")

	rm := &cobra.Command{
		Use: "rm <id>", Short: "Remove a timer: one you set or that tells you, or as the operator any",
		Args: cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			st, err := a.store(c.Context())
			if err != nil {
				return err
			}
			t, err := st.RemoveTimer(c.Context(), args[0], a.who())
			if err != nil {
				return err
			}
			return a.out(c.OutOrStdout(), t, func(w io.Writer) { fmt.Fprintf(w, "timer %s removed\n", t.ID) })
		},
	}
	cmd.AddCommand(add, set, list, rm)
	return cmd
}

// timerWhen reads the time and the reason timer add and timer set take: one
// of --in, --at and --every (needed by add, optional for set) and the reason,
// "-" for stdin. It reads stdin before anything is written, so that a reason
// with no words sets no timer, in words that name stdin, not the store's.
func timerWhen(c *cobra.Command, reason, in, at, every, runs string, need bool) (store.NewTimer, error) {
	var nt store.NewTimer
	set := 0
	for _, v := range []string{in, at, every} {
		if v != "" {
			set++
		}
	}
	if set > 1 || need && set == 0 {
		return nt, errors.New("timer: say when with one of --in <duration>, --at <time> or --every <duration>")
	}
	now := time.Now()
	var err error
	if nt.Reason, err = stdinWords(c, reason); err != nil {
		return nt, err
	}
	if reason == "-" && strings.TrimSpace(nt.Reason) == "" {
		return nt, errors.New("nothing to write: stdin gave no reason, so no timer was set")
	}
	switch {
	case in != "":
		d, err := store.ParseSpan(in)
		if err != nil {
			return nt, fmt.Errorf("--in: %w", err)
		}
		nt.Due = now.Add(d)
	case at != "":
		if nt.Due, err = parseAt(at, now); err != nil {
			return nt, err
		}
	case every != "":
		if nt.Every, err = store.ParseSpan(every); err != nil {
			return nt, fmt.Errorf("--every: %w", err)
		}
	}
	if runs != "" {
		if nt.For, err = store.ParseSpan(runs); err != nil {
			return nt, fmt.Errorf("--for: %w", err)
		}
	}
	return nt, nil
}

// parseAt reads --at: RFC 3339, or 15:04 for the next time the local clock
// shows it after now.
func parseAt(s string, now time.Time) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	clock, err := time.ParseInLocation("15:04", s, now.Location())
	if err != nil {
		return time.Time{}, fmt.Errorf("--at %q: use RFC 3339 (%s) or 15:04", s, now.Format(time.RFC3339))
	}
	t := time.Date(now.Year(), now.Month(), now.Day(), clock.Hour(), clock.Minute(), 0, 0, now.Location())
	if !t.After(now) {
		t = t.AddDate(0, 0, 1)
	}
	return t, nil
}

// parseUnless reads --unless: bead=<id>, or bead=<id>,stage=<stage>.
func parseUnless(s string) (bead, stage string, err error) {
	if s == "" {
		return "", "", nil
	}
	for _, part := range strings.Split(s, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		switch {
		case !ok || v == "":
			err = fmt.Errorf("%q is no key=value", part)
		case k == "bead" && bead == "":
			bead = v
		case k == "stage" && stage == "":
			stage = v
		default:
			err = fmt.Errorf("%q: the keys are bead and stage, once each", part)
		}
		if err != nil {
			return "", "", fmt.Errorf("--unless %s: %w: use bead=<id> or bead=<id>,stage=<stage>", s, err)
		}
	}
	if bead == "" {
		return "", "", fmt.Errorf("--unless %s: a stage is some bead's: use bead=<id>,stage=<stage>", s)
	}
	return bead, stage, nil
}

// timerDue is when t fires next, as a time and how far off it is.
func timerDue(t store.Timer, now time.Time) string {
	due := t.Due.Local().Format(mailTime)
	if d := t.Due.Sub(now); d > 0 {
		return due + " (in " + roughly(d) + ")"
	}
	return due + " (due)"
}

// roughly rounds a wait to what a reader needs of it.
func roughly(d time.Duration) string {
	switch {
	case d < time.Minute:
		return strconv.Itoa(int(d.Round(time.Second)/time.Second)) + "s"
	case d < 48*time.Hour:
		return store.Span(d.Round(time.Minute))
	}
	return store.Span(d.Round(24 * time.Hour))
}

// timerLine is one live timer as a prime and the show commands list it,
// read by reader: whom it tells when that is someone else, when, what it
// waits for, and the reason.
func timerLine(t store.Timer, reader string, now time.Time) string {
	var b strings.Builder
	switch {
	case t.To != reader:
		fmt.Fprintf(&b, "tells %s ", t.To)
	case t.By != reader:
		fmt.Fprintf(&b, "set by %s, tells you ", t.By)
	}
	b.WriteString(timerDue(t, now))
	if t.Every != "" {
		fmt.Fprintf(&b, ", then every %s", t.Every)
		if t.Ends != nil {
			fmt.Fprintf(&b, " until %s", t.Ends.Local().Format(mailTime))
		}
	}
	if t.Unless != nil {
		fmt.Fprintf(&b, ", unless %s", t.Unless)
	}
	return b.String() + ": " + firstLine(t.Reason)
}

// printTimers lists name's live timers under indent, for the show
// commands; nothing when there are none.
func printTimers(w io.Writer, ts []store.Timer, name, indent string) {
	now := time.Now()
	for _, t := range ts {
		fmt.Fprintf(w, "%stimer %s %s\n", indent, t.ID, timerLine(t, name, now))
	}
}
