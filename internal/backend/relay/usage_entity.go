package relay

import (
	"bufio"
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"fmt"
	"io"
	"net/http"
	"strings"
)

type usageEntityReader struct {
	io.ReadCloser
	observer *UsageObserver
	response *http.Response
	identity relayRequestIdentity
	framer   *sseFramer
	usage    []byte
}

func captureUpstreamBody(response *http.Response, observer *UsageObserver, identity relayRequestIdentity) io.ReadCloser {
	reader := &usageEntityReader{ReadCloser: response.Body, observer: observer, response: response, identity: identity}
	if observer == nil {
		return reader
	}
	if isEventStream(response.Header.Get("Content-Type")) {
		if response.Header.Get("Content-Encoding") == "" {
			reader.framer = newSSEFramer(observer, identity, RelayUsageStageUpstreamSSEFrame)
		}
		return reader
	}
	if response.ContentLength <= maxProviderUsageBytes {
		capacity := response.ContentLength
		if capacity < 0 {
			capacity = 0
		}
		reader.usage = make([]byte, 0, capacity)
	}
	return reader
}

type usageSSEReader struct {
	io.ReadCloser
	framer *sseFramer
}

func captureDecodedSSE(body io.ReadCloser, observer *UsageObserver, identity relayRequestIdentity) io.ReadCloser {
	if observer == nil {
		return body
	}
	return &usageSSEReader{ReadCloser: body, framer: newSSEFramer(observer, identity, RelayUsageStageUpstreamSSEFrame)}
}

func (reader *usageSSEReader) Read(buffer []byte) (int, error) {
	count, err := reader.ReadCloser.Read(buffer)
	if count > 0 {
		reader.framer.Write(buffer[:count])
	}
	if err == io.EOF {
		reader.framer.Finish()
	}
	return count, err
}

func (reader *usageSSEReader) Close() error {
	reader.framer.Finish()
	return reader.ReadCloser.Close()
}

func (reader *usageEntityReader) Read(buffer []byte) (int, error) {
	count, err := reader.ReadCloser.Read(buffer)
	if count > 0 && reader.observer != nil {
		chunk := buffer[:count]
		reader.observer.ObserveUpstreamResponseEntity(observationForResponse(reader.response, chunk, reader.identity))
		if reader.framer != nil {
			reader.framer.Write(chunk)
		}
		if reader.usage != nil && len(reader.usage)+count <= maxProviderUsageBytes {
			reader.usage = append(reader.usage, chunk...)
		} else {
			reader.usage = nil
		}
	}
	if err == io.EOF {
		reader.finish()
	}
	return count, err
}

func (reader *usageEntityReader) Close() error {
	reader.finish()
	return reader.ReadCloser.Close()
}

func (reader *usageEntityReader) finish() {
	if reader.framer != nil {
		reader.framer.Finish()
		reader.framer = nil
	}
	if len(reader.usage) != 0 {
		if payload, ok := decodeProviderUsageBody(reader.usage, reader.response.Header.Get("Content-Encoding")); ok {
			reader.observer.observeProviderPayload(reader.identity, payload)
		}
		reader.usage = nil
	}
}

func decodeProviderUsageBody(body []byte, encoding string) ([]byte, bool) {
	reader := io.Reader(bytes.NewReader(body))
	var closer io.Closer
	switch strings.ToLower(strings.TrimSpace(encoding)) {
	case "", "identity":
	case "gzip":
		decoded, err := gzip.NewReader(reader)
		if err != nil {
			return nil, false
		}
		reader, closer = decoded, decoded
	case "deflate":
		decoded, err := newDeflateReader(reader)
		if err != nil {
			return nil, false
		}
		reader, closer = decoded, decoded
	default:
		return nil, false
	}
	if closer != nil {
		defer closer.Close()
	}
	decoded, err := io.ReadAll(io.LimitReader(reader, maxProviderUsageBytes+1))
	return decoded, err == nil && len(decoded) <= maxProviderUsageBytes
}

func decodeResponseBody(response *http.Response) (io.ReadCloser, error) {
	switch strings.ToLower(strings.TrimSpace(response.Header.Get("Content-Encoding"))) {
	case "", "identity":
		return response.Body, nil
	case "gzip":
		decoded, err := gzip.NewReader(response.Body)
		if err != nil {
			return nil, err
		}
		return &combinedReadCloser{Reader: decoded, closers: []io.Closer{decoded, response.Body}}, nil
	case "deflate":
		decoded, err := newDeflateReader(response.Body)
		if err != nil {
			return nil, err
		}
		return &combinedReadCloser{Reader: decoded, closers: []io.Closer{decoded, response.Body}}, nil
	default:
		return nil, fmt.Errorf("unsupported upstream content encoding %q", response.Header.Get("Content-Encoding"))
	}
}

func newDeflateReader(source io.Reader) (io.ReadCloser, error) {
	buffered := bufio.NewReader(source)
	prefix, err := buffered.Peek(2)
	if err != nil {
		return nil, err
	}
	if prefix[0]&0x0f == 8 && (uint16(prefix[0])<<8|uint16(prefix[1]))%31 == 0 {
		return zlib.NewReader(buffered)
	}
	return flate.NewReader(buffered), nil
}

type combinedReadCloser struct {
	io.Reader
	closers []io.Closer
}

func (reader *combinedReadCloser) Close() error {
	var result error
	for _, closer := range reader.closers {
		if err := closer.Close(); err != nil && result == nil {
			result = err
		}
	}
	return result
}
