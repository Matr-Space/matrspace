//go:build unix

/*
Copyright 2026 The MatrSpace Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package procgroup

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestApplyKillsChildren：sh 先在后台起一个 sleep 子进程，再自己 sleep；子进程继承了标准输出的管道。没有 Apply
// 时取消只杀 sh，Wait 要等 WaitDelay 到期才返回，子进程还活着；有 Apply 时整组被杀，Wait 很快返回，子进程也没了。
func TestApplyKillsChildren(t *testing.T) {
	if _, err := os.Stat("/bin/sh"); err != nil {
		t.Skip("没有 /bin/sh")
	}
	for _, tc := range []struct {
		name      string
		apply     bool
		wantFast  bool
		childLive bool
	}{
		{name: "with Apply", apply: true, wantFast: true, childLive: false},
		{name: "without Apply", apply: false, wantFast: false, childLive: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
			defer cancel()
			// 子进程的 pid 先打印出来，再各自 sleep；输出管道由两者共用。
			cmd := exec.CommandContext(ctx, "/bin/sh", "-c", "sleep 30 & echo $!; sleep 30")
			var out bytes.Buffer
			cmd.Stdout = &out
			cmd.WaitDelay = 3 * time.Second
			if tc.apply {
				Apply(cmd)
			}
			start := time.Now()
			err := cmd.Run()
			elapsed := time.Since(start)
			if err == nil {
				t.Fatal("取消之后命令应当报错")
			}
			if fast := elapsed < 2*time.Second; fast != tc.wantFast {
				t.Fatalf("用时 %s，期望快速返回 = %v（错误 %v）", elapsed, tc.wantFast, err)
			}
			pid, perr := strconv.Atoi(strings.TrimSpace(out.String()))
			if perr != nil {
				t.Fatalf("读不到子进程的 pid：%q", out.String())
			}
			t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
			// 被杀的子进程要等一会儿才从进程表里消失（由 init 回收）。
			deadline := time.Now().Add(2 * time.Second)
			alive := true
			for time.Now().Before(deadline) {
				if syscall.Kill(pid, 0) != nil {
					alive = false
					break
				}
				time.Sleep(20 * time.Millisecond)
			}
			if alive != tc.childLive {
				t.Fatalf("子进程 %d 存活 = %v，期望 %v", pid, alive, tc.childLive)
			}
		})
	}
}

// TestApplyAfterExit：命令正常结束后再取消，Cancel 不该报错（整组已不存在）。
func TestApplyAfterExit(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", "exit 0")
	Apply(cmd)
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	cancel()
}
