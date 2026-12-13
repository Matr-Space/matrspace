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

package preflight

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"matrspace.com/matrspace/internal/hostops/procgroup"
)

// HostPath 是运行主机命令时的 PATH：systemd 服务的环境里 PATH 可能不含 sbin 与 /usr/local/bin（RFC 0004
// §6.2 “验证 1 补的两项”）。S-01 也按这几个目录找宿主二进制，两处一致。
const HostPath = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"

// maxCommandOutput 是保留的命令输出：预检读的命令输出都很短，异常长的只留末尾。
const maxCommandOutput = 1 << 20

// commandTimeout 是单条命令的上限：预检里的命令都是查询，挂住的（如 firewalld 没响应）不能拖住整个预检。
const commandTimeout = 30 * time.Second

// OSRunner 用 os/exec 在本机运行命令：不带路径的命令名按 HostPath 的目录找（与 S-01 找宿主二进制的办法
// 一致），子进程的 PATH 也是 HostPath，LC_ALL=C（输出按英文解析），合并标准输出与标准错误，不经 shell。
type OSRunner struct{}

var _ Runner = OSRunner{}

// Run 实现 Runner。
func (OSRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	bin, err := lookHostPath(name, HostPath)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	// argv[0] 仍是原来的名字：多合一的程序（iptables 指向 xtables-nft-multi）按它分派。
	cmd.Args[0] = name
	env := []string{"PATH=" + HostPath, "LC_ALL=C", "LANG=C", "SYSTEMD_PAGER=", "SYSTEMD_COLORS=0"}
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		switch k {
		case "PATH", "LC_ALL", "LANG", "SYSTEMD_PAGER", "SYSTEMD_COLORS":
			continue
		}
		env = append(env, kv)
	}
	cmd.Env = env
	out := &tailBuffer{max: maxCommandOutput}
	cmd.Stdout = out
	cmd.Stderr = out
	cmd.WaitDelay = 5 * time.Second
	// 超时连同子进程一起杀掉（见 procgroup 的说明）。
	procgroup.Apply(cmd)
	if err := cmd.Run(); err != nil {
		return out.Bytes(), fmt.Errorf("%s: %w", name, err)
	}
	return out.Bytes(), nil
}

// lookHostPath 把不带路径的命令名换成 searchPath（冒号分隔的绝对目录）里第一个可执行的普通文件（符号链接按
// 目标判断）的绝对路径。不能交给 exec.LookPath：它按 agent 进程自己的 PATH 找，而 systemd 服务的 PATH 可能
// 不含 sbin 与 /usr/local/bin，S-01 找得到的 modprobe、sysctl、firewall-cmd 会在这里报 “executable file not
// found”。带 / 的名字必须是绝对路径，原样使用。
func lookHostPath(name, searchPath string) (string, error) {
	if name == "" {
		return "", errors.New("empty command name")
	}
	if strings.Contains(name, "/") {
		if !filepath.IsAbs(name) {
			return "", fmt.Errorf("command %q is a relative path", name)
		}
		return name, nil
	}
	for _, dir := range filepath.SplitList(searchPath) {
		if !filepath.IsAbs(dir) {
			continue
		}
		p := filepath.Join(dir, name)
		st, err := os.Stat(p)
		if err == nil && st.Mode().IsRegular() && st.Mode().Perm()&0o111 != 0 {
			return p, nil
		}
	}
	return "", fmt.Errorf("%s: %w in %s", name, exec.ErrNotFound, searchPath)
}

// tailBuffer 只保留写入内容的最后 max 个字节。stdout 与 stderr 来自两个 goroutine，所以加锁。
type tailBuffer struct {
	mu  sync.Mutex
	max int
	buf []byte
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf = append(b.buf, p...)
	if len(b.buf) > b.max {
		b.buf = append(b.buf[:0], b.buf[len(b.buf)-b.max:]...)
	}
	return len(p), nil
}

func (b *tailBuffer) Bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]byte(nil), b.buf...)
}

// output 运行命令并返回去掉首尾空白的输出；命令失败时也返回输出（systemctl is-active 用退出码表达结果）。
func (e *Env) output(ctx context.Context, name string, args ...string) (string, error) {
	out, err := e.runner().Run(ctx, name, args...)
	return strings.TrimSpace(string(out)), err
}

// unitActive 报告 systemd 单元是否在运行（systemctl is-active 输出 active）。systemctl 本身跑不起来时
// 返回错误；单元不存在或未运行时返回 false。
func (e *Env) unitActive(ctx context.Context, unit string) (bool, error) {
	out, err := e.output(ctx, "systemctl", "is-active", unit)
	switch out {
	case "active", "reloading", "refreshing":
		return true, nil
	case "inactive", "failed", "activating", "deactivating", "maintenance", "unknown":
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("systemctl is-active %s: %w", unit, err)
	}
	return false, fmt.Errorf("systemctl is-active %s: unexpected output %q", unit, firstLine(out))
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}
