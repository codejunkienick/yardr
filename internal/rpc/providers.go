package rpc

import (
	"context"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"yardr.dev/yardr/internal/agents"
	"yardr.dev/yardr/internal/limits"
	"yardr.dev/yardr/internal/store"
)

var providerInstalled = func(kind string) bool {
	_, err := exec.LookPath(agents.Executable(kind))
	return err == nil
}

var providerGOOS = runtime.GOOS
var providerGOARCH = runtime.GOARCH

var providerFetch = func(h store.Harness) bool {
	return h.Fetch.For(providerGOOS, providerGOARCH, "") != nil
}

var providerKeyFile = store.HarnessKeyFile

// providerSignedIns reads shared sign-in evidence once for the board, then
// reports each kind. The event history is the same for every row.
func providerSignedIns(ctx context.Context, st *store.Store, kinds []ProviderKind) (map[string]string, error) {
	settings, err := st.Settings(ctx)
	if err != nil {
		return nil, err
	}
	operator := settings[store.OperatorSetting]
	signedOut, err := st.SignedOutKinds(ctx, providerStatusEvents)
	if err != nil {
		return nil, err
	}
	lost := map[string]bool{}
	for _, row := range signedOut {
		lost[row.Kind] = true
	}
	errors, err := st.EventsOfKind(ctx, "session_harness_error", providerStatusEvents)
	if err != nil {
		return nil, err
	}
	leds, err := st.EventsOfKind(ctx, "login_led", providerStatusEvents)
	if err != nil {
		return nil, err
	}
	latestError := map[string]uint64{}
	for _, event := range errors {
		kind := eventString(event, "kind")
		if eventString(event, "reason") == store.ReasonNotLoggedIn && event.Seq > latestError[kind] {
			latestError[kind] = event.Seq
		}
	}
	latestLogin := map[string]uint64{}
	for _, event := range leds {
		kind := eventString(event, "kind")
		step := eventString(event, "step")
		if (step == "logged_in" || step == "logged_in_elsewhere") && event.Seq > latestLogin[kind] {
			latestLogin[kind] = event.Seq
		}
	}

	out := make(map[string]string, len(kinds))
	for _, row := range kinds {
		h, _ := agents.Lookup(row.Kind)
		if operator != "" && len(h.LoginEnv) > 0 {
			file, err := providerKeyFile(st.HomeDir(), row.Kind, operator)
			if err == nil {
				env, _, err := store.ReadEnvFileEntries(file)
				if err == nil {
					set := map[string]string{}
					for _, entry := range env {
						name, value, ok := strings.Cut(entry, "=")
						if ok {
							set[name] = value
						}
					}
					complete := true
					for _, name := range h.LoginEnv {
						if set[name] == "" {
							complete = false
							break
						}
					}
					if complete {
						out[row.Kind] = "key"
						continue
					}
				}
			}
		}
		if (row.InUse && !lost[row.Kind]) || latestLogin[row.Kind] > latestError[row.Kind] {
			out[row.Kind] = "login"
		}
	}
	return out, nil
}

// ProvidersBoard lists the harness kinds and where this yard uses them, and
// the maker of each provider word a source maps a kind to.
type ProvidersBoard struct {
	Kinds     []ProviderKind `json:"kinds"`
	Providers []ProviderName `json:"providers"`
}

// ProviderName is a provider word a source's limits table maps a kind to, and
// the maker a client shows for it, the word being its fallback.
type ProviderName struct {
	Name  string `json:"name"`
	Label string `json:"label"`
}

// ProviderKind describes one harness kind and every place it is used.
type ProviderKind struct {
	Kind          string        `json:"kind"`
	Label         string        `json:"label"`
	Provider      string        `json:"provider"`
	Installed     bool          `json:"installed"`
	Fetch         bool          `json:"fetch"`
	Ways          []string      `json:"ways"`
	SignedIn      string        `json:"signed_in"`
	InUse         bool          `json:"in_use"`
	Groups        []ProviderUse `json:"groups"`
	Crew          []ProviderUse `json:"crew"`
	Models        []string      `json:"models"`
	ModelsUnknown string        `json:"models_unknown"`
}

// ProviderUse names a group or crew member, the model it requests and the
// provider it burns, which is empty where nothing says.
type ProviderUse struct {
	Name     string `json:"name"`
	Model    string `json:"model"`
	Provider string `json:"provider"`
	Routed   bool   `json:"routed"`
}

// ProviderStatusBoard is what the store holds of the yard's providers: the
// usage windows the daemon last told of each, which source answers for each
// harness kind, the groups that are paused and the kinds whose sign-in was
// lost. Every list is an array, empty where there is nothing to say.
type ProviderStatusBoard struct {
	Limits    []ProviderLimits     `json:"limits"`
	Kinds     []ProviderKindSource `json:"kinds"`
	Paused    []PausedGroup        `json:"paused"`
	SignedOut []SignedOutKind      `json:"signed_out"`
}

// ProviderLimits is the latest answer the daemon told of one provider read
// under one login: its plan and windows, or why it gave none.
type ProviderLimits struct {
	Source   string          `json:"source"`
	Provider string          `json:"provider"`
	Login    string          `json:"login"`
	At       time.Time       `json:"at"`
	Plan     string          `json:"plan"`
	Windows  []limits.Window `json:"windows"`
	Unknown  string          `json:"unknown"`
}

// ProviderKindSource is the source and provider that say the limits of a
// harness kind, or, with neither, why none does.
type ProviderKindSource struct {
	Kind     string `json:"kind"`
	Source   string `json:"source"`
	Provider string `json:"provider"`
	Unknown  string `json:"unknown"`
}

// PausedGroup is a group that starts agents and may start none (its limit
// is 0), with the harness kind its agents are and the limit provider on
// gives it back (0 where nothing is remembered, and on gives 1).
type PausedGroup struct {
	Group       string `json:"group"`
	Kind        string `json:"kind"`
	PausedLimit int    `json:"paused_limit,omitempty"`
}

// SignedOutKind is a harness kind whose sign-in was lost: when its harness
// last met a nudge saying it is not logged in, and which crew member or
// group's session it was.
type SignedOutKind struct {
	Kind  string    `json:"kind"`
	At    time.Time `json:"at"`
	Crew  string    `json:"crew"`
	Group string    `json:"group"`
}
