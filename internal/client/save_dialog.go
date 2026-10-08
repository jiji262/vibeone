package client

import (
	"errors"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// saveDialogRequest 描述系统保存框的初始文件名。
type saveDialogRequest struct {
	Filename string
}

// promptSavePath 弹系统保存框并阻塞到用户关闭,返回选中的路径;取消时返回空串。
// 路径由 Go 侧拿到并直接写文件,不经前端。测试替换成假实现。
var promptSavePath = defaultPromptSavePath

func defaultPromptSavePath(request saveDialogRequest) (string, error) {
	app := application.Get()
	if app == nil || app.Dialog == nil {
		return "", errors.New("应用窗口尚未就绪,无法打开保存对话框")
	}
	return app.Dialog.SaveFile().SetFilename(request.Filename).PromptForSingleSelection()
}

// PromptSavePath 供其他服务(例如用量导出)复用同一个系统保存框:返回选中路径,取消时为空串。
func PromptSavePath(filename string) (string, error) {
	return promptSavePath(saveDialogRequest{Filename: filename})
}
