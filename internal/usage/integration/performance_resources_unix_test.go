//go:build !windows

package integration_test

import (
	"runtime"
	"syscall"
	"time"
)

type processResourceSnapshot struct {
	CPUSeconds float64
	RSSBytes   int64
}

func processResources() processResourceSnapshot {
	var usage syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &usage); err != nil {
		return processResourceSnapshot{}
	}
	rss := int64(usage.Maxrss)
	if runtime.GOOS != "darwin" {
		rss *= 1024
	}
	return processResourceSnapshot{CPUSeconds: timevalSeconds(usage.Utime) + timevalSeconds(usage.Stime), RSSBytes: rss}
}

func timevalSeconds(value syscall.Timeval) float64 {
	return float64(value.Sec) + float64(value.Usec)/float64(time.Second/time.Microsecond)
}

func cpuPercent(before, after processResourceSnapshot, elapsed time.Duration) float64 {
	if elapsed <= 0 || after.CPUSeconds < before.CPUSeconds {
		return 0
	}
	return (after.CPUSeconds - before.CPUSeconds) / elapsed.Seconds() * 100
}
