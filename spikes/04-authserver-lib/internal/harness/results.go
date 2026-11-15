package harness

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// Rec 记录一个场景的逐条结果，写到 results/<库>/<场景>.json 与 .txt。
// 规范偏差（库做不到的地方）记为 ok=false 的条目，不让测试失败；正确性要求（如“恰好 1 次成功”）另由测试断言。
type Rec struct {
	t     testing.TB
	Lib   string
	Name  string
	mu    sync.Mutex
	Items []Item          `json:"items"`
	Vals  map[string]any  `json:"values"`
	Start time.Time       `json:"start"`
}

// Item 是一条核对。
type Item struct {
	Check  string `json:"check"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail,omitempty"`
}

// NewRec 新建记录。
func NewRec(t testing.TB, lib, name string) *Rec {
	r := &Rec{t: t, Lib: lib, Name: name, Vals: map[string]any{}, Start: time.Now()}
	t.Cleanup(r.flush)
	return r
}

// Check 记一条核对。
func (r *Rec) Check(check string, ok bool, format string, a ...any) bool {
	d := fmt.Sprintf(format, a...)
	r.mu.Lock()
	r.Items = append(r.Items, Item{Check: check, OK: ok, Detail: d})
	r.mu.Unlock()
	mark := "PASS"
	if !ok {
		mark = "FAIL"
	}
	r.t.Logf("[%s] %s: %s", mark, check, d)
	return ok
}

// Val 记一个数值或观察。
func (r *Rec) Val(k string, v any) {
	r.mu.Lock()
	r.Vals[k] = v
	r.mu.Unlock()
	b, _ := json.Marshal(v)
	r.t.Logf("[VAL] %s = %s", k, b)
}

// ResultsDir 是结果目录：SPIKE_RESULTS，默认原型根目录下的 results/。
func ResultsDir() string {
	if d := os.Getenv("SPIKE_RESULTS"); d != "" {
		return d
	}
	return filepath.Join(SpikeRoot(), "results")
}

func (r *Rec) flush() {
	dir := filepath.Join(ResultsDir(), r.Lib)
	_ = os.MkdirAll(dir, 0o755)
	r.mu.Lock()
	defer r.mu.Unlock()
	out := map[string]any{"lib": r.Lib, "scenario": r.Name, "start": r.Start.Format(time.RFC3339), "seconds": time.Since(r.Start).Seconds(), "items": r.Items, "values": r.Vals, "failed": r.t.Failed()}
	b, _ := json.MarshalIndent(out, "", "  ")
	_ = os.WriteFile(filepath.Join(dir, r.Name+".json"), b, 0o644)
	var sb strings.Builder
	fmt.Fprintf(&sb, "# %s / %s  (%s, %.1fs, test failed=%v)\n", r.Lib, r.Name, r.Start.Format(time.RFC3339), time.Since(r.Start).Seconds(), r.t.Failed())
	for _, it := range r.Items {
		m := "PASS"
		if !it.OK {
			m = "FAIL"
		}
		fmt.Fprintf(&sb, "[%s] %s: %s\n", m, it.Check, it.Detail)
	}
	keys := make([]string, 0, len(r.Vals))
	for k := range r.Vals {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		b, _ := json.Marshal(r.Vals[k])
		fmt.Fprintf(&sb, "[VAL] %s = %s\n", k, b)
	}
	_ = os.WriteFile(filepath.Join(dir, r.Name+".txt"), []byte(sb.String()), 0o644)
}
