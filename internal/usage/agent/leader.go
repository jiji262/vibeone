package agent

import (
	"errors"
	"fmt"
	"path/filepath"
	"sync"
)

var ErrLeaderAlreadyRunning = errors.New("usage agent is already running")

var localLeaderSet = struct {
	sync.Mutex
	paths map[string]struct{}
}{paths: make(map[string]struct{})}

// Leader holds the single-writer operating-system lock for the agent.
type Leader struct {
	path    string
	release func() error
	once    sync.Once
	err     error
}

func AcquireLeader() (*Leader, error) {
	paths, err := DefaultIPCPaths()
	if err != nil {
		return nil, err
	}
	return acquireLeader(paths.Leader)
}

func acquireLeader(path string) (*Leader, error) {
	if path == "" {
		return nil, fmt.Errorf("usage agent leader path is empty")
	}
	path = filepath.Clean(path)
	localLeaderSet.Lock()
	if _, exists := localLeaderSet.paths[path]; exists {
		localLeaderSet.Unlock()
		return nil, ErrLeaderAlreadyRunning
	}
	localLeaderSet.paths[path] = struct{}{}
	localLeaderSet.Unlock()
	leader, err := acquireOSLeader(path)
	if err != nil {
		forgetLocalLeader(path)
		return nil, err
	}
	osRelease := leader.release
	leader.release = func() error {
		defer forgetLocalLeader(path)
		return osRelease()
	}
	return leader, nil
}

func forgetLocalLeader(path string) {
	localLeaderSet.Lock()
	delete(localLeaderSet.paths, path)
	localLeaderSet.Unlock()
}

func newLeader(path string, release func() error) (*Leader, error) {
	if path == "" || release == nil {
		return nil, fmt.Errorf("usage agent leader is not configured")
	}
	return &Leader{path: path, release: release}, nil
}

func (l *Leader) Release() error {
	if l == nil {
		return nil
	}
	l.once.Do(func() { l.err = l.release() })
	return l.err
}
