package bridge

import (
	"context"
	"fmt"
	"time"

	"cursor/internal/usage/agent"
)

const (
	bridgeCursorMaxBytes   = 128
	defaultEventRetryDelay = 250 * time.Millisecond
	bridgeEventWatchSlack  = 5 * time.Second
)

type eventPumpOptions struct {
	loadCursor  func() (string, error)
	storeCursor func(string) error
	retryDelay  time.Duration
	wait        time.Duration
}

type bridgeBatchCursor struct {
	raw    string
	parsed int64
}

func applyEventPumpDefaults(options eventPumpOptions) eventPumpOptions {
	if options.loadCursor == nil {
		options.loadCursor = loadBridgeCursor
	}
	if options.storeCursor == nil {
		options.storeCursor = storeBridgeCursor
	}
	options.retryDelay = boundedDuration(options.retryDelay, defaultEventRetryDelay, time.Second)
	options.wait = boundedDuration(options.wait, agent.MaxEventWait, agent.MaxEventWait)
	return options
}

func (service *UsageService) pumpUsageEvents() {
	cursor, err := service.loadUsageEventCursor()
	for err == nil && service.parent.Err() == nil {
		batch, watchErr := service.watchUsageEvents(cursor)
		if watchErr != nil {
			if !service.retryUsageEvents() {
				return
			}
			continue
		}
		cursor, err = service.deliverUsageEventBatch(cursor, batch)
		if err != nil {
			if !service.retryUsageEvents() {
				return
			}
			err = nil
		}
	}
}

func (service *UsageService) watchUsageEvents(cursor string) (agent.EventBatch, error) {
	ctx, cancel := context.WithTimeout(service.parent, service.events.wait+bridgeEventWatchSlack)
	defer cancel()
	return service.client.WatchUsageEvents(ctx, cursor, service.events.wait)
}

func (service *UsageService) loadUsageEventCursor() (string, error) {
	for {
		cursor, err := service.events.loadCursor()
		if err == nil || !service.retryUsageEvents() {
			return cursor, err
		}
	}
}

func (service *UsageService) retryUsageEvents() bool {
	timer := time.NewTimer(service.events.retryDelay)
	defer timer.Stop()
	select {
	case <-service.parent.Done():
		return false
	case <-timer.C:
		return true
	}
}

func (service *UsageService) deliverUsageEventBatch(cursor string, batch agent.EventBatch) (string, error) {
	current, err := parseBridgeCursor(cursor)
	if err != nil {
		return cursor, err
	}
	state := bridgeBatchCursor{raw: cursor, parsed: current}
	if batch.Reset {
		if err := service.events.storeCursor("0"); err != nil {
			return cursor, err
		}
		state = bridgeBatchCursor{raw: "0"}
	}
	for _, event := range batch.Events {
		if err := service.deliverUsageEvent(&state, event); err != nil {
			return state.raw, err
		}
	}
	if batch.Cursor != state.raw {
		return state.raw, fmt.Errorf("usage event batch cursor mismatch")
	}
	return state.raw, nil
}

func (service *UsageService) deliverUsageEvent(state *bridgeBatchCursor, event agent.UsageEvent) error {
	next, err := parseBridgeCursor(event.Cursor)
	if err != nil || next <= state.parsed {
		return fmt.Errorf("usage event cursor is not increasing")
	}
	payload, forward, payloadErr := bridgeEventPayload(event)
	if payloadErr != nil && !consumeUnrecognizedUsageEvent(event.Name) {
		return payloadErr
	}
	if payloadErr == nil && forward {
		if err := service.emitUsageEvent(event.Name, payload); err != nil {
			return err
		}
	}
	if err := service.events.storeCursor(event.Cursor); err != nil {
		return err
	}
	state.raw, state.parsed = event.Cursor, next
	return nil
}

func (service *UsageService) emitUsageEvent(name string, payload any) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("emit usage event")
		}
	}()
	_ = service.emitter.Emit(name, payload)
	return nil
}
