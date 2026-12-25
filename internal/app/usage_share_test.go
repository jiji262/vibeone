package app

import (
	"context"
	"errors"
	"testing"

	"cursor/internal/bridge"
	"cursor/internal/sharelink"
)

// shareStub 只记下停的时候事件上下文还在不在,不碰真的 cloudflared。
type shareStub struct {
	ctx       context.Context
	stops     int
	ctxAtStop error
}

func (*shareStub) Publish(sharelink.Page) (sharelink.Status, error) { return sharelink.Status{}, nil }
func (*shareStub) Status() sharelink.Status {
	return sharelink.Status{State: sharelink.StateOpen, URL: "https://a-b.trycloudflare.com/x"}
}
func (stub *shareStub) Stop() sharelink.Status {
	stub.stops++
	stub.ctxAtStop = stub.ctx.Err()
	return sharelink.Status{}
}

func desktopWithShare(t *testing.T) (*DesktopUsage, *desktopHookStub, *shareStub) {
	t.Helper()
	desktop, hook, _ := desktopUsageForLifecycleTest(t)
	stub := &shareStub{}
	desktop.newShare = func(ctx context.Context) bridge.AnnualSharer {
		stub.ctx = ctx
		return stub
	}
	return desktop, hook, stub
}

func TestQuittingStopsTheAnnualShareAndWaitsForIt(t *testing.T) {
	desktop, _, stub := desktopWithShare(t)
	service, err := desktop.BindUsageService(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := service.GetUsageAnnualShare(); got.State != sharelink.StateOpen {
		t.Fatalf("界面看到的不是应用管着的那条链接: %+v", got)
	}
	if err := desktop.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if stub.stops != 1 || stub.ctxAtStop != nil {
		t.Fatalf("停了 %d 次, 停的时候上下文 = %v", stub.stops, stub.ctxAtStop)
	}
	if stub.ctx.Err() == nil {
		t.Fatal("退出以后上下文还活着,晚到的分享请求会再开一条链接")
	}
}

func TestAnnualShareStopsEvenWhenTheRestOfShutdownFails(t *testing.T) {
	desktop, hook, stub := desktopWithShare(t)
	if _, err := desktop.BindUsageService(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if err := desktop.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	hook.shutdownErr = errors.New("relay drain failed")
	if err := desktop.Shutdown(context.Background()); !errors.Is(err, hook.shutdownErr) || stub.stops != 1 {
		t.Fatalf("Shutdown() = %v, 停了 %d 次", err, stub.stops)
	}
}

func TestQuittingBeforeTheUsageServiceIsBoundIsFine(t *testing.T) {
	desktop, _, stub := desktopWithShare(t)
	if err := desktop.Shutdown(context.Background()); err != nil || stub.stops != 0 {
		t.Fatalf("Shutdown() = %v, 停了 %d 次", err, stub.stops)
	}
}
