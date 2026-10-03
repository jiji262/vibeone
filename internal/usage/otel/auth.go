package otel

import (
	"context"
	"crypto/subtle"
	"fmt"
	"net/http"
	"strings"

	"cursor/internal/usage/overlay"
)

type authenticatedSourceKey struct{}

func contextWithAuthenticatedSource(ctx context.Context, source overlay.Source) context.Context {
	if source != overlay.Claude && source != overlay.Codex {
		return ctx
	}
	return context.WithValue(ctx, authenticatedSourceKey{}, source)
}

func authenticatedSource(ctx context.Context) overlay.Source {
	source, _ := ctx.Value(authenticatedSourceKey{}).(overlay.Source)
	return source
}

func (receiver *Receiver) authenticate(header http.Header) (overlay.Source, bool) {
	matched := make(map[overlay.Source]struct{}, 2)
	shared := false
	for _, candidate := range authenticationCandidates(header, receiver.config.TokenHeader) {
		source, ok := receiver.matchAuthenticationToken(candidate)
		if !ok {
			continue
		}
		if source == "" {
			shared = true
		} else {
			matched[source] = struct{}{}
		}
	}
	if len(matched) > 1 {
		return "", false
	}
	for source := range matched {
		return source, true
	}
	return "", shared
}

func authenticationCandidates(header http.Header, tokenHeader string) []string {
	var result []string
	if tokenHeader != "" {
		result = append(result, header.Values(tokenHeader)...)
	}
	for _, value := range header.Values("Authorization") {
		parts := strings.Fields(value)
		if len(parts) == 2 && strings.EqualFold(parts[0], "Bearer") {
			result = append(result, parts[1])
		}
	}
	return result
}

func (receiver *Receiver) matchAuthenticationToken(provided string) (overlay.Source, bool) {
	var matched overlay.Source
	count := 0
	for _, source := range []overlay.Source{overlay.Claude, overlay.Codex} {
		if constantTokenMatch(provided, receiver.config.SourceTokens[source]) {
			matched, count = source, count+1
		}
	}
	if count == 1 {
		return matched, true
	}
	if count > 1 {
		return "", false
	}
	return "", constantTokenMatch(provided, receiver.config.Token)
}

func constantTokenMatch(provided, expected string) bool {
	return expected != "" && subtle.ConstantTimeCompare([]byte(provided), []byte(expected)) == 1
}

func validateAndCloneSourceTokens(shared string, values map[overlay.Source]string) (map[overlay.Source]string, error) {
	result := make(map[overlay.Source]string, len(values))
	seen := make(map[string]struct{}, len(values)+1)
	if shared != "" {
		seen[shared] = struct{}{}
	}
	for source, token := range values {
		if (source != overlay.Claude && source != overlay.Codex) || token == "" {
			return nil, fmt.Errorf("OTLP receiver source token is invalid")
		}
		if _, duplicate := seen[token]; duplicate {
			return nil, fmt.Errorf("OTLP receiver source tokens must be distinct")
		}
		seen[token], result[source] = struct{}{}, token
	}
	return result, nil
}
