package bridge

import (
	"context"
	"errors"

	"cursor/internal/usage"
)

// errUsageAgentRetired:后台采集器(launchd agent)已退役,用量改在桌面进程内采集。
// true 会经 Cleanup 调 installer.Install 把它装回来,所以一律拒绝;false 仍可用来卸载残留。
var errUsageAgentRetired = errors.New("后台采集器已退役，用量改由应用内采集，无需开启")

func (service *UsageService) SetUsageAgentEnabled(enabled bool) (usage.AgentControlResult, error) {
	if enabled {
		return usage.AgentControlResult{}, errUsageAgentRetired
	}
	_, err := bridgeCall(service, service.mutationTimeout, func(ctx context.Context) (struct{}, error) {
		return struct{}{}, service.agentControl.SetEnabled(ctx, enabled)
	})
	if err != nil {
		return usage.AgentControlResult{}, err
	}
	return usage.AgentControlResult{Enabled: enabled, ChangedAt: service.now().UTC()}, err
}
