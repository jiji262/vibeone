package app

import "github.com/wailsapp/wails/v3/pkg/application"

// eventTransport 就是框架默认的传输,只换掉「把事件发给各个窗口」这一步。
//
// wails alpha.74 发事件时一直占着窗口锁,而每发一个窗口都要等主线程执行;退出时主线程正等着这把锁,
// 两边互等,应用就再也关不掉。扫描时每秒左右发一次进度,所以扫描中退出最容易撞上。
// 这里先取一份窗口列表(取完锁就放开)再发,与上游的修法相同(wailsapp/wails#5107,v3.0.0 已带);
// 框架升到带这个修复的版本以后,这个文件可以整个删掉。
type eventTransport struct {
	*application.HTTPTransport
}

// 传输自己会发事件时,框架就不再用自带的那个。
var _ application.WailsEventListener = (*eventTransport)(nil)

func newEventTransport() *eventTransport {
	return &eventTransport{HTTPTransport: application.NewHTTPTransport()}
}

// DispatchWailsEvent 由框架在每次发事件时调用,一次一个 goroutine。
func (*eventTransport) DispatchWailsEvent(event *application.CustomEvent) {
	for _, window := range application.Get().Window.GetAll() {
		if event.IsCancelled() {
			return
		}
		window.DispatchWailsEvent(event)
	}
}
