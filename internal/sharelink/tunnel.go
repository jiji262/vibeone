package sharelink

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"
)

var (
	errMissing     = errors.New("没有找到 cloudflared")
	errUnreachable = errors.New("连不上 Cloudflare")
	errLimited     = errors.New("Cloudflare 暂时不给这个网络开新链接")
	errBroken      = errors.New("临时链接断开了")
	errExpired     = errors.New("临时链接到时间了")
)

// stopGrace 是请 cloudflared 自己退出后最多等多久,再不走就强制结束。
const stopGrace = 2 * time.Second

var (
	// 至少带一个连字符:失败日志里会出现 https://api.trycloudflare.com,那是接口,不是链接。
	addressPattern = regexp.MustCompile(`https://[a-z0-9]+(?:-[a-z0-9]+)+\.trycloudflare\.com`)
	limitedPattern = regexp.MustCompile(`\bstatus 429\b|\b429 Too Many Requests\b|\berror code: 1015\b`)
)

const connectedText = "Registered tunnel connection"

// tunnelEnvironment 是传给 cloudflared 的全部环境变量。它的每个参数都能用 TUNNEL_ 开头的变量改掉,
// 用户给别的隧道设的值不能影响这一条,所以只放行跑起来必需的。
var tunnelEnvironment = []string{
	"PATH", "HOME", "TMPDIR", "LANG", "SSL_CERT_FILE", "SSL_CERT_DIR",
	"SystemRoot", "SystemDrive", "USERPROFILE", "TEMP", "TMP", "LOCALAPPDATA", "APPDATA",
}

func cleanEnvironment(lookup func(string) (string, bool)) []string {
	var kept []string
	for _, name := range tunnelEnvironment {
		if value, set := lookup(name); set {
			kept = append(kept, name+"="+value)
		}
	}
	return kept
}

// tunnelArguments 只指向本包自己开的 origin。给一个自己的配置文件,是因为用户目录里有 config.yml 时临时隧道开不起来。
func tunnelArguments(config, origin string) []string {
	return []string{"tunnel", "--no-autoupdate", "--config", config, "--metrics", "127.0.0.1:0", "--grace-period", "1s", "--url", origin}
}

// tunnel 是一个正在跑的 cloudflared。
type tunnel struct {
	connected chan struct{} // 连上后关闭
	exited    chan struct{} // 进程退出、带起来的进程也收掉之后关闭
	stop      func()

	mu   sync.Mutex
	seen tunnelOutput
}

// tunnelOutput 是从 cloudflared 的输出里认出来的东西。
type tunnelOutput struct {
	address  string
	limited  bool
	lastLine string
}

func (tunnel *tunnel) output() tunnelOutput {
	tunnel.mu.Lock()
	defer tunnel.mu.Unlock()
	return tunnel.seen
}

// openTunnel 启动 cloudflared,把 origin 接到外网。ctx 结束时它跟着退出;用完要调 close。
func openTunnel(ctx context.Context, path, origin string) (*tunnel, error) {
	config, err := writeConfig()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	command := exec.CommandContext(ctx, path, tunnelArguments(config, origin)...)
	command.Env = cleanEnvironment(os.LookupEnv)
	command.WaitDelay = stopGrace
	started := &startedCommand{command: command}
	if err := started.start(); err != nil {
		cancel()
		_ = os.Remove(config)
		return nil, err
	}
	opened := &tunnel{connected: make(chan struct{}), exited: make(chan struct{}), stop: cancel}
	go func() {
		defer close(opened.exited)
		started.finish(opened.follow)
		_ = os.Remove(config)
	}()
	return opened, nil
}

// startedCommand 是启动了的 cloudflared 和它的输出。
type startedCommand struct {
	command *exec.Cmd
	output  *os.File
	release func()
}

func (started *startedCommand) start() error {
	reader, writer, err := os.Pipe()
	if err != nil {
		return err
	}
	started.command.Stderr = writer
	started.release, err = startGuarded(started.command)
	_ = writer.Close() // 写端只留在子进程手里
	if err != nil {
		_ = reader.Close()
		return err
	}
	started.output = reader
	return nil
}

// finish 等 cloudflared 退出,再把它带起来的进程一并收掉。不能等输出读完再收:找到的要是包了一层的启动脚本,
// 真正的 cloudflared 是它的子进程,还握着输出,就永远读不完,停止分享、退出应用都会卡住。
func (started *startedCommand) finish(follow func(io.Reader)) {
	read := make(chan struct{})
	go func() {
		defer close(read)
		follow(started.output)
	}()
	_ = started.command.Wait()
	started.release()
	select {
	case <-read:
	case <-time.After(stopGrace): // 连进程组都脱离了的,不等它
	}
	_ = started.output.Close()
}

func writeConfig() (string, error) {
	file, err := os.CreateTemp("", "vibeone-share-*.yml")
	if err != nil {
		return "", err
	}
	_, err = file.WriteString("no-autoupdate: true\n")
	return file.Name(), errors.Join(err, file.Close())
}

// follow 一直读到输出结束:读得慢或者不读了,cloudflared 会卡在写日志上。
func (tunnel *tunnel) follow(output io.Reader) {
	lines := bufio.NewScanner(output)
	for lines.Scan() {
		tunnel.note(lines.Text())
	}
	_, _ = io.Copy(io.Discard, output)
}

func (tunnel *tunnel) note(line string) {
	tunnel.mu.Lock()
	defer tunnel.mu.Unlock()
	seen := &tunnel.seen
	if strings.TrimSpace(line) != "" {
		seen.lastLine = line
	}
	seen.limited = seen.limited || limitedPattern.MatchString(line)
	select {
	case <-tunnel.connected:
		return
	default:
	}
	if seen.address == "" {
		seen.address = addressPattern.FindString(line)
	}
	if seen.address != "" && strings.Contains(line, connectedText) {
		close(tunnel.connected)
	}
}

// awaitConnected 等到隧道连上,返回它的外网地址。
func (tunnel *tunnel) awaitConnected(ctx context.Context, limit time.Duration) (string, error) {
	timer := time.NewTimer(limit)
	defer timer.Stop()
	select {
	case <-tunnel.connected:
		return tunnel.output().address, nil
	case <-ctx.Done():
		return "", context.Cause(ctx)
	case <-timer.C:
		return "", errUnreachable
	case <-tunnel.exited:
		if tunnel.output().limited {
			return "", errLimited
		}
		return "", errUnreachable
	}
}

// close 结束 cloudflared 并等它退干净,最多两个 stopGrace。
func (tunnel *tunnel) close() {
	tunnel.stop()
	<-tunnel.exited
}
