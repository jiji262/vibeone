package client

import (
	"errors"
	"testing"

	"cursor/internal/usage/overlay"
)

// fakeOTelComposer 在透传 composer 之上报告各来源的导出设置状态。
type fakeOTelComposer struct {
	passthroughClientOverlay
	active map[overlay.Source]bool
	broken map[overlay.Source]bool
}

func (composer fakeOTelComposer) ManifestActive(source overlay.Source) (bool, error) {
	if composer.broken[source] {
		return false, errors.New("模拟 manifest 读坏")
	}
	return composer.active[source], nil
}

// 用量统计写进客户端配置的导出设置也列在清单里;读坏时是「未知」。它们由用量统计自己管理,
// 全部还原不动它,所以不算待还原项,也不算启动残留。
func TestManagedFootprintReportsOTelOverlay(t *testing.T) {
	service, _ := residueTestService(t)
	service.clientOverlayState = clientOverlayState{composer: fakeOTelComposer{
		active: map[overlay.Source]bool{overlay.Claude: true},
		broken: map[overlay.Source]bool{overlay.Codex: true},
	}}

	footprint := service.GetManagedFootprint()
	if footprint.ClaudeOTel != footprintOn || footprint.CodexOTel != footprintUnknown {
		t.Fatalf("导出设置状态不对, got claude=%q codex=%q", footprint.ClaudeOTel, footprint.CodexOTel)
	}
	if footprint.Pending {
		t.Fatal("导出设置不归全部还原管,不应算待还原项")
	}
	service.CaptureLaunchResidue()
	if state := service.GetLaunchResidue().State; state != launchResidueClean {
		t.Fatalf("只有导出设置时不算启动残留, got %q", state)
	}
}

// composer 不提供只读能力(或没注入)时不报状态,而不是报「未生效」。
func TestManagedFootprintOmitsOTelWithoutReader(t *testing.T) {
	service, _ := residueTestService(t)
	if footprint := service.GetManagedFootprint(); footprint.ClaudeOTel != "" || footprint.CodexOTel != "" {
		t.Fatalf("没有只读能力时应为空, got claude=%q codex=%q", footprint.ClaudeOTel, footprint.CodexOTel)
	}
	service.clientOverlayState = clientOverlayState{}
	if footprint := service.GetManagedFootprint(); footprint.ClaudeOTel != "" || footprint.CodexOTel != "" {
		t.Fatalf("composer 没注入时应为空, got claude=%q codex=%q", footprint.ClaudeOTel, footprint.CodexOTel)
	}
}
