package cli

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"yardr.dev/yardr/internal/store"
)

// askLimitsOf reads --uses and --until of yardr bead ask, each "<n>=<value>" and
// once for an option at most, as --option-file is, and puts the counts on
// options. It answers what puts the times on them once the clock is read, as
// askDefaultOf does for --by: a span counts from the moment the ask is made.
// What the yard allows of them is the store's to refuse (asklimits.go).
func askLimitsOf(options []store.AskOption, uses, until []string, now time.Time) (func(now time.Time), error) {
	var ends []func(now time.Time)
	seen := map[string]bool{}
	read := func(flag, spec, want string) (*store.AskOption, string, error) {
		num, value, ok := strings.Cut(spec, "=")
		n, err := strconv.Atoi(num)
		switch {
		case !ok || err != nil || value == "":
			return nil, "", fmt.Errorf("%s %q: want %s", flag, spec, want)
		case len(options) == 0:
			return nil, "", fmt.Errorf("%s %q: the ask has no --option to limit", flag, spec)
		case n < 1 || n > len(options):
			return nil, "", fmt.Errorf("%s %q: the ask has options 1..%d", flag, spec, len(options))
		case seen[fmt.Sprint(flag, n)]:
			return nil, "", fmt.Errorf("%s %q: option %d has %s already: once for an option", flag, spec, n, flag)
		}
		seen[fmt.Sprint(flag, n)] = true
		return &options[n-1], value, nil
	}
	for _, spec := range uses {
		o, value, err := read("--uses", spec, "<n>=<count>, the option's number and the count")
		if err != nil {
			return nil, err
		}
		if o.Uses, err = strconv.Atoi(value); err != nil || o.Uses < 1 {
			return nil, fmt.Errorf("--uses %q: a count is a whole number, at least 1", spec)
		}
	}
	for _, spec := range until {
		o, value, err := read("--until", spec, "<n>=<time>, the option's number and the time")
		if err != nil {
			return nil, err
		}
		at, err := askTime(value, now)
		if err != nil {
			return nil, fmt.Errorf("--until %q: use a span from now such as 4h or 1d, or a time: RFC 3339 (%s) or 15:04", spec, now.Format(time.RFC3339))
		}
		ends = append(ends, func(now time.Time) { o.Until = at(now) })
	}
	return func(now time.Time) {
		for _, end := range ends {
			end(now)
		}
	}, nil
}
