package cards

import (
	"context"

	"yardr.dev/yardr/internal/store"
)

// SwapUserAsksForTest swaps the UserAsks reader used by Cards and returns a
// restore function, so external tests can interleave writes between reads.
func SwapUserAsksForTest(fn func(*store.Store, context.Context, string, string, ...string) (*store.AskQueue, error)) func() {
	prev := userAsks
	userAsks = fn
	return func() { userAsks = prev }
}
