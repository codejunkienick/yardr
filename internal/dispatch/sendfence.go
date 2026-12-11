package dispatch

import (
	"context"
	"errors"
	"fmt"
)

// ErrSendFenced is returned when a send fence refuses a send before any keys
// are typed. It is not a RuntimeError: the send was refused, not lost.
var ErrSendFenced = errors.New("the send's fence refused it before anything was typed")

type sendFenceKey struct{}

// WithSendFence attaches check to ctx so the runner asks it before typing.
func WithSendFence(ctx context.Context, check func(context.Context) error) context.Context {
	return context.WithValue(ctx, sendFenceKey{}, check)
}

type fenceByNameKey struct{}

// WithSendFenceByName is WithSendFence for a check that does not bind the
// send to a pane: the runner still sends to the agent by name, and so
// follows it to a pane it moved to (see FenceBindsPane).
func WithSendFenceByName(ctx context.Context, check func(context.Context) error) context.Context {
	return context.WithValue(WithSendFence(ctx, check), fenceByNameKey{}, true)
}

// FenceBindsPane reports whether ctx carries a fence that binds the send to
// the pane its handle names (WithSendFence), not one that lets it follow the
// agent by name (WithSendFenceByName).
func FenceBindsPane(ctx context.Context) bool {
	byName, _ := ctx.Value(fenceByNameKey{}).(bool)
	return HasSendFence(ctx) && !byName
}

// HasSendFence reports whether ctx carries a send fence.
func HasSendFence(ctx context.Context) bool {
	check, _ := ctx.Value(sendFenceKey{}).(func(context.Context) error)
	return check != nil
}

// CheckSendFence asks ctx's fence, if any; any error fails closed as ErrSendFenced.
func CheckSendFence(ctx context.Context) error {
	if check, _ := ctx.Value(sendFenceKey{}).(func(context.Context) error); check != nil {
		if err := check(ctx); err != nil {
			return fmt.Errorf("%w: %s", ErrSendFenced, err)
		}
	}
	return nil
}
