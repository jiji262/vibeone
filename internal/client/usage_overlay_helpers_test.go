package client

import "cursor/internal/usage/overlay"

type passthroughClientOverlay struct{}

func (passthroughClientOverlay) ComposeExternal(
	_ overlay.Source,
	operation func() error,
	_ func() error,
) error {
	return operation()
}

func testClientOverlayState() clientOverlayState {
	return clientOverlayState{composer: passthroughClientOverlay{}}
}
