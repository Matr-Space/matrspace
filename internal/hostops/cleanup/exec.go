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

package cleanup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"strings"
	"time"

	"matrspace.com/matrspace/internal/hostops/procgroup"
)

// Command 是在主机上运行的一条命令。
type Command struct {
	// Name 是程序名（在 hostPath 里找）或绝对路径。
	Name string
	// Args 是参数，不经过 shell。
	Args []string
	// Stdin 是标准输入（iptables-restore 的输入），为空时不接标准输入。
	Stdin []byte
}

// String 返回给人读的写法（进步骤的说明与错误）。
func (c Command) String() string {
	return strings.Join(append([]string{c.Name}, c.Args...), " ")
}

// Output 是命令的输出。标准输出与标准错误分开：清理要解析 ip -j、tc -j 与 iptables-save 的标准输出，
// 混进标准错误里的告警会把解析弄坏。
type Output struct {
	Stdout []byte
	Stderr []byte
}

// Executor 在主机上运行命令。程序不存在时返回的错误要满足 errors.Is(err, exec.ErrNotFound)：可选的
// 工具（iptables-legacy、ip6tables）按此跳过。实现要服从 ctx 的取消。
type Executor interface {
	Run(ctx context.Context, cmd Command) (Output, error)
}

// hostPath 是运行命令时的 PATH：systemd 服务的环境里 PATH 可能不含 /usr/local/bin（StageArtifacts 把
// kubeadm、crictl、ctr 装在那里，lifecycle §9.7.3 第 4 步）与 sbin 目录（ip、tc、iptables）。
const hostPath = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"

// maxStdout 是保留的标准输出上限。清理解析的输出（几千个 lxc 接口的 ip -j link show、iptables-save）
// 远小于它；超出时报错而不是截断：截断的 JSON 或规则表解析出来的是错的。
const maxStdout = 32 << 20

// maxStderr 是保留的标准错误：只留末尾，进错误消息。
const maxStderr = 64 << 10

// errOutputTooLarge 表示命令的标准输出超过 maxStdout。
var errOutputTooLarge = errors.New("command output exceeds the limit")

// OSExecutor 用 os/exec 在本机运行命令。
type OSExecutor struct{}

var _ Executor = OSExecutor{}

// Run 实现 Executor。ctx 取消或到期时杀掉进程，最多再等 10 秒收回输出。
func (OSExecutor) Run(ctx context.Context, c Command) (Output, error) {
	name, err := lookPath(c.Name)
	if err != nil {
		return Output{}, err
	}
	cmd := exec.CommandContext(ctx, name, c.Args...)
	env := make([]string, 0, len(os.Environ())+1)
	for _, e := range os.Environ() {
		// LC_ALL=C：ip、tc 的出错文本与 systemctl 的状态词不随语言环境变化。
		if !strings.HasPrefix(e, "PATH=") && !strings.HasPrefix(e, "LC_ALL=") && !strings.HasPrefix(e, "LANG=") {
			env = append(env, e)
		}
	}
	cmd.Env = append(env, "PATH="+hostPath, "LC_ALL=C")
	if c.Stdin != nil {
		cmd.Stdin = bytes.NewReader(c.Stdin)
	}
	stdout := &limitBuffer{max: maxStdout}
	stderr := &tailBuffer{max: maxStderr}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.WaitDelay = 10 * time.Second
	// 超时连同子进程一起杀掉（见 procgroup 的说明）。
	procgroup.Apply(cmd)
	err = cmd.Run()
	if err == nil && stdout.over {
		err = fmt.Errorf("%w (%d bytes)", errOutputTooLarge, maxStdout)
	}
	return Output{Stdout: stdout.buf.Bytes(), Stderr: stderr.buf}, err
}

// lookPath 在 hostPath 里找程序。exec.Command 按本进程的 PATH 找程序，不看给子进程设的 PATH，而
// agent 的服务环境里 PATH 可能不含 /usr/local/bin。找不到时返回满足 errors.Is(err, exec.ErrNotFound)
// 的错误。
func lookPath(name string) (string, error) {
	if strings.Contains(name, "/") {
		return exec.LookPath(name)
	}
	for _, dir := range strings.Split(hostPath, ":") {
		if p, err := exec.LookPath(dir + "/" + name); err == nil {
			return p, nil
		}
	}
	return "", &exec.Error{Name: name, Err: exec.ErrNotFound}
}

// limitBuffer 收集至多 max 个字节，超出的丢弃并记下。
type limitBuffer struct {
	buf  bytes.Buffer
	max  int
	over bool
}

func (b *limitBuffer) Write(p []byte) (int, error) {
	if room := b.max - b.buf.Len(); len(p) > room {
		b.over = true
		if room > 0 {
			b.buf.Write(p[:room])
		}
		return len(p), nil
	}
	return b.buf.Write(p)
}

// tailBuffer 只保留写入内容的最后 max 个字节。
type tailBuffer struct {
	max int
	buf []byte
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.buf = append(b.buf, p...)
	if over := len(b.buf) - b.max; over > 0 {
		b.buf = append(b.buf[:0], b.buf[over:]...)
	}
	return len(p), nil
}

// commandError 把命令的失败与标准错误的末尾合在一起。
func commandError(c Command, out Output, err error) error {
	msg := strings.TrimSpace(string(out.Stderr))
	if len(msg) > 512 {
		msg = "…" + msg[len(msg)-512:]
	}
	if msg == "" {
		return fmt.Errorf("%s: %w", c, err)
	}
	return fmt.Errorf("%s: %w: %s", c, err, msg)
}

// notFound 表示程序不存在：按名字在 PATH 里找不到（exec.ErrNotFound），或者绝对路径不存在（exec.Error
// 包着 fs.ErrNotExist）。程序存在而运行失败时不算。
func notFound(err error) bool {
	if errors.Is(err, exec.ErrNotFound) {
		return true
	}
	var ee *exec.Error
	return errors.As(err, &ee) && errors.Is(ee.Err, fs.ErrNotExist)
}
