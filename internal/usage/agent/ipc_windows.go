//go:build windows

package agent

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"

	"cursor/internal/appdata"
	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

func ListenIPC(paths IPCPaths) (net.Listener, error) {
	if err := paths.validateEndpoint(); err != nil {
		return nil, err
	}
	sid, err := currentProcessSID()
	if err != nil {
		return nil, err
	}
	config := &winio.PipeConfig{
		SecurityDescriptor: currentUserSDDL(sid),
		MessageMode:        false,
		InputBufferSize:    64 * 1024,
		OutputBufferSize:   64 * 1024,
	}
	listener, err := winio.ListenPipe(paths.Endpoint, config)
	if err != nil {
		return nil, fmt.Errorf("listen on usage IPC pipe: %w", err)
	}
	return listener, nil
}

func DialIPC(ctx context.Context, paths IPCPaths) (net.Conn, error) {
	if err := paths.validateEndpoint(); err != nil {
		return nil, err
	}
	connection, err := winio.DialPipeContext(ctx, paths.Endpoint)
	if err != nil {
		return nil, fmt.Errorf("dial usage IPC pipe: %w", err)
	}
	return connection, nil
}

func readIPCToken(path string) (string, error) {
	relative, ok := usageRelativePath(path)
	if !ok {
		return "", fmt.Errorf("usage IPC token is outside secure root")
	}
	file, err := appdata.SecureOpenFile(relative, os.O_RDONLY, appdata.UsageFileMode())
	if err != nil {
		return "", err
	}
	defer file.Close()
	return readExactIPCToken(file)
}

func createIPCToken(path, token string) error {
	finalRelative, ok := usageRelativePath(path)
	if !ok {
		return fmt.Errorf("usage IPC token is outside secure root")
	}
	file, tempRelative, err := appdata.SecureCreateTemp(".", "ipc-token")
	if err != nil {
		return err
	}
	defer func() {
		_ = file.Close()
		_ = appdata.SecureRemove(tempRelative)
	}()
	if _, err := file.WriteString(token); err != nil {
		return fmt.Errorf("write usage IPC token: %w", err)
	}
	if err := file.Sync(); err != nil {
		return fmt.Errorf("sync usage IPC token: %w", err)
	}
	if err := file.Close(); err != nil {
		return err
	}
	return appdata.PublishUsageAtomicNoReplace(tempRelative, finalRelative)
}

func currentProcessSID() (string, error) {
	token, err := windows.OpenCurrentProcessToken()
	if err != nil {
		return "", fmt.Errorf("open current process token: %w", err)
	}
	defer token.Close()
	user, err := token.GetTokenUser()
	if err != nil {
		return "", fmt.Errorf("read current process user: %w", err)
	}
	return user.User.Sid.String(), nil
}

func currentUserSDDL(sid string) string { return "D:P(A;;GA;;;" + sid + ")" }
func isNotExist(err error) bool         { return errors.Is(err, os.ErrNotExist) }
func isAlreadyExists(err error) bool {
	return errors.Is(err, os.ErrExist) || errors.Is(err, windows.ERROR_ALREADY_EXISTS) ||
		errors.Is(err, windows.ERROR_FILE_EXISTS) || errors.Is(err, windows.STATUS_OBJECT_NAME_COLLISION)
}
