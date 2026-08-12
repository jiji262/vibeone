package runtime

import (
	"errors"
	"fmt"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/agent"
)

// SettingsPostCommitObserver receives a detached settings value after storage
// has accepted its compare-and-swap operation.
type SettingsPostCommitObserver interface {
	ValidateCommittedSettings(usage.Settings) error
	SettingsCommitted(usage.Settings)
}

// ScheduleAdapter keeps a running scheduler aligned with committed settings.
type ScheduleAdapter struct{ scheduler *agent.Scheduler }

func NewScheduleAdapter(scheduler *agent.Scheduler) (*ScheduleAdapter, error) {
	if scheduler == nil {
		return nil, errors.New("usage schedule adapter requires a scheduler")
	}
	return &ScheduleAdapter{scheduler: scheduler}, nil
}

func (adapter *ScheduleAdapter) SettingsCommitted(settings usage.Settings) {
	schedule, err := scheduleSettings(settings)
	if err != nil {
		return
	}
	if errors.Is(adapter.scheduler.Reconfigure(schedule), agent.ErrSchedulerStopped) {
		return
	}
}

func (adapter *ScheduleAdapter) ValidateCommittedSettings(settings usage.Settings) error {
	_, err := scheduleSettings(settings)
	return err
}

func scheduleSettings(settings usage.Settings) (agent.ScheduleSettings, error) {
	minutes := int64(settings.ScanIntervalMinutes)
	if minutes == 0 {
		minutes = usage.DefaultScanIntervalMinutes
	}
	if minutes < 0 || minutes > maxScheduleIntervalMinutes || settings.BackfillDays < 0 {
		return agent.ScheduleSettings{}, fmt.Errorf("usage schedule settings are out of range")
	}
	return agent.ScheduleSettings{Interval: time.Duration(minutes) * time.Minute, BackfillDays: settings.BackfillDays}, nil
}

const maxScheduleIntervalMinutes = int64(time.Duration(1<<63-1) / time.Minute)

var _ SettingsPostCommitObserver = (*ScheduleAdapter)(nil)
