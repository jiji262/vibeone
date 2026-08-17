package app

import (
	"os"
	"strings"
	"time"
)

// systemIANATimezone 返回系统时区的 IANA 名(如 Asia/Shanghai)。
// 不能用 time.Local.String():未设 TZ 时它返回字面量 "Local",而前端用的是
// Intl 给出的 IANA 名——两者不一致会让预热建出一份没人查的缓存,用户打开
// 页面时照样撞上冷缓存。解析 /etc/localtime 的软链接拿真名;拿不到就返回空,
// 由调用方跳过预热(宁可不热身,也不浪费一次全库重建)。
func systemIANATimezone() string {
	if name := ianaFromEnv(); name != "" {
		return name
	}
	target, err := os.Readlink("/etc/localtime")
	if err != nil {
		return ""
	}
	const marker = "/zoneinfo/"
	index := strings.LastIndex(target, marker)
	if index < 0 {
		return ""
	}
	name := strings.TrimPrefix(target[index+len(marker):], "/")
	if name == "" || !validIANAZone(name) {
		return ""
	}
	return name
}

func ianaFromEnv() string {
	name := strings.TrimSpace(os.Getenv("TZ"))
	if name == "" || !strings.Contains(name, "/") || !validIANAZone(name) {
		return ""
	}
	return name
}

func validIANAZone(name string) bool {
	_, err := time.LoadLocation(name)
	return err == nil
}
