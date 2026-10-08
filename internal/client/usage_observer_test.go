package client

import (
	"bytes"
	"context"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"cursor/internal/backend/relay"
	serverconfig "cursor/internal/backend/server/config"
	"cursor/internal/usage/realtime"
)

func TestAttachUsageObserverReachesLazilyCreatedRelayHost(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	store := serverconfig.NewStore(filepath.Join(dir, "config.yaml"), dir)
	cfg := serverconfig.DefaultConfig()
	cfg.BackendListenAddr = freeListenAddr(t)
	cfg.RelayListenAddr = freeListenAddr(t)
	if _, err := store.Save(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	queue := realtime.NewRelayQueue(8)
	observer, err := relay.NewUsageObserver(queue, relay.UsageSequenceLease{
		ProducerID: "client-option", Start: 1, End: 8,
	})
	if err != nil {
		t.Fatal(err)
	}
	service := &ProxyService{store: store}
	AttachUsageObserver(observer)(service)
	if err := service.ensureRelayHost(); err != nil {
		t.Fatal(err)
	}
	// ensureRelayHost 顺带经 ensureBackendHost 建了真实 backend host,它的 history 维护写的是上面的临时 HOME。
	stopBackendHostAtCleanup(t, service.backendHost)
	if err := service.relayHost.Start(); err != nil {
		t.Fatal(err)
	}
	defer service.relayHost.Stop(context.Background())
	requestCtx, cancelRequest := context.WithCancel(context.Background())
	request, err := http.NewRequestWithContext(requestCtx, http.MethodPost,
		service.relayHost.BaseURL()+"/claude/v1/messages",
		bytes.NewBufferString(`{"model":"vibeone-tier-default"}`))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	responseDone := make(chan *http.Response, 1)
	go func() {
		response, _ := http.DefaultClient.Do(request)
		responseDone <- response
	}()
	receiveCtx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	envelope, err := queue.Receive(receiveCtx)
	cancelRequest()
	select {
	case response := <-responseDone:
		if response != nil {
			response.Body.Close()
		}
	case <-time.After(time.Second):
		t.Fatal("relay request did not stop after cancellation")
	}
	if err != nil {
		t.Fatal(err)
	}
	if envelope.Kind != string(relay.RelayUsageStageClientRequest) || envelope.ProducerID != "client-option" {
		t.Fatalf("relay usage envelope = %+v", envelope)
	}
}

func TestUsageObserverConstructorOptionKeepsRelayLazy(t *testing.T) {
	queue := realtime.NewRelayQueue(1)
	observer, err := relay.NewUsageObserver(queue, relay.UsageSequenceLease{ProducerID: "constructor", Start: 1, End: 1})
	if err != nil {
		t.Fatal(err)
	}
	service := &ProxyService{}
	AttachUsageObserver(observer)(service)
	if service.usageObserver != observer || service.relayHost != nil {
		t.Fatalf("constructor observer/lazy host = %p/%v", service.usageObserver, service.relayHost)
	}
}
