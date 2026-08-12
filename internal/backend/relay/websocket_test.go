package relay

import (
	"bufio"
	"bytes"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"cursor/internal/usage/realtime"
)

func TestWebSocketRelayPreservesHandshakeAndBidirectionalFrames(t *testing.T) {
	clientFrame := maskedWebSocketFrame(1, []byte("from-client"))
	clientClose := maskedWebSocketFrame(8, []byte{0x03, 0xe8})
	serverFrame := plainWebSocketFrame(1, []byte("from-server"))
	serverClose := plainWebSocketFrame(8, []byte{0x03, 0xe8})
	upstreamFrames := make(chan []byte, 2)
	upstream := newWebSocketUpstream(t, serverFrame, serverClose, upstreamFrames)
	defer upstream.Close()

	host, queue := observedClaudeHost(t, upstream.URL, 32)
	relayServer := httptest.NewServer(host.mux)
	defer relayServer.Close()
	connection := dialWebSocketRelay(t, relayServer.URL, clientFrame)
	defer connection.Close()
	reader := bufio.NewReader(connection)
	readUpgradeResponse(t, reader)
	serverGot, err := readRawWebSocketFrame(reader)
	if err != nil || !bytes.Equal(serverGot.raw, serverFrame) {
		t.Fatalf("server frame = %x err=%v, want %x", serverGot.raw, err, serverFrame)
	}
	if got := <-upstreamFrames; !bytes.Equal(got, clientFrame) {
		t.Fatalf("upstream client frame = %x, want %x", got, clientFrame)
	}
	if _, err := readRawWebSocketFrame(reader); err != nil {
		t.Fatal(err)
	}
	_, _ = connection.Write(clientClose)
	if got := <-upstreamFrames; !bytes.Equal(got, clientClose) {
		t.Fatalf("upstream client close = %x, want %x", got, clientClose)
	}

	events := receiveAvailable(t, queue, 10)
	assertCapturedKindBody(t, events, capturedFrameExpectation{stage: RelayUsageStageWebSocketClientFrame, body: clientFrame})
	assertCapturedKindBody(t, events, capturedFrameExpectation{stage: RelayUsageStageWebSocketClientFrame, body: clientClose})
	assertCapturedKindBody(t, events, capturedFrameExpectation{stage: RelayUsageStageWebSocketUpstreamFrame, body: serverFrame})
	assertCapturedKindBody(t, events, capturedFrameExpectation{stage: RelayUsageStageWebSocketUpstreamFrame, body: serverClose})
	assertCapturedKind(t, events, RelayUsageStageWebSocketUpstreamHandshake)
	assertCapturedKind(t, events, RelayUsageStageWebSocketDownstreamHandshake)
	assertWebSocketMetadata(t, events)
}

func newWebSocketUpstream(t *testing.T, textFrame, closeFrame []byte, received chan<- []byte) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Upgrade") != "websocket" || request.Header.Get("Authorization") != "Bearer sk-upstream" {
			t.Errorf("upstream handshake headers = %#v", request.Header)
		}
		connection, buffered, err := writer.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer connection.Close()
		_, _ = buffered.WriteString("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nX-Upstream: yes\r\n\r\n")
		_ = buffered.Flush()
		_, _ = connection.Write(textFrame)
		for index := 0; index < 2; index++ {
			frame, readErr := readRawWebSocketFrame(buffered.Reader)
			if readErr != nil {
				t.Error(readErr)
				return
			}
			received <- frame.raw
			if index == 0 {
				_, _ = connection.Write(closeFrame)
			}
		}
	}))
}

func assertWebSocketMetadata(t *testing.T, events []realtime.CaptureEnvelope) {
	t.Helper()
	for _, event := range events {
		if event.Kind != string(RelayUsageStageWebSocketClientFrame) || len(event.Records) == 0 {
			continue
		}
		attributes := event.Records[0].Attributes
		if attributes["websocket.opcode"] != "1" || attributes["websocket.close"] != "false" || attributes["websocket.payload_bytes"] != "11" {
			t.Fatalf("websocket metadata = %#v", attributes)
		}
		return
	}
	t.Fatal("websocket semantic metadata missing")
}

func TestWebSocketFrameParserPreservesMaskedOpcodePayloadAndClose(t *testing.T) {
	raw := maskedWebSocketFrame(2, []byte{1, 2, 3})
	frame, err := readRawWebSocketFrame(bufio.NewReader(bytes.NewReader(raw)))
	if err != nil {
		t.Fatal(err)
	}
	if frame.opcode != 2 || !bytes.Equal(frame.payload, []byte{1, 2, 3}) || !bytes.Equal(frame.raw, raw) {
		t.Fatalf("decoded frame = %#v", frame)
	}
	closeRaw := plainWebSocketFrame(8, nil)
	closeValue, err := readRawWebSocketFrame(bufio.NewReader(bytes.NewReader(closeRaw)))
	if err != nil || !closeValue.close {
		t.Fatalf("close frame = %#v err=%v", closeValue, err)
	}
}

func TestWebSocketHeadersPreserveUpgradeAndStripOtherHopHeaders(t *testing.T) {
	source := http.Header{
		"Connection": {"keep-alive, Upgrade"}, "Upgrade": {"websocket"},
		"Proxy-Authorization": {"secret"}, "Keep-Alive": {"timeout=5"}, "X-Test": {"ok"},
	}
	destination := make(http.Header)
	copyWebSocketHeaders(destination, source)
	if destination.Get("Upgrade") != "websocket" || !headerHasToken(destination, "Connection", "upgrade") {
		t.Fatalf("upgrade headers = %#v", destination)
	}
	if destination.Get("Proxy-Authorization") != "" || destination.Get("Keep-Alive") != "" || destination.Get("X-Test") != "ok" {
		t.Fatalf("forwarded headers = %#v", destination)
	}
}

func dialWebSocketRelay(t *testing.T, relayURL string, firstFrame []byte) net.Conn {
	t.Helper()
	parsed, err := url.Parse(relayURL)
	if err != nil {
		t.Fatal(err)
	}
	connection, err := net.DialTimeout("tcp", parsed.Host, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	request := "GET /claude/v1/messages HTTP/1.1\r\nHost: " + parsed.Host +
		"\r\nConnection: keep-alive, Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nSec-WebSocket-Version: 13\r\nAuthorization: Bearer placeholder\r\n\r\n"
	if _, err := connection.Write(append([]byte(request), firstFrame...)); err != nil {
		connection.Close()
		t.Fatal(err)
	}
	return connection
}

func readUpgradeResponse(t *testing.T, reader *bufio.Reader) {
	t.Helper()
	status, err := reader.ReadString('\n')
	if err != nil || !strings.Contains(status, "101") {
		t.Fatalf("upgrade status = %q err=%v", status, err)
	}
	for {
		line, readErr := reader.ReadString('\n')
		if readErr != nil {
			t.Fatal(readErr)
		}
		if line == "\r\n" {
			return
		}
	}
}

func maskedWebSocketFrame(opcode byte, payload []byte) []byte {
	mask := []byte{1, 2, 3, 4}
	raw := []byte{0x80 | opcode, 0x80 | byte(len(payload))}
	raw = append(raw, mask...)
	for index, value := range payload {
		raw = append(raw, value^mask[index%len(mask)])
	}
	return raw
}

func plainWebSocketFrame(opcode byte, payload []byte) []byte {
	return append([]byte{0x80 | opcode, byte(len(payload))}, payload...)
}

func assertCapturedKind(t *testing.T, events []realtime.CaptureEnvelope, stage RelayUsageStage) {
	t.Helper()
	for _, event := range events {
		if event.Kind == string(stage) {
			return
		}
	}
	t.Fatalf("stage %s missing", stage)
}

type capturedFrameExpectation struct {
	stage RelayUsageStage
	body  []byte
}

func assertCapturedKindBody(t *testing.T, events []realtime.CaptureEnvelope, expected capturedFrameExpectation) {
	t.Helper()
	for _, event := range events {
		if event.Kind == string(expected.stage) && bytes.Equal(event.Payload, expected.body) {
			return
		}
	}
	t.Fatalf("stage %s body %x missing from %#v", expected.stage, expected.body, events)
}
