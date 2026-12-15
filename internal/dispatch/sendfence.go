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
