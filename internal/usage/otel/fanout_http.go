package otel

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net/http"
	"strings"

	"cursor/internal/usage/realtime"
)

func (worker *Fanout) deliverHTTP(ctx context.Context, record realtime.FanoutRecord) error {
	request, err := worker.httpRequest(ctx, record)
	if err != nil {
		return err
	}
	tlsConfig, err := fanoutTLSConfig(record.TLS)
	if err != nil {
		return err
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DisableCompression = true
	transport.TLSClientConfig = tlsConfig
	client := &http.Client{
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	response, err := client.Do(request)
	if err != nil {
		return fmt.Errorf("fanout HTTP transport: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("fanout HTTP status %d", response.StatusCode)
	}
	return nil
}

func (worker *Fanout) httpRequest(ctx context.Context, record realtime.FanoutRecord) (*http.Request, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, record.Endpoint, bytes.NewReader(record.Body))
	if err != nil {
		return nil, fmt.Errorf("create fanout HTTP request: %w", err)
	}
	request.Header = record.Headers.Clone()
	if request.Header == nil {
		request.Header = make(http.Header)
	}
	removeFanoutToken(request.Header, worker.tokenHeaders)
	setFanoutHeader(request.Header, FanoutHopHeader, "1")
	if record.ContentType != "" {
		setFanoutHeader(request.Header, "Content-Type", record.ContentType)
	}
	if record.ContentEncoding != "" {
		setFanoutHeader(request.Header, "Content-Encoding", record.ContentEncoding)
	}
	if originalHost := request.Header.Get("Host"); originalHost != "" {
		request.Host = originalHost
		request.Header.Del("Host")
	}
	return request, nil
}

func setFanoutHeader(headers http.Header, name, value string) {
	for key := range headers {
		if strings.EqualFold(key, name) {
			delete(headers, key)
		}
	}
	headers.Set(name, value)
}

func removeFanoutToken(headers http.Header, tokenHeaders []string) {
	for key := range headers {
		for _, name := range tokenHeaders {
			if strings.EqualFold(key, name) {
				delete(headers, key)
				break
			}
		}
	}
}

func fanoutTLSConfig(snapshot realtime.TLSSnapshot) (*tls.Config, error) {
	roots, err := x509.SystemCertPool()
	if err != nil || roots == nil {
		roots = x509.NewCertPool()
	}
	if len(snapshot.CABundle) > 0 && !roots.AppendCertsFromPEM(snapshot.CABundle) {
		return nil, fmt.Errorf("parse fanout CA bundle")
	}
	config := &tls.Config{
		RootCAs: roots, ServerName: snapshot.ServerName,
		InsecureSkipVerify: snapshot.InsecureSkipVerify, // snapshot preserves the original exporter policy.
	}
	if len(snapshot.ClientCert) == 0 && len(snapshot.ClientKey) == 0 {
		return config, nil
	}
	if len(snapshot.ClientCert) == 0 || len(snapshot.ClientKey) == 0 {
		return nil, fmt.Errorf("fanout client TLS certificate and key must both be present")
	}
	certificate, err := tls.X509KeyPair(snapshot.ClientCert, snapshot.ClientKey)
	if err != nil {
		return nil, fmt.Errorf("parse fanout client TLS certificate: %w", err)
	}
	config.Certificates = []tls.Certificate{certificate}
	return config, nil
}
