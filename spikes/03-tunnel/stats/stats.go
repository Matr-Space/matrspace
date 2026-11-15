// Package stats 读本进程的资源占用：RSS（/proc/self/status 的 VmRSS）、Go 堆与协程数、CPU 时间。
package stats

import (
	"bufio"
	"os"
	"runtime"
	"runtime/metrics"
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
		"memClasses": MemClasses(),
	}
}

// memClassNames 是 runtime/metrics 里 /memory/classes 下的各项（相加约等于 Go 运行时向系统要的内存）。
var memClassNames = map[string]string{
	"heapObjects":  "/memory/classes/heap/objects:bytes",
	"heapUnused":   "/memory/classes/heap/unused:bytes",
	"heapFree":     "/memory/classes/heap/free:bytes",
	"heapReleased": "/memory/classes/heap/released:bytes",
	"heapStacks":   "/memory/classes/heap/stacks:bytes",
	"osStacks":     "/memory/classes/os-stacks:bytes",
	"metadata":     "/memory/classes/metadata/other:bytes",
	"mspan":        "/memory/classes/metadata/mspan/inuse:bytes",
	"mcache":       "/memory/classes/metadata/mcache/inuse:bytes",
	"profiling":    "/memory/classes/profiling/buckets:bytes",
	"other":        "/memory/classes/other:bytes",
	"total":        "/memory/classes/total:bytes",
	"heapGoal":     "/gc/heap/goal:bytes",
}

// MemClasses 按 runtime/metrics 返回各类内存（MiB），用来把 RSS 拆成堆上的对象、堆的空闲部分、协程栈等。
func MemClasses() map[string]float64 {
	keys := make([]string, 0, len(memClassNames))
	samples := make([]metrics.Sample, 0, len(memClassNames))
	for k, n := range memClassNames {
		keys = append(keys, k)
		samples = append(samples, metrics.Sample{Name: n})
	}
	metrics.Read(samples)
	out := make(map[string]float64, len(samples))
	for i, s := range samples {
		if s.Value.Kind() == metrics.KindUint64 {
			out[keys[i]] = float64(s.Value.Uint64()) / (1 << 20)
		}
	}
	return out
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
