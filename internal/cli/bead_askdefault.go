package cli

import (
	"fmt"
	"strings"
	"time"

	"yardr.dev/yardr/internal/store"
)

// askDefaultOf reads --default and --by of yardr bead ask, both or neither,
// before anything is uploaded, and answers what puts them on the ask once the
// clock is read: --by counts from the moment the ask is made, not from the
// moment the command was typed, so a span is taken after the ask's files are
// in the yard. nil for neither. What the yard allows of them is the store's to
// refuse (ask_defaults, ask_default_min), with its reason.
func askDefaultOf(picks, by string, now time.Time) (func(now time.Time) store.AskDefault, error) {
	switch {
	case picks == "" && by == "":
		return nil, nil
	case by == "":
		return nil, fmt.Errorf("--default needs --by: when the yard takes it if nobody has answered, such as --by 4h or --by 15:04")
	case picks == "":
		return nil, fmt.Errorf("--by needs --default: which option the yard takes, as its number (or numbers with commas, for --several)")
	}
	option, list, err := pickArg(picks)
	if err != nil {
		return nil, fmt.Errorf("--default %q: want an option's number, or numbers with commas for --several, as 1,3", picks)
	}
	if list == nil {
		list = []int{option}
	}
	at, err := askTime(by, now)
	if err != nil {
		return nil, fmt.Errorf("--by %q: use a span from now such as 4h or 1d, or a time: RFC 3339 (%s) or 15:04", strings.TrimSpace(by), now.Format(time.RFC3339))
	}
	return func(now time.Time) store.AskDefault {
		t := at(now)
		return store.AskDefault{Default: list, By: &t}
	}, nil
}

// askTime reads a time of an ask, for --by and --until: a span from when the
// ask is made, or a clock time (15:04, or RFC 3339) read when the command
// began, even if uploading the ask's files takes it past that time: the store
// then refuses a time that has passed instead of moving it to tomorrow. It
// answers what gives the time once the ask is made.
func askTime(s string, now time.Time) (func(now time.Time) time.Time, error) {
	if duration, err := store.ParseSpan(s); err == nil {
		return func(now time.Time) time.Time { return now.Add(duration) }, nil
	}
	at, err := parseAt(s, now)
	if err != nil {
		return nil, err
	}
	return func(time.Time) time.Time { return at }, nil
}
