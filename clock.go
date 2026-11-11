package pingroom

import (
	"context"
	"time"
)

// clock is the SDK's only source of time, so tests can run the wait loops
// (which sleep for seconds and give up after minutes) in fake time.
type clock interface {
	now() time.Time
	// sleep waits for d, or returns the context's cancellation cause as soon as
	// the context is done. It never returns nil once ctx is done.
	sleep(ctx context.Context, d time.Duration) error
}

type realClock struct{}

func (realClock) now() time.Time { return time.Now() }

func (realClock) sleep(ctx context.Context, d time.Duration) error {
	if err := ctxErr(ctx); err != nil {
		return err
	}
	if d <= 0 {
		return nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctxErr(ctx)
	case <-timer.C:
		return nil
	}
}

// ctxErr returns the cancellation cause of ctx once it is done, and nil
// before. A context cancelled without a cause reports context.Canceled or
// context.DeadlineExceeded.
func ctxErr(ctx context.Context) error {
	if ctx.Err() == nil {
		return nil
	}
	if cause := context.Cause(ctx); cause != nil {
		return cause
	}
	return ctx.Err()
}
