package updater

import "strings"

// publish 是更新事件的唯一出口；events 只供测试截获载荷，生产走 app.Event。
func (m *Manager) publish(event string, payload any) {
	if m.events != nil {
		m.events(event, payload)
		return
	}
	if m.app == nil {
		return
	}
	m.app.Event.Emit(event, payload)
}

func (m *Manager) emitState(state State, info *UpdateInfo, errMsg, message string, prompt bool, promptKind string) {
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
	m.publish(EventState, payload)
}

func (m *Manager) emitProgress(info *UpdateInfo, downloaded, total int64) {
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
	m.publish(EventProgress, payload)
}

func (m *Manager) emitReady(info *UpdateInfo, prompt bool) {
	if info == nil {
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
	m.publish(EventReady, payload)
}

func (m *Manager) emitError(info *UpdateInfo, err error, prompt bool) {
	payload := ErrorPayload{
		State:      string(StateError),
		Error:      strings.TrimSpace(err.Error()),
		Prompt:     prompt,
		PromptKind: "error",
		ErrorCode:  errorCode(err),
	}
	if info != nil {
		payload.Version = info.Version
	}
	m.publish(EventError, payload)
}
