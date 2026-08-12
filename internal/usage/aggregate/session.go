package aggregate

import (
	"sort"
	"time"
)

const (
	RoleUser      = "user"
	RoleAssistant = "assistant"
	RoleSystem    = "system"
	RoleTool      = "tool"
)

// SessionEvent is the timing information needed for session parity metrics.
type SessionEvent struct {
	At   time.Time
	Role string
}

// SessionMeasure contains the Vibe-compatible wall and active-time metrics.
type SessionMeasure struct {
	FirstMessageAt   time.Time
	LastMessageAt    time.Time
	DurationSeconds  int64
	ActiveSeconds    int64
	MessageCount     int64
	UserMessageCount int64
}

// MeasureSession calculates one session without changing the caller's events.
func MeasureSession(events []SessionEvent) SessionMeasure {
	ordered := append([]SessionEvent(nil), events...)
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].At.Before(ordered[j].At) })
	if len(ordered) == 0 {
		return SessionMeasure{}
	}
	measure := SessionMeasure{
		FirstMessageAt: ordered[0].At.UTC(), LastMessageAt: ordered[len(ordered)-1].At.UTC(),
		DurationSeconds: roundedSeconds(ordered[len(ordered)-1].At.Sub(ordered[0].At)), MessageCount: int64(len(ordered)),
	}
	var turnStart, turnEnd time.Time
	waiting := false
	for _, event := range ordered {
		if event.Role == RoleUser {
			measure.UserMessageCount++
			measure.ActiveSeconds += turnSeconds(turnStart, turnEnd)
			turnStart, turnEnd, waiting = time.Time{}, time.Time{}, true
			continue
		}
		if event.Role == RoleAssistant && waiting {
			turnStart, turnEnd, waiting = event.At, event.At, false
		} else if event.Role == RoleAssistant && !turnStart.IsZero() {
			turnEnd = event.At
		}
	}
	measure.ActiveSeconds += turnSeconds(turnStart, turnEnd)
	return measure
}

func turnSeconds(start, end time.Time) int64 {
	if start.IsZero() || !end.After(start) {
		return 0
	}
	return roundedSeconds(end.Sub(start))
}

func roundedSeconds(duration time.Duration) int64 {
	seconds := int64(duration / time.Second)
	if duration%time.Second >= time.Second/2 && seconds < maxInt64 {
		return seconds + 1
	}
	return seconds
}
