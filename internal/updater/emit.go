package updater

import "strings"

func (m *Manager) emitState(state State, info *UpdateInfo, errMsg, message string, prompt bool, promptKind string) {
	if m.app == nil {
		return
	}

	payload := StatePayload{
		State:      string(state),
		Error:      strings.TrimSpace(errMsg),
		Message:    strings.TrimSpace(message),
		Prompt:     prompt,
		PromptKind: strings.TrimSpace(promptKind),
	}
	if info != nil {
		payload.Version = info.Version
		payload.ReleaseDate = info.ReleaseDate
		payload.ReleaseNotes = info.ReleaseNotes
	}
	m.app.Event.Emit(EventState, payload)
}

func (m *Manager) emitProgress(info *UpdateInfo, downloaded, total int64) {
	if m.app == nil {
		return
	}

	if total < 0 {
		total = 0
	}
	percentage := 0.0
	if total > 0 {
		percentage = (float64(downloaded) / float64(total)) * 100
		if percentage > 100 {
			percentage = 100
		}
	}

	payload := ProgressPayload{
		State:      string(StateDownloading),
		Downloaded: downloaded,
		Total:      total,
		Percentage: percentage,
	}
	if info != nil {
		payload.Version = info.Version
	}
	m.app.Event.Emit(EventProgress, payload)
}

func (m *Manager) emitReady(info *UpdateInfo, prompt bool) {
	if m.app == nil || info == nil {
		return
	}

	payload := ReadyPayload{
		State:        string(StateReady),
		Version:      info.Version,
		ReleaseDate:  info.ReleaseDate,
		ReleaseNotes: info.ReleaseNotes,
		Prompt:       prompt,
		PromptKind:   "ready",
	}
	m.app.Event.Emit(EventReady, payload)
}

func (m *Manager) emitError(info *UpdateInfo, errMsg string, prompt bool) {
	if m.app == nil {
		return
	}

	payload := ErrorPayload{
		State:      string(StateError),
		Error:      strings.TrimSpace(errMsg),
		Prompt:     prompt,
		PromptKind: "error",
	}
	if info != nil {
		payload.Version = info.Version
	}
	m.app.Event.Emit(EventError, payload)
}
