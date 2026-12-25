// Package pace sends work at a steady rate for a fixed time and reports how close
// the achieved rate came to the target.
//
// It paces on an absolute schedule: tick k is due at start + k·burst/rate. A tick
// that fires late sends its burst at once and the next tick keeps its own due time,
// so a slow send or a stalled process catches up instead of shifting the whole run.
// Error never accumulates over a long run.
package pace

import (
	"context"
	"errors"
	"math"
	"time"
)

// Schedule is what to send and for how long.
type Schedule struct {
	Rate     float64       // items per second, above 0
	Burst    int           // items sent back to back on each tick, at least 1
	Duration time.Duration // how long to send, above 0
}

// Validate checks the schedule before a run.
func (s Schedule) Validate() error {
	switch {
	case !(s.Rate > 0) || math.IsInf(s.Rate, 0):
		return errors.New("rate must be above 0")
	case s.Burst < 1:
		return errors.New("burst must be at least 1")
	case s.Duration <= 0:
		return errors.New("duration must be above 0")
	}
	return nil
}

// Interval is the time between two ticks.
func (s Schedule) Interval() time.Duration {
	return time.Duration(float64(s.Burst) / s.Rate * float64(time.Second))
}

// due is when tick k fires, computed from the start each time so rounding never adds up.
func (s Schedule) due(start time.Time, k int64) time.Time {
	return start.Add(time.Duration(float64(k) * float64(s.Burst) / s.Rate * float64(time.Second)))
}

// Clock is the time source. Tests pass a fake one.
type Clock interface {
	Now() time.Time
	// SleepUntil returns at t, or early with ctx's error when ctx is done.
	SleepUntil(ctx context.Context, t time.Time) error
}

// RealClock is the system clock.
type RealClock struct{}

func (RealClock) Now() time.Time { return time.Now() }

func (RealClock) SleepUntil(ctx context.Context, t time.Time) error {
	d := time.Until(t)
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// SendFunc sends n items and says how many went out and how many failed.
type SendFunc func(n int) (ok, failed int)

// TickFunc, when set, is called after every tick with the totals so far and the
// tick's lag, e.g. to update metrics.
type TickFunc func(sent, failed int64, lag time.Duration)

// Run sends on the schedule until its duration ends or ctx is done, and returns the
// summary either way. Items are counted in the minute of the run they were sent in.
func Run(ctx context.Context, clock Clock, s Schedule, send SendFunc, onTick TickFunc) Summary {
	start := clock.Now()
	end := start.Add(s.Duration)
	m := meter{start: start}
	for k := int64(0); ; k++ {
		due := s.due(start, k)
		if !due.Before(end) {
			break
		}
		if err := clock.SleepUntil(ctx, due); err != nil {
			break
		}
		now := clock.Now()
		lag := max(now.Sub(due), 0)
		ok, failed := send(s.Burst)
		m.add(now, ok, failed, lag)
		if onTick != nil {
			onTick(m.sent, m.failed, lag)
		}
	}
	// The run lasts its whole duration: the last interval belongs to the last tick.
	_ = clock.SleepUntil(ctx, end)
	return m.summary(s, clock.Now())
}
