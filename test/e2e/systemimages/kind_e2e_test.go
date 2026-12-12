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

package systemimages

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	corev1 "k8s.io/api/core/v1"
	"oras.land/oras-go/v2/content/memory"

	"matrspace.com/matrspace/internal/hostops"
	"matrspace.com/matrspace/internal/supplychain/oci"
)

// 本文件只在 -tags e2e 时编译。先用 make kind-up 拉起 kind 集群（hub 为 matr-hub），再
//
//	go test -tags e2e ./test/e2e/systemimages/... -count=1 -v
//
// 环境变量：
const (
	// envKubeconfigDir 同 test/e2e：kubeconfig 目录，默认 <仓库根>/hack/.kube。
	envKubeconfigDir = "MATR_E2E_KUBECONFIG_DIR"
	// envKubectl 同 test/e2e：kubectl 的路径。
	envKubectl = "KUBECTL"
	// envContainerCLI 是进入 kind 节点用的命令（kind 节点是容器），默认 docker；用 podman 的 kind 可设为 podman。
	envContainerCLI = "MATR_E2E_CONTAINER_CLI"
	// envCluster 是被审计或做导入试验的集群，默认 matr-hub。
	envCluster = "MATR_E2E_SYSTEMIMAGES_CLUSTER"
	// envProfile 是审计规则：hub（默认）或 member。
	envProfile = "MATR_E2E_SYSTEMIMAGES_PROFILE"
	// envImages 是镜像表（LoadImages 的格式，由验过签的版本清单导出）。没有时 TestSystemImagesAudit 跳过。
	envImages = "MATR_E2E_SYSTEM_IMAGES"
	// envRegistryPrefix 是 hub 仓库的 <地址>/<前缀>，审计系统扩展命名空间的来源用。
	envRegistryPrefix = "MATR_E2E_REGISTRY_PREFIX"

	commandTimeout = 2 * time.Minute
)

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func kubeconfig(t *testing.T, cluster string) string {
	t.Helper()
	dir := os.Getenv(envKubeconfigDir)
	if dir == "" {
		abs, err := filepath.Abs(filepath.Join("..", "..", "..", "hack", ".kube"))
		if err != nil {
			t.Fatal(err)
		}
		dir = abs
	}
	p := filepath.Join(dir, cluster+".kubeconfig")
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("找不到集群 %s 的 kubeconfig：%v。先运行 make kind-up，或用环境变量 %s 指定目录", cluster, err, envKubeconfigDir)
	}
	return p
}

// run 执行一条命令，返回标准输出；失败时错误里带标准错误。
func run(ctx context.Context, stdin io.Reader, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin = stdin
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.WaitDelay = 10 * time.Second
	if err := cmd.Run(); err != nil {
		return stdout.Bytes(), fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return stdout.Bytes(), nil
}

func kubectlJSON(t *testing.T, cluster string, out any, args ...string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), commandTimeout)
	defer cancel()
	full := append([]string{"--kubeconfig", kubeconfig(t, cluster), "--request-timeout", "60s"}, args...)
	data, err := run(ctx, nil, envOr(envKubectl, "kubectl"), append(full, "-o", "json")...)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, out); err != nil {
		t.Fatalf("kubectl %s: %v", strings.Join(args, " "), err)
	}
}

// nodeExec 返回在 kind 节点里运行命令的 Exec（hostops.ImportOptions.Exec 的形状）：docker exec [-i] <节点> …。
func nodeExec(node string) func(ctx context.Context, stdin io.Reader, name string, args ...string) ([]byte, error) {
	return func(ctx context.Context, stdin io.Reader, name string, args ...string) ([]byte, error) {
		full := []string{"exec"}
		if stdin != nil {
			full = append(full, "-i")
		}
		full = append(append(full, node, name), args...)
		return run(ctx, stdin, envOr(envContainerCLI, "docker"), full...)
	}
}

// TestSystemImagesAudit 审计一个集群的系统 Pod（supplychain §14.3）：需要镜像表，没有时跳过。kind 集群默认装的
// 系统镜像来自 kind 的节点镜像，不在任何版本清单里；由离线包装出来的集群（P4.3 的 kind 安装路径、实验室）才有
// 可比的镜像表。
func TestSystemImagesAudit(t *testing.T) {
	imagesFile := os.Getenv(envImages)
	if imagesFile == "" {
		t.Skipf("未设置 %s（版本清单导出的镜像表）：kind 默认的系统镜像不来自离线包，无从比对", envImages)
	}
	f, err := os.Open(imagesFile)
	if err != nil {
		t.Fatal(err)
	}
	images, err := LoadImages(f)
	_ = f.Close()
	if err != nil {
		t.Fatal(err)
	}
	cluster := envOr(envCluster, "matr-hub")
	profile := envOr(envProfile, "hub")
	registryPrefix := os.Getenv(envRegistryPrefix)
	var policies []NamespacePolicy
	switch p := profile; p {
	case "hub":
		policies = HubPolicies(registryPrefix)
	case "member":
		policies = MemberPolicies()
	default:
		t.Fatalf("%s=%q：只能是 hub 或 member", envProfile, p)
	}

	var nsList corev1.NamespaceList
	kubectlJSON(t, cluster, &nsList, "get", "namespaces")
	var namespaces []string
	for _, ns := range nsList.Items {
		namespaces = append(namespaces, ns.Name)
	}
	var pods []corev1.Pod
	for _, pol := range policies {
		if !slices.Contains(namespaces, pol.Namespace) {
			continue
		}
		var list corev1.PodList
		kubectlJSON(t, cluster, &list, "get", "pods", "-n", pol.Namespace)
		pods = append(pods, list.Items...)
	}
	// 系统扩展的组件必须按 digest 从 hub 仓库拉取（lc §11.2）；不知道仓库前缀就核对不了，直接失败而不是跑一遍
	// 满是 NotFromRegistry 的审计。
	if profile == "hub" && registryPrefix == "" && slices.ContainsFunc(pods, func(p corev1.Pod) bool { return p.Namespace == LifecycleNamespace }) {
		t.Fatalf("命名空间 %s 里有 Pod，但没有设置 %s（hub 仓库的 <地址>/<前缀>）：无从核对它们经 hub 仓库按 digest 拉取",
			LifecycleNamespace, envRegistryPrefix)
	}
	var nodes corev1.NodeList
	kubectlJSON(t, cluster, &nodes, "get", "nodes")
	nodeImages := map[string][]CRIImage{}
	for _, n := range nodes.Items {
		ctx, cancel := context.WithTimeout(t.Context(), commandTimeout)
		out, err := nodeExec(n.Name)(ctx, nil, "crictl", "images", "-o", "json")
		cancel()
		if err != nil {
			t.Fatalf("节点 %s：%v", n.Name, err)
		}
		if nodeImages[n.Name], err = ParseCRIImages(out); err != nil {
			t.Fatalf("节点 %s：%v", n.Name, err)
		}
	}

	findings := Audit(Input{Images: images, Policies: policies, Namespaces: namespaces, Pods: pods, NodeImages: nodeImages})
	for _, f := range findings {
		t.Error(f.String())
	}
	t.Logf("审计了集群 %s 的 %d 个 Pod、%d 个节点，发现 %d 条", cluster, len(pods), len(nodeImages), len(findings))
}

// TestImportImagesOnKindNode 在 kind 节点的 containerd 上跑 hostops.ImportImages：现场造一个单层镜像，导入两次
// （第二次验证幂等），核对 containerd 与 CRI 两层都看得到标签名与 digest 名、都钉住（ImportImages 自己就核对；
// 这里再按 crictl images 的视图独立确认一次）。
//
// 这是实现规格 supplychain §20 风险 5（ctr import --label 的语义只读过源码）在 kind 上的验证；kind 节点镜像里
// 的 containerd 版本不一定是发布元组的 2.3.8，实验室的验证（P1.8 检查点的可选项）另做。Pod 不拉取而直接
// 启动的那一半（lc §13.3 的 K0）由 X1-3b 做。
func TestImportImagesOnKindNode(t *testing.T) {
	cluster := envOr(envCluster, "matr-hub")
	var nodes corev1.NodeList
	kubectlJSON(t, cluster, &nodes, "get", "nodes")
	if len(nodes.Items) == 0 {
		t.Fatalf("集群 %s 没有节点", cluster)
	}
	node := nodes.Items[0]
	arch := node.Status.NodeInfo.Architecture
	inNode := nodeExec(node.Name)

	store := memory.New()
	canonical := fmt.Sprintf("registry.matrspace.invalid/matrspace/e2e-import-probe:t%d", time.Now().UnixNano())
	desc := pushProbeImage(t, store, arch, canonical)
	digestName := canonical[:strings.LastIndex(canonical, ":")] + "@" + desc.Digest.String()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
		defer cancel()
		if _, err := inNode(ctx, nil, hostops.DefaultCtrPath, "--namespace", "k8s.io", "images", "rm", canonical, digestName); err != nil {
			t.Logf("清理导入的试验镜像：%v", err)
		}
	})

	opts := hostops.ImportOptions{Platform: "linux/" + arch, Pin: true, Exec: inNode}
	for i := range 2 {
		ctx, cancel := context.WithTimeout(t.Context(), commandTimeout)
		err := hostops.ImportImages(ctx, store, []hostops.ImageRef{{Canonical: canonical, Desc: desc}}, opts)
		cancel()
		if err != nil {
			t.Fatalf("第 %d 次导入：%v", i+1, err)
		}
	}

	ctx, cancel := context.WithTimeout(t.Context(), commandTimeout)
	defer cancel()
	out, err := inNode(ctx, nil, hostops.DefaultCrictlPath, "images", "-o", "json")
	if err != nil {
		t.Fatal(err)
	}
	imgs, err := ParseCRIImages(out)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(imgs, func(c CRIImage) bool { return slices.Contains(c.RepoTags, canonical) })
	if i < 0 {
		t.Fatalf("CRI 的镜像列表里没有 %s", canonical)
	}
	if !imgs[i].Pinned || !slices.Contains(imgs[i].RepoDigests, digestName) {
		t.Errorf("CRI 视图 = %+v，要求钉住且 repoDigests 含 %s", imgs[i], digestName)
	}
}

// pushProbeImage 造一个单层的 linux/<arch> 镜像：一个文本文件，配置带正确的 diff_id，ctr 能解包。
func pushProbeImage(t *testing.T, store *memory.Store, arch, canonical string) ocispec.Descriptor {
	t.Helper()
	ctx := t.Context()
	var layerTar bytes.Buffer
	tw := tar.NewWriter(&layerTar)
	body := []byte("MatrSpace hostops.ImportImages probe: " + canonical + "\n")
	if err := tw.WriteHeader(&tar.Header{Name: "probe.txt", Mode: 0o644, Size: int64(len(body)), ModTime: time.Unix(0, 0), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	if _, err := zw.Write(layerTar.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	layer, err := oci.PushBlob(ctx, store, ocispec.MediaTypeImageLayerGzip, gz.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := json.Marshal(ocispec.Image{
		Platform: ocispec.Platform{OS: "linux", Architecture: arch},
		RootFS:   ocispec.RootFS{Type: "layers", DiffIDs: []digest.Digest{digest.FromBytes(layerTar.Bytes())}},
		Config:   ocispec.ImageConfig{Cmd: []string{"/probe.txt"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	config, err := oci.PushBlob(ctx, store, ocispec.MediaTypeImageConfig, cfg)
	if err != nil {
		t.Fatal(err)
	}
	m, err := oci.PushManifest(ctx, store, ocispec.Manifest{Config: config, Layers: []ocispec.Descriptor{layer}})
	if err != nil {
		t.Fatal(err)
	}
	return m
}
