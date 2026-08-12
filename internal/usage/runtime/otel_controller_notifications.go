package runtime

import "sync"

type otelControllerNotifications struct {
	mu   sync.Mutex
	tail <-chan struct{}
}

type otelControllerNotification struct {
	start, previous <-chan struct{}
	done            chan<- struct{}
	callback        func()
}

func (notifications *otelControllerNotifications) dispatchAfter(start <-chan struct{}, callback func()) {
	if callback == nil {
		return
	}
	done := make(chan struct{})
	notifications.mu.Lock()
	previous := notifications.tail
	notifications.tail = done
	notifications.mu.Unlock()
	notification := otelControllerNotification{start: start, previous: previous, done: done, callback: callback}
	go notification.run()
}

func (notification otelControllerNotification) run() {
	defer close(notification.done)
	defer func() { _ = recover() }()
	<-notification.start
	if notification.previous != nil {
		<-notification.previous
	}
	notification.callback()
}

func (controller *OTelController) queueNotification(callback func()) {
	if callback != nil {
		controller.pendingNotifications = append(controller.pendingNotifications, callback)
	}
}

func (controller *OTelController) finishOperation() {
	callbacks := controller.pendingNotifications
	controller.pendingNotifications = nil
	start := make(chan struct{})
	for _, callback := range callbacks {
		controller.notifications.dispatchAfter(start, callback)
	}
	controller.release()
	close(start)
}
