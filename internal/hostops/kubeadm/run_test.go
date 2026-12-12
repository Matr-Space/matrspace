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

package kubeadm

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"matrspace.com/matrspace/internal/hostops/cni"
	"matrspace.com/matrspace/internal/hostops/cni/cilium"
	"matrspace.com/matrspace/internal/hostops/kubevip"
)

// fakeHost 扮演主机：kubeadm、crictl 与 kubelet 重建静态 Pod 的行为，按根目录里的文件判断状态。
type fakeHost struct {
	t    *testing.T
	root string

	mu    sync.Mutex
	calls []string
	// version 是 kubeadm version -o short 的输出。
	version string
	// kubeadmErr 不为空时 kubeadm init/join 失败，输出 kubeadmOut。
	kubeadmErr error
	kubeadmOut string
	// kubeadmBlock 为真时 kubeadm 一直跑到 ctx 到期。
	kubeadmBlock bool
	// onKubeadm 在 kubeadm 运行时检查主机上的文件（比如 kube-vip 清单在不在）。
	onKubeadm func(root string)
	// restartAfter 是清单换成 admin.conf 之后，第几次 crictl ps 才看到新 Pod 的容器；负数表示永远不重启。
	restartAfter int
	sawAdmin     int
	// oldRestarts 为真时，换清单之后旧 Pod 的容器自己重启过：容器 ID 变了，Pod UID 没变（仍引用 super-admin.conf）。
	oldRestarts bool
	// oldUID 是引用 super-admin.conf 的那个 Pod 的 UID。
	oldUID string
	// noUIDLabel 为真时容器不带 Pod UID 标签。
	noUIDLabel bool
	crictlErr  error
}

// podUID 扮演 kubelet：静态 Pod 的 UID 由清单内容算出，清单一换 UID 就变。
func podUID(manifest []byte) string {
	sum := sha256.Sum256(manifest)
	return hex.EncodeToString(sum[:8])
}

// crictlPS 返回 crictl ps -o json 的输出，每个容器是 {ID, Pod UID}。
func (h *fakeHost) crictlPS(containers ...[2]string) []byte {
	type container struct {
		ID       string            `json:"id"`
		Metadata map[string]any    `json:"metadata"`
		Labels   map[string]string `json:"labels"`
	}
	list := struct {
		Containers []container `json:"containers"`
	}{Containers: []container{}}
	for _, c := range containers {
		labels := map[string]string{"io.kubernetes.container.name": "kube-vip", "io.kubernetes.pod.namespace": "kube-system"}
		if !h.noUIDLabel {
			labels[podUIDLabel] = c[1]
		}
		list.Containers = append(list.Containers, container{ID: c[0], Metadata: map[string]any{"name": "kube-vip", "attempt": 0}, Labels: labels})
	}
	b, err := json.Marshal(list)
	if err != nil {
		h.t.Fatal(err)
	}
	return b
}

func (h *fakeHost) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	h.mu.Lock()
	h.calls = append(h.calls, name+" "+strings.Join(args, " "))
	h.mu.Unlock()
	switch {
	case name == KubeadmBinary && len(args) > 0 && args[0] == "version":
		return []byte(h.version + "\n"), nil
	case name == KubeadmBinary:
		if h.onKubeadm != nil {
			h.onKubeadm(h.root)
		}
		if h.kubeadmBlock {
			<-ctx.Done()
			return []byte("waiting for the kubelet\n"), ctx.Err()
		}
		return []byte(h.kubeadmOut), h.kubeadmErr
	case name == CrictlBinary:
		if h.crictlErr != nil {
			return nil, h.crictlErr
		}
		manifest, readErr := os.ReadFile(filepath.Join(h.root, kubevip.ManifestPath))
		if errors.Is(readErr, fs.ErrNotExist) {
			return h.crictlPS(), nil
		} else if readErr != nil {
			h.t.Fatal(readErr)
		}
		uid := podUID(manifest)
		if !bytes.Contains(manifest, []byte(kubevip.AdminKubeconfig+"\n")) || !bytes.Contains(manifest, []byte("path: "+kubevip.AdminKubeconfig)) {
			h.oldUID = uid
			return h.crictlPS([2]string{"c-old", uid}), nil
		}
		h.sawAdmin++
		if h.restartAfter >= 0 && h.sawAdmin > h.restartAfter {
			return h.crictlPS([2]string{"c-new", uid}), nil
		}
		// kubelet 还没按新清单重建：运行的仍是旧 Pod。
		id := "c-old"
		if h.oldRestarts {
			id = "c-old-restarted"
		}
		return h.crictlPS([2]string{id, h.oldUID}), nil
	}
	h.t.Fatalf("意外的命令 %s %v", name, args)
	return nil, nil
}

type fakeRecorder struct{ entries []Entry }

func (r *fakeRecorder) Record(_ context.Context, e Entry) error {
	r.entries = append(r.entries, e)
	return nil
}

type fakeProbe struct {
	failures int
	calls    int
	endpoint string
	ca       []byte
}

func (p *fakeProbe) Readyz(_ context.Context, endpoint string, ca []byte) error {
	p.calls++
	p.endpoint, p.ca = endpoint, ca
	if p.calls <= p.failures {
		return errors.New("connection refused")
	}
	return nil
}

type runFixture struct {
	host  *fakeHost
	rec   *fakeRecorder
	probe *fakeProbe
	steps []Step
	env   Env
}

func newRunFixture(t *testing.T) *runFixture {
	root := t.TempDir()
	f := &runFixture{
		host:  &fakeHost{t: t, root: root, version: "v1.36.8"},
		rec:   &fakeRecorder{},
		probe: &fakeProbe{},
	}
	f.env = Env{
		Root: root, Exec: f.host, Recorder: f.rec, Probe: f.probe,
		Progress:       func(s Step, _ string) { f.steps = append(f.steps, s) },
		PollInterval:   time.Millisecond,
		VIPWaitTimeout: 5 * time.Second,
	}
	return f
}

func planFor(t *testing.T, name string) *Plan {
	t.Helper()
	data, o := provisionalCase(t, name)
	plan, err := ParseCloudConfig(data, FormatCloudConfig, o)
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

func cniPatterns() []cni.Pattern { return cilium.New().CleanupNames().Patterns() }

func countCategory(entries []Entry, category string) int {
	n := 0
	for _, e := range entries {
		if e.Category == category {
			n++
		}
	}
	return n
}

// withCNI 返回带 Cilium 适配器的 RunOptions（CNI 必填）。
func withCNI(vip *kubevip.Config) RunOptions {
	return RunOptions{KubeVIP: vip, CNI: cilium.New()}
}

func testVIP() *kubevip.Config {
	return &kubevip.Config{Address: "192.0.2.10", Port: 6443, Interface: "enp1s0", Image: "ghcr.io/kube-vip/kube-vip:v1.3.2"}
}

func readHostFile(t *testing.T, root, p string) ([]byte, fs.FileMode) {
	t.Helper()
	full := filepath.Join(root, p)
	b, err := os.ReadFile(full)
	if err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(full)
	if err != nil {
		t.Fatal(err)
	}
	return b, st.Mode().Perm()
}

// TestRunInitWithKubeVIP：首台控制面在 KubeVIPARP 下的完整顺序（RFC 0004 §9.3 第 1、2 步，lc §9.6）。
func TestRunInitWithKubeVIP(t *testing.T) {
	f := newRunFixture(t)
	plan := planFor(t, "init-cp")
	f.host.restartAfter = 2
	f.probe.failures = 1
	f.host.kubeadmOut = "Your Kubernetes control-plane has initialized successfully!\n" +
		"  kubeadm join 192.0.2.10:6443 --token abcdef.0123456789abcdef \\\n" +
		"\t--discovery-token-ca-cert-hash sha256:5b0e2f1c5b0e2f1c5b0e2f1c5b0e2f1c5b0e2f1c5b0e2f1c5b0e2f1c5b0e2f1c\n"
	superManifest, _ := kubevip.Manifest(*testVIP(), kubevip.SuperAdmin)
	f.host.onKubeadm = func(root string) {
		// kubeadm init 运行时，kube-vip 清单已经在，而且引用 super-admin.conf。
		b, err := os.ReadFile(filepath.Join(root, kubevip.ManifestPath))
		if err != nil || !bytes.Equal(b, superManifest) {
			t.Errorf("kubeadm init 时 kube-vip 清单应是 super-admin 版本（err=%v）", err)
		}
		cfg, _ := os.ReadFile(filepath.Join(root, InitConfigPath))
		if !bytes.Contains(cfg, []byte("advertiseAddress: 192.0.2.11")) {
			t.Error("kubeadm init 时配置应已补全")
		}
		// CNI 的名字在 kubeadm 之前已经登记（lc §9.2.4）。
		if n := countCategory(f.rec.entries, CategoryCNI); n != len(cniPatterns()) {
			t.Errorf("kubeadm 运行时已登记 %d 个 CNI 名字，期望 %d", n, len(cniPatterns()))
		}
	}

	res, err := Run(context.Background(), f.env, plan, withCNI(testVIP()))
	if err != nil {
		t.Fatal(err)
	}
	if res.Mode != ModeInit || res.NodeName != "xh1" {
		t.Fatalf("结果 %+v", res)
	}
	if strings.Contains(res.KubeadmOutput, "abcdef.0123456789abcdef") || strings.Contains(res.KubeadmOutput, "5b0e2f1c5b0e") {
		t.Fatalf("kubeadm 输出没有抹去令牌：%s", res.KubeadmOutput)
	}

	// 文件：内容、权限与 Plan 一致。
	for _, pf := range plan.Files {
		got, mode := readHostFile(t, f.env.Root, pf.Path)
		if !bytes.Equal(got, pf.Content) || mode != pf.Mode {
			t.Errorf("%s：权限 %#o（期望 %#o）或内容不同", pf.Path, mode, pf.Mode)
		}
	}
	adminManifest, _ := kubevip.Manifest(*testVIP(), kubevip.Admin)
	if got, mode := readHostFile(t, f.env.Root, kubevip.ManifestPath); !bytes.Equal(got, adminManifest) || mode != 0o600 {
		t.Errorf("最终的 kube-vip 清单应是 admin 版本、0600（得到 %#o）", mode)
	}
	if st, err := os.Stat(filepath.Join(f.env.Root, "etc/kubernetes/manifests")); err != nil || st.Mode().Perm() != 0o700 {
		t.Errorf("manifests 目录应是 0700：%v", err)
	}
	if got, _ := readHostFile(t, f.env.Root, SentinelPath); string(got) != "success\n" {
		t.Errorf("哨兵文件 %q", got)
	}
	if entries, _ := os.ReadDir(filepath.Join(f.env.Root, "run/kubeadm")); len(entries) != 1 {
		t.Errorf("/run/kubeadm 下应只有配置文件，没有临时文件：%v", entries)
	}

	// 命令：先核对版本，kubeadm 的参数固定，换清单前后各查一次 kube-vip 容器。
	wantInit := KubeadmBinary + " init --config /run/kubeadm/kubeadm.yaml --ignore-preflight-errors=" + strings.Join(IgnorePreflightErrors, ",") + " --v=2"
	if f.host.calls[0] != KubeadmBinary+" version -o short" || f.host.calls[1] != wantInit {
		t.Fatalf("命令顺序 %v", f.host.calls)
	}
	// 换清单之前列出所有状态的 kube-vip 容器（记下旧 Pod），之后只看运行中的。
	if !strings.HasPrefix(f.host.calls[2], CrictlBinary+" --runtime-endpoint "+CRISocket+" ps --name ^kube-vip$") || !strings.Contains(f.host.calls[2], " --all ") {
		t.Fatalf("换清单前应先查所有状态的 kube-vip 容器：%v", f.host.calls)
	}
	if !strings.Contains(f.host.calls[3], " --state running ") {
		t.Fatalf("换清单之后只看运行中的 kube-vip 容器：%v", f.host.calls)
	}
	if f.probe.calls != 2 || f.probe.endpoint != "192.0.2.10:6443" {
		t.Fatalf("端点探测 %d 次、端点 %s", f.probe.calls, f.probe.endpoint)
	}
	if ca, _ := plan.File(PKIDir + "/ca.crt"); !bytes.Equal(f.probe.ca, ca.Content) {
		t.Fatal("端点应按集群 CA 校验")
	}

	// 安装清单：引导数据的文件、CNI 的名字模式（没有摘要）、两次 kube-vip、哨兵（带摘要）。
	var kubeVIPWrites int
	var cniEntries []cni.Pattern
	for _, e := range f.rec.entries {
		if e.Category == CategoryCNI {
			if e.Digest != "" {
				t.Errorf("CNI 名字模式不带摘要：%+v", e)
			}
			cniEntries = append(cniEntries, cni.Pattern{Kind: e.Kind, Path: e.Path})
			continue
		}
		if e.Kind != KindFile || !strings.HasPrefix(e.Digest, "sha256:") || len(e.Digest) != 71 {
			t.Errorf("清单条目 %+v", e)
		}
		if e.Path == kubevip.ManifestPath {
			kubeVIPWrites++
			if e.Category != CategoryNodeConfig {
				t.Errorf("kube-vip 清单的类别 %s", e.Category)
			}
		} else if e.Category != CategoryKubeadmGenerated {
			t.Errorf("%s 的类别 %s", e.Path, e.Category)
		}
	}
	if kubeVIPWrites != 2 || len(f.rec.entries) != len(plan.Files)+3+len(cniPatterns()) {
		t.Fatalf("清单条目 %d 条（kube-vip %d 次）", len(f.rec.entries), kubeVIPWrites)
	}
	if !slices.Equal(cniEntries, cniPatterns()) || !slices.Contains(cniEntries, cni.Pattern{Kind: cni.KindDir, Path: "/sys/fs/bpf/cilium"}) {
		t.Fatalf("CNI 名字 %v，期望 %v（/sys/fs/bpf/cilium 是目录）", cniEntries, cniPatterns())
	}
	wantSteps := []Step{StepValidate, StepWriteFiles, StepKubeVIP, StepKubeadm, StepKubeVIP, StepFinalize}
	if !slices.Equal(f.steps, wantSteps) {
		t.Fatalf("步骤 %v，期望 %v", f.steps, wantSteps)
	}
}

// TestRunJoinControlPlane：其余控制面在 join 成功之后才写 admin.conf 的清单（lc L-9）。
func TestRunJoinControlPlane(t *testing.T) {
	f := newRunFixture(t)
	plan := planFor(t, "join-cp")
	plan.Verbosity = 5
	f.host.onKubeadm = func(root string) {
		if _, err := os.Stat(filepath.Join(root, kubevip.ManifestPath)); err == nil {
			t.Error("kubeadm join 之前不应写 kube-vip 清单")
		}
	}
	if _, err := Run(context.Background(), f.env, plan, withCNI(testVIP())); err != nil {
		t.Fatal(err)
	}
	admin, _ := kubevip.Manifest(*testVIP(), kubevip.Admin)
	if got, _ := readHostFile(t, f.env.Root, kubevip.ManifestPath); !bytes.Equal(got, admin) {
		t.Fatal("join 之后应写 admin 版本的 kube-vip 清单")
	}
	// 引导数据要求 --v 5 也照样用 --v=2：日志级别不由 hub 定。
	if !strings.HasSuffix(f.host.calls[1], " --v=2") || !strings.Contains(f.host.calls[1], " join --config "+JoinConfigPath+" ") {
		t.Fatalf("kubeadm 参数 %s", f.host.calls[1])
	}
	for _, c := range f.host.calls {
		if strings.HasPrefix(c, CrictlBinary) {
			t.Fatal("join 的控制面不等 kube-vip 重启")
		}
	}
}

// TestRunJoinWorker：工作节点没有 kube-vip，也不许给它 kube-vip 参数。
func TestRunJoinWorker(t *testing.T) {
	f := newRunFixture(t)
	plan := planFor(t, "join-worker")
	if _, err := Run(context.Background(), f.env, plan, withCNI(testVIP())); err == nil || !strings.Contains(err.Error(), "only written on control planes") {
		t.Fatalf("工作节点带 kube-vip 应当报错：%v", err)
	}
	if res, err := Run(context.Background(), f.env, plan, withCNI(nil)); err != nil || res.Mode != ModeJoinWorker {
		t.Fatalf("%v %v", res, err)
	}
	if _, err := os.Stat(filepath.Join(f.env.Root, kubevip.ManifestPath)); err == nil {
		t.Fatal("工作节点不应有 kube-vip 清单")
	}
	if _, err := os.Stat(filepath.Join(f.env.Root, "etc/kubernetes/pki")); err == nil {
		t.Fatal("工作节点不应写证书目录")
	}
}

// TestRunRefusesBeforeWriting：这几种错误都在写任何文件之前发现，主机上什么也没写。
func TestRunRefusesBeforeWriting(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(f *runFixture)
		opts  RunOptions
		want  string
	}{
		{"已有节点身份", func(f *runFixture) {
			p := filepath.Join(f.env.Root, "etc/kubernetes/admin.conf")
			_ = os.MkdirAll(filepath.Dir(p), 0o755)
			_ = os.WriteFile(p, []byte("x"), 0o600)
		}, withCNI(nil), "already has a Kubernetes node identity"},
		{"已落盘的 kubeadm 版本不对", func(f *runFixture) { f.host.version = "v1.36.7" }, withCNI(nil), "Machine version is v1.36.8"},
		{"kube-vip 地址不是端点", func(*runFixture) {}, withCNI(&kubevip.Config{Address: "192.0.2.20", Port: 6443, Interface: "enp1s0", Image: "ghcr.io/kube-vip/kube-vip:v1.3.2"}), "control plane endpoint 192.0.2.10:6443"},
		{"kube-vip 参数不合法", func(*runFixture) {}, withCNI(&kubevip.Config{Address: "192.0.2.10", Port: 6443, Interface: "a/b", Image: "ghcr.io/kube-vip/kube-vip:v1.3.2"}), "interface"},
		{"没有 CNI 适配器", func(*runFixture) {}, RunOptions{}, "RunOptions.CNI is required"},
		{"CNI 的清理名单太宽", func(*runFixture) {}, RunOptions{CNI: broadCNI{}}, "cleanup path"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newRunFixture(t)
			tc.setup(f)
			before := hostTree(t, f.env.Root)
			_, err := Run(context.Background(), f.env, planFor(t, "init-cp"), tc.opts)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("得到 %v，期望含 %q", err, tc.want)
			}
			assertNothingWritten(t, f, before)
		})
	}
}

// broadCNI 的清理名单要删根目录。
type broadCNI struct{ cilium.Adapter }

func (broadCNI) CleanupNames() cni.CleanupSpec { return cni.CleanupSpec{Dirs: []string{"/"}} }

// hostTree 列出根目录下的所有路径。
func hostTree(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(root, func(p string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		out = append(out, strings.TrimPrefix(p, root))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// assertNothingWritten 断言主机上的文件与 before 相同、什么也没登记。
func assertNothingWritten(t *testing.T, f *runFixture, before []string) {
	t.Helper()
	if len(f.rec.entries) != 0 {
		t.Fatalf("不应登记任何东西：%v", f.rec.entries)
	}
	if after := hostTree(t, f.env.Root); !slices.Equal(after, before) {
		t.Fatalf("不应写任何文件：之前 %v，之后 %v", before, after)
	}
}

// TestRunRejectsTamperedPlan：Run 不信任传进来的 Plan（调用方改过，或者从存储里读回）：路径、权限、配置文件
// 与角色不再满足解析契约时，写任何文件、运行任何命令之前就拒绝。
func TestRunRejectsTamperedPlan(t *testing.T) {
	for _, tc := range []struct {
		name   string
		golden string
		mutate func(p *Plan)
		want   string
	}{
		{"静态 Pod 目录", "init-cp", func(p *Plan) {
			p.Files = append(p.Files, File{Path: "/etc/kubernetes/manifests/x.yaml", Mode: 0o600, Content: []byte("apiVersion: v1\nkind: Pod\n")})
		}, "may never write"},
		{"平台配置目录", "join-cp", func(p *Plan) {
			p.Files = append(p.Files, File{Path: "/etc/kubernetes/matrspace/audit.yaml", Mode: 0o600})
		}, "may never write"},
		{"跑出根目录", "join-worker", func(p *Plan) { p.Files[0].Path = "/run/kubeadm/../../../etc/cron.d/x" }, "clean absolute"},
		{"相对路径", "join-worker", func(p *Plan) { p.Files[0].Path = "etc/cron.d/x" }, "clean absolute"},
		{"路径表以外", "join-worker", func(p *Plan) { p.Files[0].Path = "/etc/cron.d/x" }, "not in the allowed path table"},
		{"同一路径两次", "join-worker", func(p *Plan) { p.Files = append(p.Files, p.Files[0]) }, "listed twice"},
		{"权限超过 0640", "join-worker", func(p *Plan) { p.Files[0].Mode = 0o755 }, "exceeds"},
		{"私钥组可读", "init-cp", func(p *Plan) {
			i := slices.IndexFunc(p.Files, func(f File) bool { return f.Path == PKIDir+"/ca.key" })
			p.Files[i].Mode = 0o640
		}, "private key"},
		{"工作节点带 CA", "join-worker", func(p *Plan) {
			p.Files = append(p.Files, File{Path: PKIDir + "/ca.key", Mode: 0o600, Content: []byte("x")})
		}, "a worker must not receive"},
		{"控制面缺 CA", "join-cp", func(p *Plan) {
			p.Files = slices.DeleteFunc(p.Files, func(f File) bool { return f.Path == PKIDir+"/sa.key" })
		}, "sa.key is missing"},
		{"配置路径不是固定的", "init-cp", func(p *Plan) { p.ConfigPath = "/tmp/kubeadm.yaml" }, "config path"},
		{"配置路径与模式不符", "init-cp", func(p *Plan) { p.ConfigPath = JoinConfigPath }, "does not match mode"},
		{"模式改成工作节点", "init-cp", func(p *Plan) { p.Mode = ModeJoinWorker }, "does not match mode"},
		{"未知模式", "join-worker", func(p *Plan) { p.Mode = "Reset" }, "mode"},
		{"缺配置文件", "join-worker", func(p *Plan) {
			p.Files = slices.DeleteFunc(p.Files, func(f File) bool { return f.Path == JoinConfigPath })
		}, "is missing"},
		{"端点", "join-worker", func(p *Plan) { p.Endpoint = "192.0.2.10" }, "host:port"},
		{"版本", "join-worker", func(p *Plan) { p.KubernetesVersion = "v1.36.8; rm -rf /" }, "kubernetes version"},
		{"节点名", "join-worker", func(p *Plan) { p.NodeName = "../x" }, "node name"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newRunFixture(t)
			plan := planFor(t, tc.golden)
			if err := plan.Validate(); err != nil {
				t.Fatalf("ParseCloudConfig 产生的 Plan 应当通过核对：%v", err)
			}
			tc.mutate(plan)
			before := hostTree(t, f.env.Root)
			_, err := Run(context.Background(), f.env, plan, withCNI(nil))
			if err == nil || !strings.Contains(err.Error(), "invalid plan") || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("得到 %v，期望含 %q", err, tc.want)
			}
			if len(f.host.calls) != 0 {
				t.Fatalf("不应运行任何命令：%v", f.host.calls)
			}
			assertNothingWritten(t, f, before)
		})
	}
}

// TestRunKubeadmFailure：kubeadm 失败时报出抹去机密的输出，不写哨兵，不等 kube-vip。
func TestRunKubeadmFailure(t *testing.T) {
	f := newRunFixture(t)
	f.host.kubeadmErr = errors.New("exit status 1")
	f.host.kubeadmOut = "[preflight] Running pre-flight checks\nerror execution phase preflight: [preflight] Some fatal errors occurred:\n" +
		"\t[ERROR Port-6443]: Port 6443 is in use\nkubeadm join 192.0.2.10:6443 --token=abcdef.0123456789abcdef --certificate-key 0123abcd\n"
	_, err := Run(context.Background(), f.env, planFor(t, "init-cp"), withCNI(testVIP()))
	if err == nil || !strings.Contains(err.Error(), "Port 6443 is in use") || !strings.Contains(err.Error(), "kubeadm init failed") {
		t.Fatalf("得到 %v", err)
	}
	if strings.Contains(err.Error(), "abcdef.0123456789abcdef") || strings.Contains(err.Error(), "0123abcd") {
		t.Fatalf("错误里带出了令牌或证书密钥：%v", err)
	}
	if _, err := os.Stat(filepath.Join(f.env.Root, SentinelPath)); err == nil {
		t.Fatal("失败时不应写哨兵")
	}
	for _, c := range f.host.calls {
		if strings.HasPrefix(c, CrictlBinary) {
			t.Fatal("失败时不应等 kube-vip")
		}
	}
}

// TestRunTimeouts：kubeadm 超过时限、kube-vip 一直没有重启，都报出原因。
func TestRunTimeouts(t *testing.T) {
	f := newRunFixture(t)
	f.host.kubeadmBlock = true
	f.env.KubeadmTimeout = 50 * time.Millisecond
	_, err := Run(context.Background(), f.env, planFor(t, "join-worker"), withCNI(nil))
	if err == nil || !strings.Contains(err.Error(), "did not finish within 50ms") {
		t.Fatalf("得到 %v", err)
	}

	f = newRunFixture(t)
	f.host.restartAfter = -1
	f.env.VIPWaitTimeout = 50 * time.Millisecond
	_, err = Run(context.Background(), f.env, planFor(t, "init-cp"), withCNI(testVIP()))
	if err == nil || !strings.Contains(err.Error(), "not ready within 50ms") || !strings.Contains(err.Error(), "not been restarted") {
		t.Fatalf("得到 %v", err)
	}
	if _, err := os.Stat(filepath.Join(f.env.Root, SentinelPath)); err == nil {
		t.Fatal("端点没有恢复时不应写哨兵")
	}

	// 换清单之后旧 Pod 的容器自己重启了（新的容器 ID、同一个 Pod UID，仍引用 super-admin.conf）：不算 kube-vip
	// 已按 admin.conf 重建，不去查端点。
	f = newRunFixture(t)
	f.host.restartAfter = -1
	f.host.oldRestarts = true
	f.env.VIPWaitTimeout = 50 * time.Millisecond
	_, err = Run(context.Background(), f.env, planFor(t, "init-cp"), withCNI(testVIP()))
	if err == nil || !strings.Contains(err.Error(), "not been restarted") {
		t.Fatalf("旧 Pod 的容器重启不应结束等待：%v", err)
	}
	if f.probe.calls != 0 {
		t.Fatalf("新 Pod 出现之前不应探测端点（%d 次）", f.probe.calls)
	}

	f = newRunFixture(t)
	f.host.noUIDLabel = true
	_, err = Run(context.Background(), f.env, planFor(t, "init-cp"), withCNI(testVIP()))
	if err == nil || !strings.Contains(err.Error(), "no io.kubernetes.pod.uid label") {
		t.Fatalf("得到 %v", err)
	}

	f = newRunFixture(t)
	f.host.crictlErr = errors.New("connection refused")
	_, err = Run(context.Background(), f.env, planFor(t, "init-cp"), withCNI(testVIP()))
	if err == nil || !strings.Contains(err.Error(), "before the kubeconfig switch") {
		t.Fatalf("得到 %v", err)
	}
	// 没能确认旧容器之前不换清单：kube-vip 仍引用 super-admin.conf。
	super, _ := kubevip.Manifest(*testVIP(), kubevip.SuperAdmin)
	if got, _ := readHostFile(t, f.env.Root, kubevip.ManifestPath); !bytes.Equal(got, super) {
		t.Fatal("没能列出容器时不应换清单")
	}
}

func TestRunEnvValidation(t *testing.T) {
	plan := planFor(t, "join-worker")
	for _, env := range []Env{
		{Root: "/", Recorder: &fakeRecorder{}},
		{Root: "/", Exec: &fakeHost{}},
		{Root: "relative", Exec: &fakeHost{}, Recorder: &fakeRecorder{}},
	} {
		if _, err := Run(context.Background(), env, plan, withCNI(nil)); err == nil {
			t.Errorf("Env %+v 应当报错", env)
		}
	}
	if _, err := Run(context.Background(), Env{Root: "/", Exec: &fakeHost{}, Recorder: &fakeRecorder{}}, nil, withCNI(nil)); err == nil {
		t.Error("空 plan 应当报错")
	}
}

func TestRedact(t *testing.T) {
	in := "kubeadm join 192.0.2.10:6443 --token abcdef.0123456789abcdef \\\n" +
		"  --discovery-token-ca-cert-hash sha256:" + strings.Repeat("a", 64) + " \\\n" +
		"  --control-plane --certificate-key=" + strings.Repeat("b", 64) + "\n" +
		"[bootstrap-token] Using token: zyx987.0123456789zyxwvu\n"
	// 级别到 8 以上时 client-go 打印的请求体（Run 固定 --v=2，不会出现；这里是另一道防线）与 upload-certs 打印的
	// 证书密钥。
	in += `I1212 10:00:00.000000    1234 round_trippers.go:470] Request Body: {"kind":"Secret","apiVersion":"v1","metadata":{"name":"bootstrap-token-q1w2e3","namespace":"kube-system"},"data":{"token-id":"cTF3MmUz","token-secret":"cjR0NXk2dTdpOG85cDBhMQ==","usage-bootstrap-authentication":"dHJ1ZQ=="},"type":"bootstrap.kubernetes.io/token"}` + "\n" +
		"data:\n  token-id: cTF3MmUz\n  token-secret: cjR0NXk2dTdpOG85cDBhMQ==\n" +
		"[upload-certs] Using certificate key:\n" + strings.Repeat("c", 64) + "\n"
	out := redact([]byte(in))
	for _, secret := range []string{"abcdef.0123456789abcdef", strings.Repeat("a", 64), strings.Repeat("b", 64), "zyx987.0123456789zyxwvu",
		"cjR0NXk2dTdpOG85cDBhMQ==", "cTF3MmUz", strings.Repeat("c", 64)} {
		if strings.Contains(out, secret) {
			t.Fatalf("没有抹去 %s：\n%s", secret, out)
		}
	}
	if !strings.Contains(out, "--token <redacted>") || !strings.Contains(out, "--certificate-key=<redacted>") || !strings.Contains(out, "--control-plane") ||
		!strings.Contains(out, `"token-secret":"<redacted>"`) || !strings.Contains(out, "token-secret: <redacted>") ||
		!strings.Contains(out, `"usage-bootstrap-authentication":"dHJ1ZQ=="`) {
		t.Fatalf("抹得太多或写法不对：\n%s", out)
	}
	if got := tail(strings.Repeat("line\n", 100), 20); !strings.HasPrefix(got, "…line") || len(got) > 24 {
		t.Fatalf("tail = %q", got)
	}
}

func TestHTTPSProbe(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/readyz" {
			_, _ = fmt.Fprint(w, "ok")
			return
		}
		http.Error(w, "nope", http.StatusInternalServerError)
	}))
	defer srv.Close()
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	endpoint := srv.Listener.Addr().String()
	if err := (HTTPSProbe{}).Readyz(context.Background(), endpoint, ca); err != nil {
		t.Fatal(err)
	}
	other := []byte(testPEMs()["ca.crt"])
	if err := (HTTPSProbe{}).Readyz(context.Background(), endpoint, other); err == nil {
		t.Fatal("别的 CA 签的证书应当校验失败")
	}
	if err := (HTTPSProbe{}).Readyz(context.Background(), endpoint, nil); err == nil {
		t.Fatal("没有 CA 时应当报错")
	}

	notReady := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "etcd not ready", http.StatusInternalServerError)
	}))
	defer notReady.Close()
	ca = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: notReady.Certificate().Raw})
	if err := (HTTPSProbe{}).Readyz(context.Background(), notReady.Listener.Addr().String(), ca); err == nil || !strings.Contains(err.Error(), "500") {
		t.Fatalf("非 200 应当报错：%v", err)
	}
}

func TestOSExecutor(t *testing.T) {
	if _, err := os.Stat("/bin/sh"); err != nil {
		t.Skip("没有 /bin/sh")
	}
	out, err := OSExecutor{}.Run(context.Background(), "/bin/sh", "-c", `echo out; echo err >&2; echo "$PATH"; exit 3`)
	if err == nil || !strings.Contains(string(out), "out\n") || !strings.Contains(string(out), "err\n") || !strings.Contains(string(out), hostPath) {
		t.Fatalf("输出 %q，错误 %v", out, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := (OSExecutor{}).Run(ctx, "/bin/sh", "-c", "sleep 10"); err == nil || time.Since(start) > 5*time.Second {
		t.Fatalf("超时应当杀掉进程：%v（%s）", err, time.Since(start))
	}

	b := &tailBuffer{max: 8}
	_, _ = b.Write([]byte("0123456789"))
	_, _ = b.Write([]byte("ab"))
	if got := string(b.Bytes()); got != "456789ab" {
		t.Fatalf("tailBuffer = %q", got)
	}
}

func TestWriteFileAtomic(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "x.key")
	if err := os.WriteFile(p, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeFileAtomic(p, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, mode := readHostFile(t, dir, "x.key")
	if string(got) != "new" || mode != 0o600 {
		t.Fatalf("内容 %q 权限 %#o", got, mode)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("留下了临时文件：%v", entries)
	}
	if err := writeFileAtomic(filepath.Join(dir, "missing", "x"), []byte("x"), 0o600); err == nil {
		t.Fatal("目录不存在时应当报错")
	}
}
