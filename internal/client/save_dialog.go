package client

import (
	"errors"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// windowsSaveDialogCancelledText 是 Wails 在 Windows 上取消保存框时原样透传的错误原文(cfd.ErrorCancelled)。
// cfd 是 Wails 的 internal 包,引用不到这个变量,只能按原文比对;macOS 与 Linux 取消时返回空路径、错误为 nil。
// 原文由 TestWindowsSaveDialogCancelTextMatchesWails 对着 Wails 源码钉住,升级 Wails 后变了会红。
const windowsSaveDialogCancelledText = "cancelled by user"

// saveDialogRequest 描述系统保存框的初始文件名。
type saveDialogRequest struct {
	Filename string
}

// showSaveDialog 弹系统保存框并阻塞到用户关闭,原样返回 Wails 的结果(各平台取消的形态不同)。
// 测试替换成假实现,模拟各平台的返回值。
var showSaveDialog = defaultShowSaveDialog

func defaultShowSaveDialog(request saveDialogRequest) (string, error) {
	app := application.Get()
	if app == nil || app.Dialog == nil {
		return "", errors.New("应用窗口尚未就绪,无法打开保存对话框")
	}
	return app.Dialog.SaveFile().SetFilename(request.Filename).PromptForSingleSelection()
}

// promptSavePath 弹系统保存框,返回选中的路径;用户取消时在所有平台上都返回空串且不报错。
// 路径由 Go 侧拿到并直接写文件,不经前端。
func promptSavePath(request saveDialogRequest) (string, error) {
	path, err := showSaveDialog(request)
	if err != nil && err.Error() == windowsSaveDialogCancelledText {
		return "", nil
	}
	return path, err
}

// PromptSavePath 供其他服务(例如用量导出)复用同一个系统保存框:返回选中路径,取消时为空串。
func PromptSavePath(filename string) (string, error) {
	return promptSavePath(saveDialogRequest{Filename: filename})
}
