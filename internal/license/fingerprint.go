package license

import (
	"os"
	"runtime"
	"sort"
	"strings"

	"cursor/internal/cursor"
)

// Fingerprint 生成本机设备指纹。
// 服务端用 sha256(projectId + ":" + fingerprint) 派生 deviceId，客户端无法自行推算。
//
// 指纹必须跨重启与升级保持稳定：一旦变化服务端就当成一台新设备，会多占一个名额。
// 因此这里只采集稳定源（机器码、平台、架构、主机名），不含版本号、网卡 MAC 等易变项。
// 采集项排序后用 | 连接，保证与采集顺序无关。
func Fingerprint() string {
	sources := []string{
		"platform:" + runtime.GOOS,
		"arch:" + runtime.GOARCH,
	}
	// machineid 在各平台读取系统级机器码，取不到时静默降级。
	if machineID, err := cursor.GetDeviceID(); err == nil && strings.TrimSpace(machineID) != "" {
		sources = append(sources, "machine:"+strings.TrimSpace(machineID))
	}
	if hostname, err := os.Hostname(); err == nil && strings.TrimSpace(hostname) != "" {
		sources = append(sources, "host:"+truncate(hostname, 32))
	}
	sort.Strings(sources)
	return truncate(strings.Join(sources, "|"), 512)
}
