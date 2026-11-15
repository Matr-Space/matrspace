// Package stats 读本进程的资源占用：RSS（/proc/self/status 的 VmRSS）、Go 堆与协程数、CPU 时间。
package stats

import (
	"bufio"
	"os"
	"runtime"
	"strconv"
	"strings"
	"syscall"
)

// Proc 返回本进程的占用快照。
func Proc() map[string]any {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	var ru syscall.Rusage
	_ = syscall.Getrusage(syscall.RUSAGE_SELF, &ru)
	cpu := float64(ru.Utime.Sec+ru.Stime.Sec) + float64(ru.Utime.Usec+ru.Stime.Usec)/1e6
	return map[string]any{
		"rssMiB":     float64(RSSKiB()) / 1024,
		"heapInuse":  float64(ms.HeapInuse) / (1 << 20),
		"sysMiB":     float64(ms.Sys) / (1 << 20),
		"goroutines": runtime.NumGoroutine(),
		"cpuSeconds": cpu,
	}
}

// RSSKiB 返回 VmRSS（KiB）；读不到时返回 0。
func RSSKiB() int64 {
	f, err := os.Open("/proc/self/status")
	if err != nil {
		return 0
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if v, ok := strings.CutPrefix(sc.Text(), "VmRSS:"); ok {
			fs := strings.Fields(v)
			if len(fs) > 0 {
				n, _ := strconv.ParseInt(fs[0], 10, 64)
				return n
			}
		}
	}
	return 0
}
