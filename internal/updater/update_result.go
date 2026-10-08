package updater

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"cursor/internal/appdata"
	"cursor/internal/logger"
)

// updateResultStatusSuccess 是安装脚本认为整轮更新走完时写入的状态。
const updateResultStatusSuccess = "success"

// updateResult 是安装脚本留下的唯一回执。脚本在应用退出之后才运行，
// 它失败时没有任何界面能报错，只能靠这份文件在下次启动时补一句。
type updateResult struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Status string `json:"status"`
	Error  string `json:"error"`
	At     string `json:"at"`
}

// updateLogPath 是安装脚本的全部输出去处（脚本自身失败时的唯一线索）。
func updateLogPath() string {
	return filepath.Join(appdata.LogsRootPath(), "update.log")
}

func updateResultPath() string {
	return filepath.Join(appdata.DataRootPath(), "update-result.json")
}

// consumeUpdateResult 读一次即删：回执只对紧接着的这一次启动有意义，
// 留着会让下次启动重复报同一个早已过去的失败。
func consumeUpdateResult(path string) (updateResult, bool) {
	payload, err := os.ReadFile(path)
	_ = os.Remove(path)
	if err != nil || len(payload) == 0 {
		return updateResult{}, false
	}
	var result updateResult
	if err := json.Unmarshal(payload, &result); err != nil {
		logger.Errorf("解析更新回执失败: %v", err)
		return updateResult{}, false
	}
	return result, strings.TrimSpace(result.Status) != ""
}

// reportPreviousUpdate 在启动时消费上一轮回执，失败时把原因抛到界面与 app.log。
func (m *Manager) reportPreviousUpdate(path string) {
	result, ok := consumeUpdateResult(path)
	if !ok {
		return
	}
	if strings.EqualFold(strings.TrimSpace(result.Status), updateResultStatusSuccess) {
		logger.Infof("更新已完成：from=%s to=%s at=%s", result.From, result.To, result.At)
		return
	}
	logger.Errorf("上次更新未成功：from=%s to=%s status=%s error=%s at=%s",
		result.From, result.To, result.Status, result.Error, result.At)
	message := fmt.Sprintf("上次更新未能完成（v%s → v%s），当前仍是 v%s。详情见 logs/update.log。",
		result.From, result.To, result.From)
	m.publish(EventState, StatePayload{
		State:      string(StateError),
		Error:      strings.TrimSpace(result.Error),
		Message:    strings.TrimSpace(message),
		Prompt:     true,
		PromptKind: "error",
		ErrorCode:  codePreviousInstallFailed,
	})
}
