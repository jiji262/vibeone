package app

import (
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// 只用于「必须完成」:到点还没完成就是卡死了,不是慢。
const eventHangGuard = 10 * time.Second

// 框架在一个进程里只能建一个应用,这里的用例共用一个。
var eventTestApp = sync.OnceValue(func() *application.App {
	return application.New(application.Options{Logger: slog.New(slog.DiscardHandler), Transport: newEventTransport()})
})

// probeWindow 只认发事件这一个方法,别的方法都不会被调到。同一个进程里别处发的事件不理会。
type probeWindow struct {
	application.Window
	id      uint
	receive func(*application.CustomEvent)
}

func (window *probeWindow) ID() uint { return window.id }
func (window *probeWindow) DispatchWailsEvent(event *application.CustomEvent) {
	if strings.HasPrefix(event.Name, "probe:") {
		window.receive(event)
	}
}

func addProbeWindow(t *testing.T, id uint, receive func(*application.CustomEvent)) {
	t.Helper()
	windows := eventTestApp().Window
	windows.Add(&probeWindow{id: id, receive: receive})
	t.Cleanup(func() { windows.Remove(id) })
}

// 真窗口收事件要等主线程执行,而退出时主线程正等着拿窗口锁的写锁。发的时候还占着这把锁,两边就互等到底。
// 这里在收事件的当口去拿同一把写锁(Remove),拿得到才说明发之前已经放开;拿不到就到点放手,好让用例失败而不是卡住。
func TestEventsAreSentWithTheWindowLockReleased(t *testing.T) {
	const receiving, closing = 9001, 9002
	windows := eventTestApp().Window
	windows.Add(&probeWindow{id: closing, receive: func(*application.CustomEvent) {}})
	released := make(chan bool, 1)
	addProbeWindow(t, receiving, func(*application.CustomEvent) {
		removed := make(chan struct{})
		go func() {
			windows.Remove(closing)
			close(removed)
		}()
		select {
		case <-removed:
			released <- true
		case <-time.After(eventHangGuard):
			released <- false
		}
	})
	eventTestApp().Event.Emit("probe:lock")
	select {
	case ok := <-released:
		if !ok {
			t.Fatal("发事件时还占着窗口锁:扫描中退出会卡住关不掉")
		}
	case <-time.After(2 * eventHangGuard):
		t.Fatal("事件没有发到窗口")
	}
}

func TestEventsReachEveryWindowUntilCancelled(t *testing.T) {
	var received atomic.Int32
	count := func(*application.CustomEvent) { received.Add(1) }
	addProbeWindow(t, 9011, count)
	addProbeWindow(t, 9012, count)
	transport := newEventTransport()
	transport.DispatchWailsEvent(&application.CustomEvent{Name: "probe:all"})
	if got := received.Load(); got != 2 {
		t.Fatalf("两个窗口里有 %d 个收到事件", got)
	}
	cancel := func(event *application.CustomEvent) {
		received.Add(1)
		event.Cancel()
	}
	received.Store(0)
	addProbeWindow(t, 9011, cancel)
	addProbeWindow(t, 9012, cancel)
	transport.DispatchWailsEvent(&application.CustomEvent{Name: "probe:cancel"})
	if got := received.Load(); got != 1 {
		t.Fatalf("取消以后还在往下发:%d 个窗口收到", got)
	}
}

func TestDesktopUsesTheEventTransport(t *testing.T) {
	transport := newEventTransport()
	resources := EmbeddedResources{Assets: fstest.MapFS{"index.html": {Data: []byte("probe")}}}
	if options := desktopOptions(resources, &desktopApplication{}, transport); options.Transport != transport {
		t.Fatalf("应用没有用上自己的传输:%v", options.Transport)
	}
}
