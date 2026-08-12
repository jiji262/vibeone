package relay

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"strconv"
	"time"

	"cursor/internal/usage/realtime"
)

const maxWebSocketFrameBytes = 64 << 20

type rawWebSocketFrame struct {
	raw     []byte
	payload []byte
	opcode  byte
	close   bool
}

type webSocketProxy struct {
	client       net.Conn
	clientReader *bufio.Reader
	upstream     io.ReadWriteCloser
	observer     *UsageObserver
	identity     relayRequestIdentity
}

type webSocketDirection struct {
	destination io.Writer
	source      *bufio.Reader
	observer    *UsageObserver
	identity    relayRequestIdentity
	stage       RelayUsageStage
}

func proxyWebSocketFrames(proxy webSocketProxy) {
	done := make(chan struct{}, 2)
	go func() {
		copyWebSocketDirection(webSocketDirection{destination: proxy.upstream, source: proxy.clientReader,
			observer: proxy.observer, identity: proxy.identity, stage: RelayUsageStageWebSocketClientFrame})
		done <- struct{}{}
	}()
	go func() {
		copyWebSocketDirection(webSocketDirection{destination: proxy.client, source: bufio.NewReader(proxy.upstream),
			observer: proxy.observer, identity: proxy.identity, stage: RelayUsageStageWebSocketUpstreamFrame})
		done <- struct{}{}
	}()
	<-done
	_ = proxy.client.Close()
	_ = proxy.upstream.Close()
	<-done
}

func copyWebSocketDirection(direction webSocketDirection) {
	for {
		frame, err := readRawWebSocketFrame(direction.source)
		if err != nil {
			return
		}
		if _, err := direction.destination.Write(frame.raw); err != nil {
			return
		}
		if direction.observer != nil {
			direction.observer.observeWebSocketFrame(direction.stage, direction.identity, frame)
		}
	}
}

func readRawWebSocketFrame(reader *bufio.Reader) (rawWebSocketFrame, error) {
	header := make([]byte, 2)
	if _, err := io.ReadFull(reader, header); err != nil {
		return rawWebSocketFrame{}, err
	}
	length, extended, err := webSocketPayloadLength(reader, header[1])
	if err != nil {
		return rawWebSocketFrame{}, err
	}
	mask := make([]byte, 0, 4)
	if header[1]&0x80 != 0 {
		mask = make([]byte, 4)
		if _, err := io.ReadFull(reader, mask); err != nil {
			return rawWebSocketFrame{}, err
		}
	}
	payload := make([]byte, length)
	if _, err := io.ReadFull(reader, payload); err != nil {
		return rawWebSocketFrame{}, err
	}
	raw := append(append(append([]byte{}, header...), extended...), mask...)
	raw = append(raw, payload...)
	decoded := bytes.Clone(payload)
	for index := range decoded {
		if len(mask) != 0 {
			decoded[index] ^= mask[index%4]
		}
	}
	opcode := header[0] & 0x0f
	return rawWebSocketFrame{raw: raw, payload: decoded, opcode: opcode, close: opcode == 8}, nil
}

func webSocketPayloadLength(reader io.Reader, second byte) (int, []byte, error) {
	length := uint64(second & 0x7f)
	extended := []byte(nil)
	if length == 126 {
		extended = make([]byte, 2)
	} else if length == 127 {
		extended = make([]byte, 8)
	}
	if len(extended) != 0 {
		if _, err := io.ReadFull(reader, extended); err != nil {
			return 0, nil, err
		}
		if len(extended) == 2 {
			length = uint64(binary.BigEndian.Uint16(extended))
		} else {
			length = binary.BigEndian.Uint64(extended)
		}
	}
	if length > maxWebSocketFrameBytes {
		return 0, nil, fmt.Errorf("WebSocket frame exceeds %d bytes", maxWebSocketFrameBytes)
	}
	return int(length), extended, nil
}

func (observer *UsageObserver) observeWebSocketFrame(stage RelayUsageStage, identity relayRequestIdentity, frame rawWebSocketFrame) {
	sequence, ok := observer.takeSequence()
	occurredAt := time.Now().UTC()
	if !ok {
		observer.recordSequenceLeaseExhausted(occurredAt)
		return
	}
	observation := RelayUsageObservation{SessionID: identity.sessionID, RequestID: identity.requestID,
		AttemptID: identity.attemptID, Body: frame.raw, ContentType: "application/websocket"}
	metadata := observer.buildEnvelopeMetadata(stage, sequence, occurredAt, observation)
	observer.queue.TrySubmitFactory(metadata, func() realtime.CaptureEnvelope {
		envelope := ownRelayUsageEvidence(metadata, observation)
		envelope.Records = []realtime.SemanticRecord{{Kind: string(stage), SessionID: identity.sessionID,
			RequestID: identity.requestID, AttemptID: identity.attemptID, OccurredAt: occurredAt,
			Attributes: map[string]string{"websocket.opcode": strconv.Itoa(int(frame.opcode)),
				"websocket.close": strconv.FormatBool(frame.close), "websocket.payload_bytes": strconv.Itoa(len(frame.payload))}}}
		return envelope
	})
}
