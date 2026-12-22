package pace

import (
	"context"
	"math"
	"math/rand"
	"testing"
	"time"
)

// fakeClock moves time only when asked to sleep. Each sleep overshoots by a random
// 0-maxOver, as a busy host would, and stallAt adds one long pause.
type fakeClock struct {
	now      time.Time
	rng      *rand.Rand
	maxOver  time.Duration
	stallAt  time.Time
	stall    time.Duration
	stalled  bool
	cancelAt time.Time
	cancel   context.CancelFunc
}

func newFakeClock(maxOver time.Duration) *fakeClock {
	return &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), rng: rand.New(rand.NewSource(1)), maxOver: maxOver}
}

func (c *fakeClock) Now() time.Time { return c.now }

func (c *fakeClock) SleepUntil(ctx context.Context, t time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !t.After(c.now) {
		return nil
	}
	c.now = t
	if c.maxOver > 0 {
		c.now = c.now.Add(time.Duration(c.rng.Int63n(int64(c.maxOver))))
	}
	if !c.stalled && c.stall > 0 && !c.now.Before(c.stallAt) {
		c.stalled = true
		c.now = c.now.Add(c.stall)
	}
	if c.cancel != nil && !c.now.Before(c.cancelAt) {
		c.cancel()
		return ctx.Err()
	}
	return nil
}

func count(sent *int64) SendFunc {
	return func(n int) (int, int) { *sent += int64(n); return n, 0 }
}

func TestThirtyMinutesHoldTheRate(t *testing.T) {
	clock := newFakeClock(40 * time.Millisecond)
	start := clock.now
	clock.stallAt, clock.stall = start.Add(17*time.Minute+20*time.Second), 2*time.Second
	var sent int64
	s := Run(context.Background(), clock, Schedule{Rate: 20, Burst: 5, Duration: 30 * time.Minute}, count(&sent), nil)

	if want := int64(36000); math.Abs(float64(s.Sent-want)) > float64(want)*0.001 {
		t.Fatalf("sent %d, want 36000 ±0.1%%", s.Sent)
	}
	if s.Sent != sent {
		t.Fatalf("summary says %d sent, send saw %d", s.Sent, sent)
	}
	if math.Abs(s.DriftPct) > 0.1 {
		t.Errorf("drift %.3f%%, want within ±0.1%%", s.DriftPct)
	}
	if math.Abs(s.WorstMinuteDriftPct) > 1 {
		t.Errorf("worst minute %.3f%%, want within ±1%%", s.WorstMinuteDriftPct)
	}
	if s.FullMinutes != 30 {
		t.Errorf("full minutes %d, want 30", s.FullMinutes)
	}
	if s.MaxLagSeconds < 2 {
		t.Errorf("max lag %.3fs, want the 2s stall to show", s.MaxLagSeconds)
	}
	t.Logf("sent %d, drift %.3f%%, worst minute %.3f%%, max lag %.3fs", s.Sent, s.DriftPct, s.WorstMinuteDriftPct, s.MaxLagSeconds)
}

func TestStalledMinuteCatchesUp(t *testing.T) {
	clock := newFakeClock(0)
	clock.stallAt, clock.stall = clock.now.Add(80*time.Second), 5*time.Second
	var sent int64
	var lags []time.Duration
	s := Run(context.Background(), clock, Schedule{Rate: 20, Burst: 5, Duration: 3 * time.Minute}, count(&sent),
		func(_, _ int64, lag time.Duration) { lags = append(lags, lag) })

	if s.Sent != 3600 || s.WorstMinuteDriftPct != 0 {
		t.Fatalf("sent %d, worst minute %.3f%%; want 3600 and 0: the stalled minute must catch up", s.Sent, s.WorstMinuteDriftPct)
	}
	late := 0
	for _, l := range lags {
		if l > 0 {
			late++
		}
	}
	if late != 20 { // 5 s at 4 ticks a second
		t.Errorf("%d late ticks, want 20", late)
	}
}

func TestStopEarlyGivesPartialSummary(t *testing.T) {
	clock := newFakeClock(0)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	clock.cancel, clock.cancelAt = cancel, clock.now.Add(90*time.Second)
	var sent int64
	s := Run(ctx, clock, Schedule{Rate: 20, Burst: 5, Duration: 30 * time.Minute}, count(&sent), nil)

	if s.Sent != 1800 || s.ElapsedSeconds != 90 || s.FullMinutes != 1 {
		t.Fatalf("sent %d over %.0fs with %d full minutes, want 1800 over 90s with 1", s.Sent, s.ElapsedSeconds, s.FullMinutes)
	}
	if s.DriftPct != 0 || s.WorstMinuteDriftPct != 0 {
		t.Errorf("drift %.3f%%, worst minute %.3f%%, want 0 for a clean early stop", s.DriftPct, s.WorstMinuteDriftPct)
	}
}

func TestErrorsAreCountedNotSent(t *testing.T) {
	clock := newFakeClock(0)
	send := func(n int) (int, int) { return n - 1, 1 }
	s := Run(context.Background(), clock, Schedule{Rate: 10, Burst: 2, Duration: time.Minute}, send, nil)
	if s.Sent != 300 || s.Errors != 300 || s.DriftPct != -50 {
		t.Fatalf("sent %d, errors %d, drift %.3f%%; want 300, 300, -50", s.Sent, s.Errors, s.DriftPct)
	}
}

func TestSummaryMaths(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	m := meter{start: start}
	m.add(start.Add(10*time.Second), 1200, 0, 0)
	m.add(start.Add(70*time.Second), 1140, 2, 0)                    // minute 2: -5%
	m.add(start.Add(130*time.Second), 600, 0, 250*time.Millisecond) // partial third minute
	s := m.summary(Schedule{Rate: 20, Burst: 5, Duration: 150 * time.Second}, start.Add(150*time.Second))

	if s.FullMinutes != 2 || s.WorstMinuteDriftPct != -5 {
		t.Errorf("full minutes %d, worst %.3f%%; want 2 and -5 (the partial minute is left out)", s.FullMinutes, s.WorstMinuteDriftPct)
	}
	if s.Sent != 2940 || s.Errors != 2 || s.AchievedRate != 19.6 || s.DriftPct != -2 {
		t.Errorf("sent %d, errors %d, rate %.3f, drift %.3f%%; want 2940, 2, 19.6, -2", s.Sent, s.Errors, s.AchievedRate, s.DriftPct)
	}
	if s.MaxLagSeconds != 0.25 {
		t.Errorf("max lag %.3f, want 0.25", s.MaxLagSeconds)
	}
}

func TestScheduleValidate(t *testing.T) {
	for _, s := range []Schedule{{0, 1, time.Second}, {-1, 1, time.Second}, {math.Inf(1), 1, time.Second}, {1, 0, time.Second}, {1, 1, 0}} {
		if s.Validate() == nil {
			t.Errorf("%+v: want an error", s)
		}
	}
	if err := (Schedule{Rate: 20, Burst: 5, Duration: time.Minute}).Validate(); err != nil {
		t.Fatal(err)
	}
	if got := (Schedule{Rate: 20, Burst: 5}).Interval(); got != 250*time.Millisecond {
		t.Errorf("interval %s, want 250ms", got)
	}
}
