package runtime

import (
	"context"
	"errors"
	"testing"

	"cursor/internal/usage"
	"cursor/internal/usage/realtime"
)

// relay 捕获启动是可重试的(桌面托盘菜单入口)：第一次打不开 spool 记下失败码,
// 重试成功后必须清掉,不能像 sticky 状态一样永远挂在 UI 健康面板上。
func TestRelayCaptureStartFailureClearsOnRetrySuccess(t *testing.T) {
	health := NewRuntimeHealth()
	attempts := 0
	spool := &recordingRelaySpool{}
	components, err := PrepareRelayRealtime(RelayRealtimeConfig{
		OpenSequencer: func(string) (RelaySequencer, error) {
			return &relaySequencerStub{lease: realtime.RelaySequenceLease{ProducerID: "relay-p", Start: 1, End: 10}}, nil
		},
		OpenSpool: func() (RelayDurableSpool, error) {
			attempts++
			if attempts == 1 {
				return nil, errors.New("spool unavailable")
			}
			return spool, nil
		},
		Health: health,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := components.Hook.Start(context.Background()); err == nil {
		t.Fatal("first Start should surface the open failure")
	}
	if got := health.Project(usage.AgentHealth{}).LastError; got != RelayCaptureStartFailureCode {
		t.Fatalf("last error after failed open = %q, want %q", got, RelayCaptureStartFailureCode)
	}
	if err := components.Hook.Start(context.Background()); err != nil {
		t.Fatalf("retry Start() error = %v", err)
	}
	if got := health.Project(usage.AgentHealth{}).LastError; got != "" {
		t.Fatalf("last error after retry succeeded = %q, want cleared", got)
	}
	shutdownHook(t, components.Hook)
}

// worker.start 失败(与 OpenSpool 成功、随后启动失败的分支)同样代表捕获没起来,
// 必须记同一个失败码——不能只覆盖 OpenSpool 失败这一种路径。
func TestRelayCaptureStartFailureRecordedWhenWorkerStartFails(t *testing.T) {
	health := NewRuntimeHealth()
	components, err := PrepareRelayRealtime(RelayRealtimeConfig{
		OpenSequencer: func(string) (RelaySequencer, error) {
			return &relaySequencerStub{lease: realtime.RelaySequenceLease{ProducerID: "relay-p", Start: 1, End: 10}}, nil
		},
		OpenSpool: func() (RelayDurableSpool, error) { return &recordingRelaySpool{}, nil },
		Health:    health,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := components.Hook.Start(nil); err == nil {
		t.Fatal("worker start with a nil context should fail")
	}
	if got := health.Project(usage.AgentHealth{}).LastError; got != RelayCaptureStartFailureCode {
		t.Fatalf("last error after worker start failure = %q, want %q", got, RelayCaptureStartFailureCode)
	}
}
