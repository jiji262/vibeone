package client

import (
	"errors"
	"fmt"
	"sync"

	serverconfig "cursor/internal/backend/server/config"
	clientsengine "cursor/internal/clients"
	"cursor/internal/usage/overlay"
)

type UsageOverlayComposer interface {
	ComposeExternal(overlay.Source, func() error, func() error) error
}

// errOverlayComposerMissing:用量组件创建失败时 composer 没有注入,客户端接管与恢复一律做不了。
var errOverlayComposerMissing = errors.New("usage overlay composer 未注入")

type clientOverlayState struct {
	mu       sync.Mutex
	composer UsageOverlayComposer
}

func AttachUsageOverlay(composer UsageOverlayComposer) ProxyServiceOption {
	return func(service *ProxyService) {
		service.clientOverlayState.mu.Lock()
		service.clientOverlayState.composer = composer
		service.clientOverlayState.mu.Unlock()
	}
}

func (s *ProxyService) getClientOverlayComposer() (UsageOverlayComposer, error) {
	s.clientOverlayState.mu.Lock()
	defer s.clientOverlayState.mu.Unlock()
	if s.clientOverlayState.composer != nil {
		return s.clientOverlayState.composer, nil
	}
	return nil, errOverlayComposerMissing
}

func (s *ProxyService) composeClientMutation(clientID string, operation func() error) error {
	composer, err := s.getClientOverlayComposer()
	if err != nil {
		return err
	}
	source, err := overlaySource(clientID)
	if err != nil {
		return err
	}
	var rollback func() error
	wrapped := func() error {
		rollback, err = clientsengine.PrepareOverlaySidecarRollback(clientID)
		if err != nil {
			return err
		}
		return operation()
	}
	return composer.ComposeExternal(source, wrapped, func() error {
		if rollback == nil {
			return nil
		}
		return rollback()
	})
}

func overlaySource(clientID string) (overlay.Source, error) {
	switch clientID {
	case serverconfig.ClientClaudeCode:
		return overlay.Claude, nil
	case serverconfig.ClientCodex:
		return overlay.Codex, nil
	default:
		return "", fmt.Errorf("未知客户端 %s", clientID)
	}
}
