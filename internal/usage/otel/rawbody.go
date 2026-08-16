package otel

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"cursor/internal/usage/realtime"
)

const DefaultRawBodyMaxFileSize int64 = 64 << 20

type RawBodyCursor struct {
	Identity, Path, SHA256 string
	Size                   int64
}
type RawBodyGap struct {
	Path, Reason, Action string
	Recoverable          bool
	Err                  error
}
type RawBodyGapCallback func(context.Context, RawBodyGap)
type RawBodyWatcherConfig struct {
	Root               string
	Sink               realtime.DurableSink
	Cursors            RawBodyCursorStore
	Sequencer          Sequencer
	MaxFileSize        int64
	OnGap              RawBodyGapCallback
	testHookBeforeRead func()
}
type RawBodyWatcher struct {
	root, producerID   string
	sink               realtime.DurableSink
	cursors            RawBodyCursorStore
	sequencer          Sequencer
	maxSize            int64
	onGap              RawBodyGapCallback
	seen               map[string]rawBodySnapshot
	testHookBeforeRead func()
	mu                 sync.Mutex
}
type rawBodySnapshot struct {
	path, relative, identity string
	size                     int64
	modified                 time.Time
	info                     os.FileInfo
}

func NewRawBodyWatcher(config RawBodyWatcherConfig) (*RawBodyWatcher, error) {
	if !filepath.IsAbs(config.Root) {
		return nil, fmt.Errorf("raw body root must be absolute")
	}
	if config.Sink == nil || config.Cursors == nil || config.Sequencer == nil {
		return nil, fmt.Errorf("raw body watcher requires sink, cursor store, and sequencer")
	}
	if config.MaxFileSize == 0 {
		config.MaxFileSize = DefaultRawBodyMaxFileSize
	}
	if config.MaxFileSize < 0 || config.MaxFileSize > DefaultRawBodyMaxFileSize {
		return nil, fmt.Errorf("raw body max file size exceeds %d bytes", DefaultRawBodyMaxFileSize)
	}
	producerID := config.Sequencer.ProducerID()
	if producerID == "" {
		return nil, fmt.Errorf("raw body watcher requires sequencer producer ID")
	}
	return &RawBodyWatcher{root: filepath.Clean(config.Root), sink: config.Sink,
		cursors: config.Cursors, sequencer: config.Sequencer, maxSize: config.MaxFileSize, producerID: producerID,
		onGap: config.OnGap, seen: make(map[string]rawBodySnapshot),
		testHookBeforeRead: config.testHookBeforeRead}, nil
}
func (watcher *RawBodyWatcher) Poll(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	watcher.mu.Lock()
	defer watcher.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	root, files, err := watcher.discover(ctx)
	if err != nil {
		return err
	}
	defer root.Close()
	current := make(map[string]rawBodySnapshot, len(files))
	var firstErr error
	for _, file := range files {
		if err := ctx.Err(); err != nil {
			return err
		}
		current[file.path] = file
		previous, ok := watcher.seen[file.path]
		if !ok || !sameRawBodySnapshot(previous, file) {
			continue
		}
		if err := watcher.capture(ctx, root, file); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	watcher.seen = current
	return firstErr
}
func (watcher *RawBodyWatcher) discover(ctx context.Context) (*rawBodyRoot, []rawBodySnapshot, error) {
	root, err := openRawBodyRoot(watcher.root)
	if err != nil {
		watcher.gap(ctx, ".", "root_unreadable", err)
		return nil, nil, err
	}
	if err := ctx.Err(); err != nil {
		root.Close()
		return nil, nil, err
	}
	entries, err := root.ReadDir()
	if err != nil {
		root.Close()
		watcher.gap(ctx, ".", "root_unreadable", err)
		return nil, nil, err
	}
	if err := ctx.Err(); err != nil {
		root.Close()
		return nil, nil, err
	}
	files := make([]rawBodySnapshot, 0, len(entries))
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			root.Close()
			return nil, nil, err
		}
		file, err := watcher.inspect(ctx, root, entry.Name())
		if err != nil {
			root.Close()
			return nil, nil, err
		}
		if file.path != "" {
			files = append(files, file)
		}
	}
	return root, files, nil
}
func (watcher *RawBodyWatcher) inspect(ctx context.Context, root *rawBodyRoot, name string) (rawBodySnapshot, error) {
	if err := ctx.Err(); err != nil {
		return rawBodySnapshot{}, err
	}
	file, info, err := root.OpenRegular(name)
	if err != nil {
		watcher.gap(ctx, name, rawBodyOpenReason(err), err)
		return rawBodySnapshot{}, nil
	}
	defer file.Close()
	if err := ctx.Err(); err != nil {
		return rawBodySnapshot{}, err
	}
	identity, err := rawBodyFileIdentity(file)
	if err != nil {
		watcher.gap(ctx, name, "file_unreadable", err)
		return rawBodySnapshot{}, nil
	}
	if err := ctx.Err(); err != nil {
		return rawBodySnapshot{}, err
	}
	if info.Size() < 0 || info.Size() > watcher.maxSize {
		watcher.gap(ctx, name, "file_too_large", errRawBodyTooLarge)
		return rawBodySnapshot{}, nil
	}
	path := filepath.Join(watcher.root, name)
	return rawBodySnapshot{path: path, relative: name, identity: identity,
		size: info.Size(), modified: info.ModTime().UTC(), info: info}, nil
}
func (watcher *RawBodyWatcher) capture(ctx context.Context, root *rawBodyRoot, file rawBodySnapshot) error {
	payload, cursor, err := watcher.readStable(ctx, root, file)
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if errors.Is(err, errRawBodyChanged) {
		watcher.gap(ctx, file.relative, "file_changed", err)
		return nil
	}
	if err != nil {
		watcher.gap(ctx, file.relative, "file_unreadable", err)
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	exists, err := watcher.cursors.Contains(ctx, cursor)
	if err != nil {
		watcher.gap(ctx, file.relative, "cursor_read", err)
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if exists {
		// 已消化过的残留文件直接清掉:老版本 watcher 只读不删,该目录曾积到 11GB。
		_ = os.Remove(file.path)
		return nil
	}
	envelope, reason, err := watcher.prepareEnvelope(ctx, rawBodyCapture{file: file, cursor: cursor, payload: payload})
	if err != nil {
		if !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			watcher.gap(ctx, file.relative, reason, err)
		}
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := watcher.sink.SubmitDurable(ctx, envelope); err != nil {
		watcher.gap(ctx, file.relative, "durable_write", err)
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := watcher.cursors.Save(ctx, cursor); err != nil {
		watcher.gap(ctx, file.relative, "cursor_write", err)
		return err
	}
	// 消化完即删源文件:raw body 已进 durable spool,原文件只是运行中的旧
	// Claude Code 会话(env 残留)还在产出的过渡垃圾。失败不致命,下轮 exists
	// 分支兜底。
	_ = os.Remove(file.path)
	return ctx.Err()
}
func (watcher *RawBodyWatcher) readStable(ctx context.Context, root *rawBodyRoot, expected rawBodySnapshot) ([]byte, RawBodyCursor, error) {
	if err := ctx.Err(); err != nil {
		return nil, RawBodyCursor{}, err
	}
	if err := root.Revalidate(); err != nil {
		return nil, RawBodyCursor{}, changedOrIO(err)
	}
	if err := ctx.Err(); err != nil {
		return nil, RawBodyCursor{}, err
	}
	file, opened, err := root.OpenRegular(expected.relative)
	if err != nil {
		return nil, RawBodyCursor{}, changedOrIO(err)
	}
	defer file.Close()
	if err := ctx.Err(); err != nil {
		return nil, RawBodyCursor{}, err
	}
	if !sameRawBodyInfo(expected, opened) {
		return nil, RawBodyCursor{}, errRawBodyChanged
	}
	if watcher.testHookBeforeRead != nil {
		watcher.testHookBeforeRead()
	}
	payload, digest, err := readBoundedRawBody(ctx, file, expected.size, watcher.maxSize)
	if err != nil {
		return nil, RawBodyCursor{}, err
	}
	if err := ctx.Err(); err != nil {
		return nil, RawBodyCursor{}, err
	}
	if err := watcher.revalidateRead(ctx, root, expected, opened, file); err != nil {
		return nil, RawBodyCursor{}, err
	}
	cursor := RawBodyCursor{Identity: expected.identity, Path: expected.path,
		Size: expected.size, SHA256: hex.EncodeToString(digest)}
	return payload, cursor, nil
}
func (watcher *RawBodyWatcher) revalidateRead(ctx context.Context, root *rawBodyRoot, expected rawBodySnapshot, opened os.FileInfo, file *os.File) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	after, err := file.Stat()
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !sameRawBodyInfo(expected, after) || !os.SameFile(opened, after) {
		return errRawBodyChanged
	}
	if err := root.Revalidate(); err != nil {
		return changedOrIO(err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	current, info, err := root.OpenRegular(expected.relative)
	if err != nil {
		return changedOrIO(err)
	}
	current.Close()
	if err := ctx.Err(); err != nil {
		return err
	}
	if !sameRawBodyInfo(expected, info) || !os.SameFile(opened, info) {
		return errRawBodyChanged
	}
	return nil
}
