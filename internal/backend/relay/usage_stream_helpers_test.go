package relay

import (
	"bytes"
	"compress/gzip"
	"context"
	"testing"
	"time"

	"cursor/internal/usage/realtime"
)

func observedClaudeHost(t *testing.T, upstreamURL string, capacity int) (*Host, *realtime.RelayQueue) {
	t.Helper()
	host := bindClaudeFixture(t, upstreamURL)
	return host, attachObserver(t, host, capacity)
}

func attachObserver(t *testing.T, host *Host, capacity int) *realtime.RelayQueue {
	t.Helper()
	queue := realtime.NewRelayQueue(capacity)
	observer := mustUsageObserver(t, queue, UsageSequenceLease{ProducerID: "relay-test", Start: 1, End: uint64(capacity)})
	host.SetUsageObserver(observer)
	return queue
}

func gzipBytes(t *testing.T, payload []byte) []byte {
	var buffer bytes.Buffer
	writer := gzip.NewWriter(&buffer)
	if _, err := writer.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func receiveAvailable(t *testing.T, queue *realtime.RelayQueue, minimum int) []realtime.CaptureEnvelope {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	var result []realtime.CaptureEnvelope
	for {
		event, err := queue.Receive(ctx)
		if err != nil {
			if len(result) < minimum {
				t.Fatalf("received %d events, want at least %d", len(result), minimum)
			}
			return result
		}
		result = append(result, event)
	}
}

type stageBodyExpectation struct {
	stage    RelayUsageStage
	body     []byte
	encoding string
}

func assertStageBody(t *testing.T, events []realtime.CaptureEnvelope, expected stageBodyExpectation) {
	t.Helper()
	for _, event := range events {
		if event.Kind == string(expected.stage) {
			if !bytes.Equal(event.Payload, expected.body) || event.ContentEncoding != expected.encoding {
				t.Fatalf("%s body/encoding = %x/%q", expected.stage, event.Payload, event.ContentEncoding)
			}
			return
		}
	}
	t.Fatalf("stage %s not captured: %#v", expected.stage, events)
}

func payloadsForKind(events []realtime.CaptureEnvelope, kind string) [][]byte {
	result := make([][]byte, 0)
	for _, event := range events {
		if event.Kind == kind {
			result = append(result, event.Payload)
		}
	}
	return result
}

func assertPayloads(t *testing.T, got, want [][]byte) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("payload count = %d, want %d: %q", len(got), len(want), got)
	}
	for index := range want {
		if !bytes.Equal(got[index], want[index]) {
			t.Fatalf("payload[%d] = %q, want %q", index, got[index], want[index])
		}
	}
}
