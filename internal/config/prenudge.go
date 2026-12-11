package config

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"time"
)

// PreNudgeGateOff is the pre_nudge_gate value that opts out of the default
// input check: unset reads the pane's input before an automatic send, "off"
// does not, and an absolute path runs that command instead.
const PreNudgeGateOff = "off"

// PreNudgeGateMaxOutput bounds stdout read from a pre_nudge_gate command.
const PreNudgeGateMaxOutput = 64 * 1024

// PreNudgeRequest is the JSON object written to a pre_nudge_gate command's stdin.
type PreNudgeRequest struct {
	Crew     string `json:"crew"`
	User     string `json:"user"`
	Pane     string `json:"pane"`
	Kind     string `json:"kind"`
	Unread   int    `json:"unread"`
	LastSeq  uint64 `json:"last_seq"`
	YardHome string `json:"yard_home"`
}

// PreNudgeResponse is the JSON object parsed from a pre_nudge_gate command's stdout.
type PreNudgeResponse struct {
	Action string `json:"action"`
	Reason string `json:"reason"`
}

// RunPreNudgeGate invokes cmdPath synchronously with req on stdin and parses
// its JSON allow/hold decision from stdout within timeout.
func RunPreNudgeGate(ctx context.Context, cmdPath string, req PreNudgeRequest, timeout time.Duration) (PreNudgeResponse, error) {
	payload, err := json.Marshal(req)
	if err != nil {
		return PreNudgeResponse{}, fmt.Errorf("encode request: %w", err)
	}
	out, err := Command{What: "pre_nudge_gate", Argv: []string{cmdPath}, Stdin: payload, Timeout: timeout, Max: PreNudgeGateMaxOutput}.Output(ctx)
	if err != nil {
		return PreNudgeResponse{}, err
	}
	var resp PreNudgeResponse
	if err := json.Unmarshal(bytes.TrimSpace(out), &resp); err != nil {
		return PreNudgeResponse{}, fmt.Errorf("invalid JSON response: %w", err)
	}
	return resp, nil
}
