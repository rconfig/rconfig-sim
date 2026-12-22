package pace

import (
	"math"
	"time"
)

// Summary is how a run went. Drift compares what was sent with what the schedule
// asked for, in percent: positive means more than the target, negative fewer.
type Summary struct {
	TargetRate          float64   `json:"target_rate"`
	Burst               int       `json:"burst"`
	DurationSeconds     float64   `json:"duration_seconds"`
	ElapsedSeconds      float64   `json:"elapsed_seconds"`
	Sent                int64     `json:"sent"`
	Errors              int64     `json:"errors"`
	AchievedRate        float64   `json:"achieved_rate"`
	DriftPct            float64   `json:"drift_pct"`
	WorstMinuteDriftPct float64   `json:"worst_minute_drift_pct"`
	FullMinutes         int       `json:"full_minutes"`
	MaxLagSeconds       float64   `json:"max_lag_seconds"`
	Started             time.Time `json:"started"`
	Finished            time.Time `json:"finished"`
}

// meter counts what a run sent, minute by minute.
type meter struct {
	start        time.Time
	sent, failed int64
	perMinute    []int64
	maxLag       time.Duration
}

func (m *meter) add(at time.Time, ok, failed int, lag time.Duration) {
	m.sent += int64(ok)
	m.failed += int64(failed)
	minute := int(at.Sub(m.start) / time.Minute)
	for len(m.perMinute) <= minute {
		m.perMinute = append(m.perMinute, 0)
	}
	m.perMinute[minute] += int64(ok)
	m.maxLag = max(m.maxLag, lag)
}

// summary works out the rates. The achieved rate is over the time the run took: its
// duration, more if sending overran it, less if it was stopped early. The worst
// minute only looks at full minutes within the scheduled duration.
func (m *meter) summary(s Schedule, finished time.Time) Summary {
	elapsed := finished.Sub(m.start)
	out := Summary{
		TargetRate:      s.Rate,
		Burst:           s.Burst,
		DurationSeconds: s.Duration.Seconds(),
		ElapsedSeconds:  elapsed.Seconds(),
		Sent:            m.sent,
		Errors:          m.failed,
		MaxLagSeconds:   m.maxLag.Seconds(),
		Started:         m.start.UTC(),
		Finished:        finished.UTC(),
	}
	if elapsed > 0 {
		out.AchievedRate = float64(m.sent) / elapsed.Seconds()
		out.DriftPct = percent(out.AchievedRate, s.Rate)
	}
	full := int(min(elapsed, s.Duration) / time.Minute)
	perMinute := s.Rate * 60
	for i := 0; i < full; i++ {
		var n int64
		if i < len(m.perMinute) {
			n = m.perMinute[i]
		}
		if d := percent(float64(n), perMinute); math.Abs(d) > math.Abs(out.WorstMinuteDriftPct) {
			out.WorstMinuteDriftPct = d
		}
	}
	out.FullMinutes = full
	return out
}

// percent is how far got is from want, in percent, rounded to 0.001.
func percent(got, want float64) float64 {
	return math.Round((got-want)/want*100*1000) / 1000
}
