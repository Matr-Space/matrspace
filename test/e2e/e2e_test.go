//go:build e2e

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

package e2e

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// 本文件只在 -tags e2e 时编译，默认的 go test ./... 不包含它。运行前先用 make kind-up 拉起三个集群：
//
//	make kind-up
//	go test -tags e2e ./test/e2e/... -count=1 -v
//
// 脚手架阶段只用 kubectl 检查集群，不引入 client-go；真实用例需要类型化客户端时，
// 改用根 module 已有的 controller-runtime 客户端。

const (
	// envKubeconfigDir 指定三个集群的 kubeconfig 所在目录，默认为 <仓库根>/hack/.kube（hack/kind-up.sh 写入）。
	envKubeconfigDir = "MATR_E2E_KUBECONFIG_DIR"
	// envKubectl 指定 kubectl 的路径，默认取 PATH 里的 kubectl；与 Makefile 的 KUBECTL 变量同名。
	envKubectl = "KUBECTL"

	// commandTimeout 是单条 kubectl 命令的超时。
	commandTimeout = 30 * time.Second
)

// cluster 是 hack/kind-up.sh 拉起的一个 kind 集群。
type cluster struct {
	// name 是 kind 集群名；kubeconfig 文件为 <kubeconfig 目录>/<name>.kubeconfig。
	name string
	// namespaces 是测试要求存在的命名空间（除 kube-system 外由 hack/kind-up.sh 预先创建）。
	namespaces []string
}

// clusters 与 hack/lib/kind.sh 里的集群清单与预建命名空间保持一致。
//
// hub 上的 matr-platform 是 RFC 0001 §14 的平台命名空间，本地开发暂把内核也装在这里（内核的落点待定，见
// charts/matrspace/README.md）；成员集群上的 matr-system 是 agent 与它全部身份所在的命名空间（RFC 0002 §7.1）。
var clusters = []cluster{
	{name: "matr-hub", namespaces: []string{"kube-system", "matr-platform"}},
	{name: "matr-member-1", namespaces: []string{"kube-system", "matr-system"}},
	{name: "matr-member-2", namespaces: []string{"kube-system", "matr-system"}},
}

func TestMain(m *testing.M) {
	if _, err := exec.LookPath(kubectlPath()); err != nil {
		fmt.Fprintf(os.Stderr, "找不到 kubectl（%s）：%v。可用环境变量 %s 指定路径\n", kubectlPath(), err, envKubectl)
		os.Exit(1)
	}
	os.Exit(m.Run())
}

// kubectlPath 返回要执行的 kubectl。
func kubectlPath() string {
	if p := os.Getenv(envKubectl); p != "" {
		return p
	}
	return "kubectl"
}

// kubeconfigPath 返回集群 c 的 kubeconfig 路径；文件不存在时让测试失败并提示先拉起集群。
func kubeconfigPath(t *testing.T, c cluster) string {
	t.Helper()
	dir := os.Getenv(envKubeconfigDir)
	if dir == "" {
		// go test 的工作目录是本包所在的 test/e2e。
		abs, err := filepath.Abs(filepath.Join("..", "..", "hack", ".kube"))
		if err != nil {
			t.Fatalf("解析 kubeconfig 目录：%v", err)
		}
		dir = abs
	}
	path := filepath.Join(dir, c.name+".kubeconfig")
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("找不到集群 %s 的 kubeconfig：%v。先运行 make kind-up，或用环境变量 %s 指定目录", c.name, err, envKubeconfigDir)
	}
	return path
}

// kubectl 以集群 c 的 kubeconfig 执行一条 kubectl 命令，返回标准输出。
func kubectl(t *testing.T, c cluster, args ...string) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), commandTimeout)
	defer cancel()

	full := append([]string{"--kubeconfig", kubeconfigPath(t, c), "--request-timeout", "20s"}, args...)
	cmd := exec.CommandContext(ctx, kubectlPath(), full...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return stdout.String(), fmt.Errorf("kubectl %s：%w：%s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}
