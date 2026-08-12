//go:build windows

package integration_test

import (
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

type processResourceSnapshot struct {
	CPUSeconds float64
	RSSBytes   int64
}

type processMemoryCounters struct {
	CB                         uint32
	PageFaultCount             uint32
	PeakWorkingSetSize         uintptr
	WorkingSetSize             uintptr
	QuotaPeakPagedPoolUsage    uintptr
	QuotaPagedPoolUsage        uintptr
	QuotaPeakNonPagedPoolUsage uintptr
	QuotaNonPagedPoolUsage     uintptr
	PagefileUsage              uintptr
	PeakPagefileUsage          uintptr
	PrivateUsage               uintptr
}

var getProcessMemoryInfo = windows.NewLazySystemDLL("psapi.dll").NewProc("GetProcessMemoryInfo")

func processResources() processResourceSnapshot {
	var created, exited, kernel, user windows.Filetime
	handle := windows.CurrentProcess()
	if err := windows.GetProcessTimes(handle, &created, &exited, &kernel, &user); err != nil {
		return processResourceSnapshot{}
	}
	memory := processMemoryCounters{CB: uint32(unsafe.Sizeof(processMemoryCounters{}))}
	result, _, _ := getProcessMemoryInfo.Call(uintptr(handle), uintptr(unsafe.Pointer(&memory)), uintptr(memory.CB))
	if result == 0 {
		return processResourceSnapshot{CPUSeconds: filetimeSeconds(kernel) + filetimeSeconds(user)}
	}
	return processResourceSnapshot{CPUSeconds: filetimeSeconds(kernel) + filetimeSeconds(user), RSSBytes: int64(memory.WorkingSetSize)}
}

func filetimeSeconds(value windows.Filetime) float64 {
	return float64(value.Nanoseconds()) / float64(time.Second)
}

func cpuPercent(before, after processResourceSnapshot, elapsed time.Duration) float64 {
	if elapsed <= 0 || after.CPUSeconds < before.CPUSeconds {
		return 0
	}
	return (after.CPUSeconds - before.CPUSeconds) / elapsed.Seconds() * 100
}
