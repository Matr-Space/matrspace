//go:build integration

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

package supplychain

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

// 环境变量（make test-integration-supplychain 设好前三个；CI 另设 MATR_REQUIRE_INTEGRATION=1）。
const (
	// envRequire 为 1 时，docker 或 cosign 不可用就失败而不是跳过：CI 用它保证这些用例一定真跑（与 envtest 的
	// MATR_REQUIRE_ENVTEST 同一个用意）。
	envRequire = "MATR_REQUIRE_INTEGRATION"
	// envDocker 是 docker 命令，默认 PATH 里的 docker（与 Makefile 的 DOCKER 变量对应）。
	envDocker = "MATR_INTEGRATION_DOCKER"
	// envCosign 是 cosign v3.1.6 的路径，默认 <仓库根>/bin/cosign（make cosign 下载并按 sha256 校验）。
	envCosign = "MATR_INTEGRATION_COSIGN"
	// envImageMirror 是 ghcr.io 的镜像站前缀（如 ghcr.m.daocloud.io）：访问不了 ghcr.io 时按同一个 digest 经它拉取，
	// docker 按 digest 校验内容，换前缀不改变拉到的东西。
	envImageMirror = "MATR_INTEGRATION_IMAGE_MIRROR"
)

const (
	// pullTimeout 是拉一个镜像的上限：ghcr.io 在有的网络里只有几十 KB/s。
	pullTimeout = 20 * time.Minute
	// dockerTimeout 是其余单条 docker 命令的上限。
	dockerTimeout = 2 * time.Minute
	// containerLabel 标记本测试建的容器，测试进程被杀、来不及清理时可以按它手工删除：
	//
	//	docker rm -f -v $(docker ps -aq --filter label=com.matrspace.test=supplychain-integration)
	containerLabel = "com.matrspace.test=supplychain-integration"
)

// skipOrFail 在环境不满足时跳过；设了 MATR_REQUIRE_INTEGRATION=1 时失败。
func skipOrFail(t testing.TB, format string, args ...any) {
	t.Helper()
	msg := fmt.Sprintf(format, args...)
	if os.Getenv(envRequire) == "1" {
		t.Fatalf("%s (%s=1, not skipping)", msg, envRequire)
	}
	t.Skip(msg)
}

func dockerCLI() string {
	if d := os.Getenv(envDocker); d != "" {
		return d
	}
	return "docker"
}

var dockerCheck = sync.OnceValue(func() error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, dockerCLI(), "version", "--format", "{{.Server.Os}}").CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s version: %w: %s", dockerCLI(), err, strings.TrimSpace(string(out)))
	}
	// 镜像钉的是 Linux 镜像的多架构索引；Windows 容器的守护进程跑不了它们。
	if serverOS := strings.TrimSpace(string(out)); serverOS != "linux" {
		return fmt.Errorf("docker server runs %s containers, need linux", serverOS)
	}
	return nil
})

// requireDocker 确认 docker 守护进程可用，否则跳过（或失败）。
func requireDocker(t testing.TB) {
	t.Helper()
	if err := dockerCheck(); err != nil {
		skipOrFail(t, "docker is not available: %v", err)
	}
}

// docker 运行一条 docker 命令，返回标准输出；失败时错误里带标准错误。
func docker(ctx context.Context, args ...string) (string, error) {
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, dockerCLI(), args...)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return stdout.String(), fmt.Errorf("docker %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}

func dockerT(t testing.TB, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), dockerTimeout)
	defer cancel()
	out, err := docker(ctx, args...)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// pinnedImageRE 是钉住的镜像引用：<仓库>@sha256:<64 位十六进制>，不带标签。
var pinnedImageRE = regexp.MustCompile(`^[a-z0-9.-]+(:[0-9]+)?/[a-z0-9._/-]+@sha256:[0-9a-f]{64}$`)

// mirrored 按 MATR_INTEGRATION_IMAGE_MIRROR 把 ghcr.io 换成镜像站前缀；digest 不变。
func mirrored(ref string) string {
	m := strings.TrimSuffix(os.Getenv(envImageMirror), "/")
	if m == "" {
		return ref
	}
	if rest, ok := strings.CutPrefix(ref, "ghcr.io/"); ok {
		return m + "/" + rest
	}
	return ref
}

var (
	pullMu sync.Mutex
	pulls  = map[string]*pullResult{}
)

type pullResult struct {
	once sync.Once
	err  error
}

// pullImage 拉一个按 digest 钉住的镜像（同一进程里每个镜像只拉一次，并行的用例等同一次拉取）。本地已有时 docker
// 不重新下载。拉取经镜像站时 docker 仍按 digest 校验。
func pullImage(t testing.TB, ref string) string {
	t.Helper()
	if !pinnedImageRE.MatchString(ref) {
		t.Fatalf("image %s is not pinned by digest", ref)
	}
	ref = mirrored(ref)
	pullMu.Lock()
	p, ok := pulls[ref]
	if !ok {
		p = &pullResult{}
		pulls[ref] = p
	}
	pullMu.Unlock()
	p.once.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), pullTimeout)
		defer cancel()
		if _, err := docker(ctx, "image", "inspect", "--format", "{{.Id}}", ref); err == nil {
			return
		}
		start := time.Now()
		_, p.err = docker(ctx, "pull", "--quiet", ref)
		if p.err == nil {
			t.Logf("pulled %s in %s", ref, time.Since(start).Round(time.Second))
		}
	})
	if p.err != nil {
		t.Fatalf("pull %s: %v (set %s to pull through a mirror)", ref, p.err, envImageMirror)
	}
	return ref
}

// container 是一个测试用的容器：只把容器里的 5000/TCP 发布到宿主机回环地址的随机端口上。
type container struct {
	name string
	// host 是宿主机上访问它的 127.0.0.1:<端口>。
	host string
}

// containerSpec 描述要启动的容器。
type containerSpec struct {
	// purpose 进容器名，便于看日志时认出是哪一个。
	purpose string
	image   string
	// files 是要放进容器的目录：宿主机目录 → 容器里的目标目录（目标的上级目录必须已存在）。用 docker cp 而不是
	// 绑定挂载：Docker Desktop、colima、rootless 守护进程未必共享宿主机的临时目录。
	files map[string]string
	// volumes 是匿名卷的挂载点（数据目录），容器删除时一并删除。
	volumes []string
	// cmd 覆盖镜像的 CMD（入口不变）。
	cmd []string
}

// startContainer 创建、填充并启动容器，等它的端口发布出来；测试结束时删除容器与它的卷，失败时先打印日志。
func startContainer(t testing.TB, spec containerSpec) *container {
	t.Helper()
	ref := pullImage(t, spec.image)
	suffix := make([]byte, 4)
	if _, err := rand.Read(suffix); err != nil {
		t.Fatal(err)
	}
	c := &container{name: "matr-it-" + spec.purpose + "-" + hex.EncodeToString(suffix)}
	args := []string{"create", "--name", c.name, "--label", containerLabel, "-p", "127.0.0.1::5000"}
	for _, v := range spec.volumes {
		args = append(args, "-v", v)
	}
	args = append(args, ref)
	args = append(args, spec.cmd...)
	dockerT(t, args...)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), dockerTimeout)
		defer cancel()
		if t.Failed() {
			if logs, err := docker(ctx, "logs", "--tail", "60", c.name); err == nil {
				t.Logf("last log lines of %s:\n%s", c.name, logs)
			}
		}
		if _, err := docker(ctx, "rm", "-f", "-v", c.name); err != nil {
			t.Logf("remove container: %v", err)
		}
	})
	for src, dst := range spec.files {
		// <目录>/. 把目录的内容复制进目标目录（目标不存在时建它）。
		dockerT(t, "cp", filepath.Clean(src)+string(filepath.Separator)+".", c.name+":"+dst)
	}
	dockerT(t, "start", c.name)
	// 端口在容器启动后才发布；Docker Desktop 上偶尔要等一下。
	deadline := time.Now().Add(30 * time.Second)
	for {
		ctx, cancel := context.WithTimeout(context.Background(), dockerTimeout)
		out, err := docker(ctx, "port", c.name, "5000/tcp")
		cancel()
		if err == nil {
			for line := range strings.Lines(out) {
				if h := strings.TrimSpace(line); strings.HasPrefix(h, "127.0.0.1:") {
					c.host = h
				}
			}
		}
		if c.host != "" {
			return c
		}
		if time.Now().After(deadline) {
			state, _ := docker(context.Background(), "inspect", "--format", "{{.State.Status}} exit={{.State.ExitCode}}", c.name)
			t.Fatalf("container %s published no port for 5000/tcp (state %s): %v", c.name, strings.TrimSpace(state), err)
		}
		time.Sleep(500 * time.Millisecond)
	}
}

// logs 返回容器的全部日志（标准输出与标准错误）。
func (c *container) logs(t testing.TB) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), dockerTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, dockerCLI(), "logs", c.name)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("docker logs %s: %v", c.name, err)
	}
	return string(out)
}

// repoRoot 是仓库根目录（含 hack/boilerplate.go.txt 的目录）。
func repoRoot(t testing.TB) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "hack", "boilerplate.go.txt")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal(errors.New("repository root (the directory with hack/boilerplate.go.txt) not found"))
		}
		dir = parent
	}
}

// writeFile 写一个只有本用户可读写的文件。
func writeFile(t testing.TB, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}
