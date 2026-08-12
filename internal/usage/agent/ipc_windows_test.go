//go:build windows

package agent

import (
	"context"
	"fmt"
	"io"
	"os"
	"testing"
	"time"
)

func TestWindowsNamedPipeIsConnectableByCurrentUser(t *testing.T) {
	endpoint := fmt.Sprintf(`\\.\pipe\cursorhub-usage-test-%d-%d`, os.Getpid(), time.Now().UnixNano())
	paths := IPCPaths{Endpoint: endpoint, Leader: t.TempDir() + `\leader.lock`}
	listener, err := ListenIPC(paths)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	accepted := make(chan error, 1)
	go func() {
		connection, acceptErr := listener.Accept()
		if acceptErr != nil {
			accepted <- acceptErr
			return
		}
		defer connection.Close()
		_, acceptErr = io.CopyN(io.Discard, connection, 1)
		accepted <- acceptErr
	}()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	connection, err := DialIPC(ctx, paths)
	if err != nil {
		t.Fatal(err)
	}
	_, err = connection.Write([]byte("x"))
	_ = connection.Close()
	if err != nil {
		t.Fatal(err)
	}
	if err := <-accepted; err != nil {
		t.Fatal(err)
	}
}
