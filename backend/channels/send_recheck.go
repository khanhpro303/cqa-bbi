package channels

import (
	"context"
	"errors"
	"fmt"
)

// ErrSendNoLongerAllowed means the chat stopped allowing a send that was
// decided earlier: the caller drops the message instead of failing.
var ErrSendNoLongerAllowed = errors.New("the chat no longer allows this send")

// ErrPartiallySent means a long message failed after some of its chunks
// reached Zalo: retrying the whole message would send those chunks again,
// so the caller must not retry it.
var ErrPartiallySent = errors.New("part of the message was already delivered")

// SendRecheck is the live check a caller ran right before a send. False
// means the send must not go out; an error means the check could not be
// read, so the caller retries rather than send unchecked.
type SendRecheck func(context.Context) (bool, error)

type sendRecheckKey struct{}

// WithSendRecheck attaches the caller's own pre-send check to the sends made
// with ctx. An adapter that has to wait before it resends (a token refresh)
// asks it again first, so a chat that changed meanwhile gets nothing.
func WithSendRecheck(ctx context.Context, check SendRecheck) context.Context {
	if check == nil {
		return ctx
	}
	return context.WithValue(ctx, sendRecheckKey{}, check)
}

// recheckBeforeResend runs the attached check, if any.
func recheckBeforeResend(ctx context.Context) error {
	check, _ := ctx.Value(sendRecheckKey{}).(SendRecheck)
	if check == nil {
		return nil
	}
	allowed, err := check(ctx)
	if err != nil {
		return fmt.Errorf("recheck the chat before resending: %w", err)
	}
	if !allowed {
		return ErrSendNoLongerAllowed
	}
	return nil
}
