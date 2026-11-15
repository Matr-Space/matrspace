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

// Package envtestutil 给控制器的 envtest 测试（总体设计 10.2 的测试分层第二层）找资产与 CRD 目录。
// 只供 _test.go 使用。
//
// envtest 资产（kube-apiserver 与 etcd）只从本地取，测试里不下载：
//
//  1. 环境变量 KUBEBUILDER_ASSETS（make test 会设置）；
//  2. bin/setup-envtest 在 bin/k8s/ 里找已下载的资产（-i，不联网）。
//
// 都找不到时跳过测试并提示先运行 make envtest；设了 MATR_REQUIRE_ENVTEST=1 时改为失败，
// CI 的 test 步骤设它，保证 envtest 在 CI 里一定真跑。
package envtestutil

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	// DefaultK8sVersion 与根 Makefile 的 ENVTEST_K8S_VERSION 一致。
	DefaultK8sVersion = "1.37"

	// RequireEnv 设为 1 时，找不到 envtest 资产即失败而不是跳过。
	RequireEnv = "MATR_REQUIRE_ENVTEST"
)

// Assets 返回 envtest 资产目录；找不到时按 MATR_REQUIRE_ENVTEST 跳过或失败。
func Assets(t testing.TB) string {
	t.Helper()
	if p := os.Getenv("KUBEBUILDER_ASSETS"); p != "" {
		return p
	}
	p, err := localAssets()
	if err == nil {
		// envtest 只要看到 KUBEBUILDER_ASSETS 这个变量（哪怕是空串，make test 在找不到资产时就会这样设），
		// 就不再看 BinaryAssetsDirectory，所以这里把它设成找到的目录。
		t.Setenv("KUBEBUILDER_ASSETS", p)
		return p
	}
	msg := fmt.Sprintf("找不到 envtest 资产（%v）：先运行 make envtest，或设置 KUBEBUILDER_ASSETS", err)
	if os.Getenv(RequireEnv) == "1" {
		t.Fatalf("%s=1：%s", RequireEnv, msg)
	}
	t.Skipf("跳过 envtest 测试：%s", msg)
	return ""
}

// KernelCRDDir 返回内核 CRD 的目录 config/crd/bases（make generate 生成）。
func KernelCRDDir(t testing.TB) string {
	t.Helper()
	return filepath.Join(RootDir(t), "config", "crd", "bases")
}

// ProviderCRDDir 返回已有主机 provider（集群生命周期系统扩展）CRD 的目录
// providers/host/config/crd/bases（make generate 生成）。
func ProviderCRDDir(t testing.TB) string {
	t.Helper()
	return filepath.Join(RootDir(t), "providers", "host", "config", "crd", "bases")
}

// RootDir 返回仓库根目录：从当前目录向上找到含 hack/boilerplate.go.txt 的目录。
func RootDir(t testing.TB) string {
	t.Helper()
	root, err := findRoot()
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func findRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("取当前目录失败：%w", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "hack", "boilerplate.go.txt")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("找不到仓库根目录（含 hack/boilerplate.go.txt 的目录）")
		}
		dir = parent
	}
}

// localAssets 用 bin/setup-envtest 的 -i 在 bin/k8s/ 里找已下载的资产，不联网。
func localAssets() (string, error) {
	root, err := findRoot()
	if err != nil {
		return "", err
	}
	binDir := filepath.Join(root, "bin")
	tool := filepath.Join(binDir, "setup-envtest")
	if _, err := os.Stat(tool); err != nil {
		return "", fmt.Errorf("没有 %s，先运行 make tools", tool)
	}
	version := os.Getenv("ENVTEST_K8S_VERSION")
	if version == "" {
		version = DefaultK8sVersion
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, tool, "use", version, "--bin-dir", binDir, "-i", "-p", "path")
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("bin/k8s/ 里没有 Kubernetes %s 的资产：%w: %s", version, err, strings.TrimSpace(stderr.String()))
	}
	p := strings.TrimSpace(stdout.String())
	if p == "" {
		return "", errors.New("setup-envtest 没有输出资产路径")
	}
	return p, nil
}
