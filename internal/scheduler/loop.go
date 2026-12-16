package scheduler

import (
	"context"
	"sync"
	"time"
)

// Clock is the scheduler's only source of time.
type Clock interface {
	Now() time.Time
	// Sleep waits for d or until ctx is done.
	Sleep(ctx context.Context, d time.Duration) error
}

// RealClock is the wall clock.
type RealClock struct{}

// Now returns the current UTC time.
func (RealClock) Now() time.Time { return time.Now().UTC() }

// Sleep waits for d or until ctx is done.
func (RealClock) Sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// FakeClock is a simulated clock: Sleep advances it instantly. It is used by tests and by
// `emctl schedule --now` to replay a schedule over simulated time.
type FakeClock struct {
	mu sync.Mutex
	t  time.Time
}

// NewFakeClock returns a clock that starts at t.
func NewFakeClock(t time.Time) *FakeClock { return &FakeClock{t: t.UTC()} }

// Now returns the simulated time.
func (c *FakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

// Sleep advances the simulated time by d.
func (c *FakeClock) Sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.Advance(d)
	return nil
}

// Advance moves the simulated time forward by d.
func (c *FakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// LoopOptions control Loop.
type LoopOptions struct {
	// Until stops the loop once no work is due at or before this time. Zero runs until ctx ends.
	Until time.Time
	// MaxSleep caps one sleep so a suspended machine or a changed clock is noticed. Default 5m.
	MaxSleep time.Duration
	// MinSleep is the pause when work is due but nothing could be leased (another worker holds
	// the tenant lock). Default 1s.
	MinSleep time.Duration
	// Persist is called after every tick that enqueued jobs and after every processed job.
	Persist func() error
	// OnResult is called after every processed job, before Persist.
	OnResult func(Result)
	// WorkOnly makes Once and Loop run due jobs without ticking: the process is an extra worker
	// beside the one scheduler process that owns the stream state (`emctl schedule --worker`
	// with a shared queue, ADR-0014). Its stream state is not used for wake-ups; when no job is
	// queued it looks again after MaxSleep.
	WorkOnly bool
}

// Once runs one tick at clock.Now() and drains every job that is due, then returns.
// With o.WorkOnly it only drains.
func (s *Scheduler) Once(ctx context.Context, clock Clock, o LoopOptions) ([]Result, error) {
	if !o.WorkOnly {
		jobs, err := s.Tick(ctx, clock.Now())
		if err != nil {
			return nil, err
		}
		if len(jobs) > 0 && o.Persist != nil {
			if err := o.Persist(); err != nil {
				return nil, err
			}
		}
	}
	return s.Drain(ctx, clock, func(r Result) error {
		if o.OnResult != nil {
			o.OnResult(r)
		}
		if o.Persist != nil {
			return o.Persist()
		}
		return nil
	})
}

// Loop ticks and drains, then sleeps until the next wake-up, until ctx ends or, with o.Until, no
// work is due before o.Until. With a FakeClock the whole period is replayed without waiting.
func (s *Scheduler) Loop(ctx context.Context, clock Clock, o LoopOptions) error {
	if o.MaxSleep <= 0 {
		o.MaxSleep = 5 * time.Minute
	}
	if o.MinSleep <= 0 {
		o.MinSleep = time.Second
	}
	for {
		if !o.Until.IsZero() && clock.Now().After(o.Until) {
			return nil
		}
		results, err := s.Once(ctx, clock, o)
		if err != nil {
			return err
		}
		var wake time.Time
		var ok bool
		if o.WorkOnly {
			if wake, ok, err = s.cfg.Queue.NextDue(ctx); err == nil && !ok {
				wake, ok = clock.Now().Add(o.MaxSleep), true // other processes enqueue: look again later
			}
		} else {
			wake, ok, err = s.NextWake(ctx)
		}
		if err != nil {
			return err
		}
		if !ok || (!o.Until.IsZero() && wake.After(o.Until)) {
			return nil
		}
		d := wake.Sub(clock.Now())
		if d <= 0 && len(results) == 0 {
			d = o.MinSleep // due but blocked: do not spin
		}
		if d > o.MaxSleep {
			d = o.MaxSleep
		}
		if d > 0 {
			if err := clock.Sleep(ctx, d); err != nil {
				return err
			}
		}
	}
}
