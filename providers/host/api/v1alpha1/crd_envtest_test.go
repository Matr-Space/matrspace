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

package v1alpha1_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	"matrspace.com/matrspace/internal/envtestutil"
	infrav1 "matrspace.com/matrspace/providers/host/api/v1alpha1"
)

// TestCRDValidation 在 envtest（真实的 kube-apiserver 1.37）上检查本组 CRD 的默认值与校验规则，以及
// 内核 Enrollment 为主机入网新增的规则（生命周期规格 §6、§13.1 的 CEL 用例）。CRD 能装进去本身也是
// 检查：CEL 编译不过或超出代价上限时 envtest 启动即失败。
//
// 所有子测试共用一个 envtest，各用自己的对象名。
func TestCRDValidation(t *testing.T) {
	if testing.Short() {
		t.Skip("-short：跳过 envtest 校验测试")
	}
	assets := envtestutil.Assets(t)
	env := &envtest.Environment{
		CRDDirectoryPaths:     []string{envtestutil.KernelCRDDir(t), envtestutil.ProviderCRDDir(t)},
		ErrorIfCRDPathMissing: true,
		BinaryAssetsDirectory: assets,
	}
	cfg, err := env.Start()
	if err != nil {
		t.Fatalf("启动 envtest 失败：%v", err)
	}
	t.Cleanup(func() {
		if err := env.Stop(); err != nil {
			t.Logf("停止 envtest 失败：%v", err)
		}
	})

	s := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{corev1.AddToScheme, infrav1.AddToScheme, clusterv1alpha1.AddToScheme} {
		if err := add(s); err != nil {
			t.Fatal(err)
		}
	}
	c, err := client.New(cfg, client.Options{Scheme: s})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	t.Cleanup(cancel)

	for _, ns := range []string{infrav1.HostsNamespace, capiNS} {
		if err := c.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}}); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("Host", func(t *testing.T) { testHost(ctx, t, c) })
	t.Run("HostStatus", func(t *testing.T) { testHostStatus(ctx, t, c) })
	t.Run("HostPool", func(t *testing.T) { testHostPool(ctx, t, c) })
	t.Run("HostAction", func(t *testing.T) { testHostAction(ctx, t, c) })
	t.Run("HostCluster", func(t *testing.T) { testHostCluster(ctx, t, c) })
	t.Run("HostMachine", func(t *testing.T) { testHostMachine(ctx, t, c) })
	t.Run("HostMachineTemplate", func(t *testing.T) { testHostMachineTemplate(ctx, t, c) })
	t.Run("HostTask", func(t *testing.T) { testHostTask(ctx, t, c) })
	t.Run("HostEnrollment", func(t *testing.T) { testHostEnrollment(ctx, t, c) })
	t.Run("samples", func(t *testing.T) { testSamples(ctx, t, c) })
}

const (
	capiNS   = "matr-capi-prod-1"
	hostID   = "7c1e9a4f-3b2d-4e8a-9f60-2d5c8b1a0e37"
	hostID2  = "0b6f2d8e-5a41-4c7d-8e93-1f2a3b4c5d6e"
	someUID  = "51b7c2d4-8e9f-4a1b-9c3d-2e4f6a8b0c1e"
	otherUID = "c41e0a2b-3c4d-4e5f-8a9b-0c1d2e3f4a93"
	sshKey   = "SHA256:Qm9vZ2llV29vZ2llQm9vZ2llV29vZ2llQm9vZ2llV29"
	digest   = "sha256:3e1f0c9a7e4b2d4c8e9a1b2c3d4e5f6a7b8c9d0e1f2a3b4c5d6e7f8091a2b3c4"
)

// expect 断言一次写入：want 为空时必须成功；否则必须是 Invalid，且错误里含 want。
func expect(t *testing.T, what string, err error, want string) {
	t.Helper()
	switch {
	case want == "" && err != nil:
		t.Fatalf("%s：期望成功，得到 %v", what, err)
	case want != "" && err == nil:
		t.Fatalf("%s：期望被拒（%s），却成功了", what, want)
	case want != "" && !apierrors.IsInvalid(err):
		t.Fatalf("%s：期望 Invalid，得到 %v", what, err)
	case want != "" && !strings.Contains(err.Error(), want):
		t.Fatalf("%s：错误里没有 %q：%v", what, want, err)
	}
}

func mergePatch(patch string) client.Patch {
	return client.RawPatch(types.MergePatchType, []byte(patch))
}

func identity() *infrav1.HostIdentity {
	return &infrav1.HostIdentity{
		MachineID:   "4f1c9e2d7a3b4c5d6e7f8091a2b3c4e2",
		ProductUUID: "2B5E1C3D-4F6A-4B8C-9D0E-1F2A3B4C5D91",
		MACs:        []string{"52:54:00:3a:7c:11"},
		SSHHostKeys: []string{sshKey},
	}
}

// sshHost 是一台以 SSH 入网、还没有入网的主机。
func sshHost(name string, mut func(*infrav1.HostSpec)) *infrav1.Host {
	h := &infrav1.Host{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Spec: infrav1.HostSpec{
			Hostname: name,
			Pool:     "general-x86",
			Bootstrap: infrav1.HostBootstrap{
				Method: infrav1.BootstrapSSH,
				SSH: &infrav1.SSHBootstrap{
					Address:              "10.20.3.17",
					User:                 "ops",
					HostKeyFingerprints:  []string{sshKey},
					CredentialsSecretRef: infrav1.SecretNameRef{Name: name + "-ssh"},
				},
			},
		},
	}
	if mut != nil {
		mut(&h.Spec)
	}
	return h
}

// reclaim 是一条待回收记录；binding 只在 MachineForceRemoved 时给。
func reclaim(reason infrav1.ReclaimReason, binding *infrav1.TaskPreconditions) *infrav1.HostReclaim {
	return &infrav1.HostReclaim{Reason: reason, Since: metav1.NewTime(time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)),
		Policy: infrav1.ReclaimConfirmWipe, Binding: binding}
}

// enrolled 把主机改成已入网：provider 一次写入 hostID 与 identity。
func enrolled(s *infrav1.HostSpec) {
	s.HostID = hostID
	s.Identity = identity()
}

func testHost(ctx context.Context, t *testing.T, c client.Client) {
	ok := sshHost("rack3-node07", nil)
	expect(t, "SSH host", c.Create(ctx, ok), "")
	if ok.Spec.Disposition != infrav1.DispositionActive || ok.Spec.Bootstrap.SSH.Port != 22 {
		t.Fatalf("默认值没有补上：disposition=%q port=%d", ok.Spec.Disposition, ok.Spec.Bootstrap.SSH.Port)
	}

	cases := []struct {
		name string
		obj  *infrav1.Host
		want string
	}{
		{"script host", sshHost("script-1", func(s *infrav1.HostSpec) { s.Bootstrap = infrav1.HostBootstrap{Method: infrav1.BootstrapScript} }), ""},
		{"accept on first use without fingerprints", sshHost("aofu-1", func(s *infrav1.HostSpec) {
			s.Bootstrap.SSH.HostKeyFingerprints, s.Bootstrap.SSH.AcceptOnFirstUse = nil, true
		}), ""},
		{"SSH address as a DNS name", sshHost("dns-addr", func(s *infrav1.HostSpec) { s.Bootstrap.SSH.Address = "node07.rack3.example" }), ""},
		{"full admin fields", sshHost("full-1", func(s *infrav1.HostSpec) {
			s.Network = &infrav1.HostNetwork{NodeIP: "10.20.3.18", Interface: "ens3"}
			s.Storage = &infrav1.HostStorage{DataPaths: []infrav1.DataPath{
				{Path: "/data/local-volumes", Class: infrav1.DataPathLocalVolume},
				{Path: "/var/lib/containerd", Class: infrav1.DataPathContainerd},
				{Path: "/var/lib/etcd", Class: infrav1.DataPathEtcd},
			}}
			s.NodeAttributes = &infrav1.NodeAttributes{
				Labels: map[string]infrav1.NodeLabelValue{"topology.example.com/rack": "rack3", "node.kubernetes.io/pool": "gpu",
					"topology.kubernetes.io/zone": "z1", "plain": "yes"},
				Taints: []corev1.Taint{{Key: "dedicated", Value: "infra", Effect: corev1.TaintEffectNoSchedule}},
			}
			s.Preflight = &infrav1.HostPreflightSpec{AllowedFixes: []infrav1.PreflightFixID{"C-01", "K-04", "K-05", "S-01", "C-02:permissive"}}
		}), ""},

		{"pending decision with the binding of the removed machine", sshHost("reclaim-ok-1", func(s *infrav1.HostSpec) {
			enrolled(s)
			s.Reclaim = reclaim(infrav1.ReclaimMachineForceRemoved, preconditions())
		}), ""},
		{"released reservation without a binding", sshHost("reclaim-ok-2", func(s *infrav1.HostSpec) {
			enrolled(s)
			s.Reclaim = reclaim(infrav1.ReclaimReleased, nil)
		}), ""},

		{"name is not a DNS label", sshHost("rack3.node07", nil), "host name must be a DNS label"},
		{"uppercase hostname", sshHost("upper-1", func(s *infrav1.HostSpec) { s.Hostname = "Node07" }), "spec.hostname"},
		{"pool with a dot", sshHost("pool-dot", func(s *infrav1.HostSpec) { s.Pool = "general.x86" }), "spec.pool"},
		{"SSH without parameters", sshHost("ssh-missing", func(s *infrav1.HostSpec) { s.Bootstrap.SSH = nil }),
			"ssh is required for method SSH and not allowed otherwise"},
		{"Script with SSH parameters", sshHost("script-ssh", func(s *infrav1.HostSpec) { s.Bootstrap.Method = infrav1.BootstrapScript }),
			"ssh is required for method SSH and not allowed otherwise"},
		{"SSH without fingerprints", sshHost("no-fp", func(s *infrav1.HostSpec) { s.Bootstrap.SSH.HostKeyFingerprints = nil }),
			"hostKeyFingerprints are required unless acceptOnFirstUse is set"},
		{"fingerprint in hex", sshHost("hex-fp", func(s *infrav1.HostSpec) { s.Bootstrap.SSH.HostKeyFingerprints = []string{"MD5:aa:bb"} }),
			"hostKeyFingerprints"},
		{"SSH address that only looks like an IP", sshHost("bad-addr", func(s *infrav1.HostSpec) { s.Bootstrap.SSH.Address = "10.20.3.500" }),
			"address must be an IPv4 address or a DNS name"},
		{"SSH port out of range", sshHost("port-big", func(s *infrav1.HostSpec) { s.Bootstrap.SSH.Port = 70000 }), "spec.bootstrap.ssh.port"},
		{"node IP is IPv6", sshHost("v6", func(s *infrav1.HostSpec) { s.Network = &infrav1.HostNetwork{NodeIP: "fd00::17"} }),
			"nodeIP must be an IPv4 address"},
		{"storage device", sshHost("dev-1", func(s *infrav1.HostSpec) {
			s.Storage = &infrav1.HostStorage{DataPaths: []infrav1.DataPath{{Path: "/data/x", Class: infrav1.DataPathLocalVolume, Device: "/dev/sdb"}}}
		}), "device declarations are not supported in v0.3.0"},
		{"storage volume group", sshHost("vg-1", func(s *infrav1.HostSpec) {
			s.Storage = &infrav1.HostStorage{DataPaths: []infrav1.DataPath{{Path: "/data/x", Class: infrav1.DataPathLocalVolume, VolumeGroup: "vg0"}}}
		}), "volume group declarations are not supported in v0.3.0"},
		{"storage on /etc", sshHost("etc-1", func(s *infrav1.HostSpec) {
			s.Storage = &infrav1.HostStorage{DataPaths: []infrav1.DataPath{{Path: "/etc", Class: infrav1.DataPathLocalVolume}}}
		}), "path must not be a system directory"},
		{"storage on /", sshHost("root-1", func(s *infrav1.HostSpec) {
			s.Storage = &infrav1.HostStorage{DataPaths: []infrav1.DataPath{{Path: "/", Class: infrav1.DataPathLocalVolume}}}
		}), "spec.storage.dataPaths[0].path"},
		{"storage with ..", sshHost("dotdot-1", func(s *infrav1.HostSpec) {
			s.Storage = &infrav1.HostStorage{DataPaths: []infrav1.DataPath{{Path: "/data/../etc", Class: infrav1.DataPathLocalVolume}}}
		}), "path must not contain . or .. segments"},
		{"storage with a trailing slash", sshHost("slash-1", func(s *infrav1.HostSpec) {
			s.Storage = &infrav1.HostStorage{DataPaths: []infrav1.DataPath{{Path: "/data/", Class: infrav1.DataPathLocalVolume}}}
		}), "spec.storage.dataPaths[0].path"},
		{"relative storage path", sshHost("rel-1", func(s *infrav1.HostSpec) {
			s.Storage = &infrav1.HostStorage{DataPaths: []infrav1.DataPath{{Path: "data/x", Class: infrav1.DataPathLocalVolume}}}
		}), "spec.storage.dataPaths[0].path"},
		{"two containerd paths", sshHost("ctr-2", func(s *infrav1.HostSpec) {
			s.Storage = &infrav1.HostStorage{DataPaths: []infrav1.DataPath{
				{Path: "/data/a", Class: infrav1.DataPathContainerd}, {Path: "/data/b", Class: infrav1.DataPathContainerd}}}
		}), "at most one data path each for Containerd, Kubelet and Etcd"},
		{"duplicate storage path", sshHost("dup-1", func(s *infrav1.HostSpec) {
			s.Storage = &infrav1.HostStorage{DataPaths: []infrav1.DataPath{
				{Path: "/data/a", Class: infrav1.DataPathLocalVolume}, {Path: "/data/a", Class: infrav1.DataPathKubelet}}}
		}), "Duplicate value"},
		{"node-role label", sshHost("role-1", func(s *infrav1.HostSpec) {
			s.NodeAttributes = &infrav1.NodeAttributes{Labels: map[string]infrav1.NodeLabelValue{"node-role.kubernetes.io/worker": ""}}
		}), "kubernetes.io and k8s.io labels must be ones the kubelet may set"},
		{"node-restriction label", sshHost("nr-1", func(s *infrav1.HostSpec) {
			s.NodeAttributes = &infrav1.NodeAttributes{Labels: map[string]infrav1.NodeLabelValue{"node-restriction.kubernetes.io/x": "y"}}
		}), "kubernetes.io and k8s.io labels must be ones the kubelet may set"},
		{"k8s.io label", sshHost("k8sio-1", func(s *infrav1.HostSpec) {
			s.NodeAttributes = &infrav1.NodeAttributes{Labels: map[string]infrav1.NodeLabelValue{"example.k8s.io/x": "y"}}
		}), "kubernetes.io and k8s.io labels must be ones the kubelet may set"},
		{"label value that smuggles another label", sshHost("lv-1", func(s *infrav1.HostSpec) {
			s.NodeAttributes = &infrav1.NodeAttributes{Labels: map[string]infrav1.NodeLabelValue{"topology.example.com/rack": "x,example.com/y=z"}}
		}), "spec.nodeAttributes.labels.topology.example.com/rack"},
		{"label value over 63 characters", sshHost("lv-2", func(s *infrav1.HostSpec) {
			s.NodeAttributes = &infrav1.NodeAttributes{Labels: map[string]infrav1.NodeLabelValue{"plain": infrav1.NodeLabelValue(strings.Repeat("a", 64))}}
		}), "spec.nodeAttributes.labels.plain"},
		{"taint with an unknown effect", sshHost("taint-1", func(s *infrav1.HostSpec) {
			s.NodeAttributes = &infrav1.NodeAttributes{Taints: []corev1.Taint{{Key: "k", Effect: "Sometimes"}}}
		}), "taints need an effect of NoSchedule, PreferNoSchedule or NoExecute and no timeAdded"},
		{"taint with timeAdded", sshHost("taint-2", func(s *infrav1.HostSpec) {
			s.NodeAttributes = &infrav1.NodeAttributes{Taints: []corev1.Taint{{Key: "k", Effect: corev1.TaintEffectNoExecute, TimeAdded: &metav1.Time{Time: time.Now()}}}}
		}), "taints need an effect of NoSchedule, PreferNoSchedule or NoExecute and no timeAdded"},
		{"fix that is not fixable", sshHost("fix-1", func(s *infrav1.HostSpec) {
			s.Preflight = &infrav1.HostPreflightSpec{AllowedFixes: []infrav1.PreflightFixID{"K-01"}}
		}), "spec.preflight.allowedFixes[0]"},
		{"control plane without identity", sshHost("cp-1", func(s *infrav1.HostSpec) {
			s.Roles.ControlPlane = infrav1.ControlPlaneRole{Enabled: true, IdentityDigest: digest}
		}), "roles.controlPlane.enabled needs spec.identity"},
		{"control plane without a digest", sshHost("cp-2", func(s *infrav1.HostSpec) {
			enrolled(s)
			s.Roles.ControlPlane = infrav1.ControlPlaneRole{Enabled: true}
		}), "an enabled control-plane role names the identityDigest it was granted for"},
		{"hostID without identity", sshHost("half-1", func(s *infrav1.HostSpec) { s.HostID = hostID }), "hostID and identity are written together"},
		{"identity without hostID", sshHost("half-2", func(s *infrav1.HostSpec) { s.Identity = identity() }), "hostID and identity are written together"},
		{"hostID is not a UUID", sshHost("hid-1", func(s *infrav1.HostSpec) { enrolled(s); s.HostID = "host-1" }), "spec.hostID"},
		{"claim on an unenrolled host", sshHost("claim-1", func(s *infrav1.HostSpec) {
			s.Claim = &infrav1.HostClaim{
				HostMachine: infrav1.ObjectRef{Namespace: capiNS, Name: "prod-1-md-0-abc12", UID: someUID},
				Cluster:     infrav1.ClusterRef{ID: "prod-1-id", UID: someUID},
				NodePool:    infrav1.NodePoolRef{Kind: infrav1.NodePoolMachineDeployment, Name: "prod-1-md-0", UID: otherUID},
			}
		}), "claim, reservation and reclaim need an enrolled host"},
		{"claim without the HostMachine uid", sshHost("claim-2", func(s *infrav1.HostSpec) {
			enrolled(s)
			s.Claim = &infrav1.HostClaim{
				HostMachine: infrav1.ObjectRef{Namespace: capiNS, Name: "prod-1-md-0-abc12"},
				Cluster:     infrav1.ClusterRef{ID: "prod-1-id", UID: someUID},
				NodePool:    infrav1.NodePoolRef{Kind: infrav1.NodePoolMachineDeployment, Name: "prod-1-md-0", UID: otherUID},
			}
		}), "hostMachine names its namespace and uid"},
		{"force-removed machine without its binding", sshHost("reclaim-1", func(s *infrav1.HostSpec) {
			enrolled(s)
			s.Reclaim = reclaim(infrav1.ReclaimMachineForceRemoved, nil)
		}), "binding is set exactly when the reason is MachineForceRemoved"},
		{"expired reservation with a binding", sshHost("reclaim-2", func(s *infrav1.HostSpec) {
			enrolled(s)
			s.Reclaim = reclaim(infrav1.ReclaimReservationExpired, preconditions())
		}), "binding is set exactly when the reason is MachineForceRemoved"},
		{"force-removed machine with a binding that is not a UID", sshHost("reclaim-3", func(s *infrav1.HostSpec) {
			enrolled(s)
			b := preconditions()
			b.MachineUID = "machine-1"
			s.Reclaim = reclaim(infrav1.ReclaimMachineForceRemoved, b)
		}), "spec.reclaim.binding.machineUID"},
		{"identity with an uppercase MAC", sshHost("mac-1", func(s *infrav1.HostSpec) {
			enrolled(s)
			s.Identity.MACs = []string{"52:54:00:3A:7C:11"}
		}), "spec.identity.macs[0]"},
		{"identity without MACs", sshHost("mac-2", func(s *infrav1.HostSpec) {
			enrolled(s)
			s.Identity.MACs = []string{}
		}), "spec.identity.macs"},
	}
	for _, tc := range cases {
		expect(t, tc.name, c.Create(ctx, tc.obj), tc.want)
	}

	// InfiniBand 的 20 个八位组的地址与以太网的一样收。
	ib := sshHost("ib-1", func(s *infrav1.HostSpec) {
		enrolled(s)
		s.HostID = hostID2
		s.Identity.MACs = []string{"80:00:02:08:fe:80:00:00:00:00:00:00:00:02:c9:03:00:1f:1a:2b"}
	})
	expect(t, "InfiniBand MAC", c.Create(ctx, ib), "")

	// 入网之前，hostname 可以改。
	ok.Spec.Hostname = "rack3-node07b"
	expect(t, "hostname before enrollment", c.Update(ctx, ok), "")

	// provider 一次写入 hostID 与 identity。
	enrolled(&ok.Spec)
	expect(t, "enroll", c.Update(ctx, ok), "")

	updates := []struct {
		name string
		mut  func(*infrav1.HostSpec)
		want string
	}{
		{"change hostID", func(s *infrav1.HostSpec) { s.HostID = hostID2 }, "hostID is immutable once set"},
		{"clear hostID and identity", func(s *infrav1.HostSpec) { s.HostID, s.Identity = "", nil }, "hostID is immutable once set"},
		{"change identity", func(s *infrav1.HostSpec) { s.Identity.MACs = []string{"52:54:00:3a:7c:12"} }, "identity is written once"},
		{"change hostname after enrollment", func(s *infrav1.HostSpec) { s.Hostname = "other" }, "hostname is immutable once the host is enrolled"},
	}
	for _, u := range updates {
		changed := ok.DeepCopy()
		u.mut(&changed.Spec)
		expect(t, u.name, c.Update(ctx, changed), u.want)
	}

	// 管理员核对指纹后授予控制面资格；摘要由 IdentityDigest 算。
	ok.Spec.Roles.ControlPlane = infrav1.ControlPlaneRole{Enabled: true, IdentityDigest: infrav1.IdentityDigest(*ok.Spec.Identity)}
	expect(t, "grant control plane", c.Update(ctx, ok), "")
	if !infrav1.ControlPlaneQualified(&ok.Spec) {
		t.Fatal("读回的主机资格应当有效")
	}

	// 吊销时刻只能往后移。
	revoked := metav1.NewTime(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
	ok.Spec.CertificatesNotBefore = &revoked
	expect(t, "revoke", c.Update(ctx, ok), "")
	earlier := ok.DeepCopy()
	earlier.Spec.CertificatesNotBefore = &metav1.Time{Time: revoked.Add(-time.Hour)}
	expect(t, "move certificatesNotBefore back", c.Update(ctx, earlier), "certificatesNotBefore can only move forward once set")
	expect(t, "drop certificatesNotBefore", c.Patch(ctx, ok.DeepCopy(), mergePatch(`{"spec":{"certificatesNotBefore":null}}`)),
		"certificatesNotBefore can only move forward once set")
	later := ok.DeepCopy()
	later.Spec.CertificatesNotBefore = &metav1.Time{Time: revoked.Add(time.Hour)}
	expect(t, "move certificatesNotBefore forward", c.Update(ctx, later), "")
	ok = later

	// Retired 是终态。
	ok.Spec.Disposition = infrav1.DispositionRetired
	expect(t, "retire", c.Update(ctx, ok), "")
	back := ok.DeepCopy()
	back.Spec.Disposition = infrav1.DispositionActive
	expect(t, "un-retire", c.Update(ctx, back), "a Retired host stays Retired")

	expect(t, "delete the whole spec", c.Patch(ctx, ok.DeepCopy(), mergePatch(`{"spec":null}`)), "spec: Required value")
}

func testHostStatus(ctx context.Context, t *testing.T, c client.Client) {
	h := sshHost("status-1", enrolled)
	h.Spec.HostID = "a1b2c3d4-e5f6-4a7b-8c9d-0e1f2a3b4c5d"
	if err := c.Create(ctx, h); err != nil {
		t.Fatal(err)
	}
	now := metav1.NewTime(time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC))
	h.Status = infrav1.HostStatus{
		Phase: infrav1.HostPhaseAvailable,
		Conditions: []metav1.Condition{{Type: infrav1.HostAgentConnected, Status: metav1.ConditionTrue, Reason: "LeaseRenewed",
			LastTransitionTime: now}},
		HubPreflight: []infrav1.PreflightResult{{ID: "I-04", Status: infrav1.PreflightWarn, Reason: "I-04: ssh host key shared with rack3-node08"}},
		SSH:          &infrav1.HostSSHStatus{Phase: infrav1.SSHPhaseEnrolled, CredentialsDeletedTime: &now},
		Agent: &infrav1.HostAgentStatus{
			Version: "v0.3.0", Contract: 1, LastReportTime: now, ClockSkewMillis: -41,
			Epoch:   &infrav1.EpochRef{Sequence: 1, ID: "b81f0a2c93c2"},
			Binding: &infrav1.HostBinding{ClusterID: "prod-1-id", MachineUID: someUID, NodeName: "status-1"},
			Staged: &infrav1.StagedArtifacts{ManifestDigest: digest, Kubernetes: "v1.36.8",
				Artifacts: []infrav1.VerifiedArtifact{{Name: "host-binaries/v1.36.8", Digest: digest}}},
			Journal: &infrav1.JournalCheckpoint{Sequence: 412, Hash: digest},
		},
		Facts: &infrav1.HostFacts{
			OS:       infrav1.OSFacts{ID: "rocky", VersionID: "9.8", PrettyName: "Rocky Linux 9.8 (Blue Onyx)"},
			Hostname: "localhost.localdomain", Kernel: "5.14.0-611.el9.x86_64", Arch: "amd64", CPUs: 4, MemoryBytes: 8 << 30,
			MachineID: "not-even-hex", ProductUUID: "whatever",
			Interfaces: []infrav1.InterfaceFacts{{Name: "ens3", MAC: "52:54:00:3a:7c:11", MTU: 1500, Addresses: []string{"10.20.3.17/24"}}},
			CgroupV2:   true,
		},
		Preflight: &infrav1.HostPreflightReport{
			Profile: infrav1.PreflightProfileInstall, AdditionalProfiles: []infrav1.PreflightProfile{infrav1.PreflightProfileGPU},
			ObservedTime: now, AgentVersion: "v0.3.0",
			Results: []infrav1.PreflightResult{
				{ID: "K-01", Status: infrav1.PreflightPass},
				{ID: "C-01", Status: infrav1.PreflightFixable, Reason: "C-01: swap is on", Fix: "C-01"},
				{ID: "G-01", Status: infrav1.PreflightSkipped, Reason: "G-01: no NVIDIA device"},
			},
		},
	}
	expect(t, "write the full status", c.Status().Update(ctx, h), "")

	cases := []struct {
		name string
		mut  func(*infrav1.HostStatus)
		want string
	}{
		{"fix on a passing check", func(s *infrav1.HostStatus) { s.Preflight.Results[0].Fix = "K-04" }, "fix is only set on a Fixable result"},
		{"duplicate result IDs", func(s *infrav1.HostStatus) {
			s.Preflight.Results = append(s.Preflight.Results, infrav1.PreflightResult{ID: "K-01", Status: infrav1.PreflightWarn})
		}, "Duplicate value"},
		{"result ID out of shape", func(s *infrav1.HostStatus) { s.Preflight.Results[0].ID = "K1" }, "status.preflight.results[0].id"},
		{"GPU as the base profile", func(s *infrav1.HostStatus) { s.Preflight.Profile = infrav1.PreflightProfileGPU },
			"profile is Install or ControlPlane; GPU is an additional profile"},
		{"ControlPlane as an additional profile", func(s *infrav1.HostStatus) {
			s.Preflight.AdditionalProfiles = []infrav1.PreflightProfile{infrav1.PreflightProfileControlPlane}
		}, "only GPU is an additional profile"},
		{"too many results", func(s *infrav1.HostStatus) {
			s.Preflight.Results = nil
			for i := range 81 {
				s.Preflight.Results = append(s.Preflight.Results, infrav1.PreflightResult{
					ID: string(rune('A'+i/100)) + "-" + string(rune('0'+i/10%10)) + string(rune('0'+i%10)), Status: infrav1.PreflightPass})
			}
		}, "Too many"},
		{"reason over 256 bytes", func(s *infrav1.HostStatus) { s.Preflight.Results[1].Reason = strings.Repeat("x", 257) }, "Too long"},
		{"unknown phase", func(s *infrav1.HostStatus) { s.Phase = "Busy" }, "status.phase"},
		{"agent without lastReportTime", func(s *infrav1.HostStatus) { s.Agent.LastReportTime = metav1.Time{} }, "status.agent.lastReportTime"},
	}
	for _, tc := range cases {
		changed := h.DeepCopy()
		tc.mut(&changed.Status)
		expect(t, tc.name, c.Status().Update(ctx, changed), tc.want)
	}
}

func testHostPool(ctx context.Context, t *testing.T, c client.Client) {
	empty := &infrav1.HostPool{ObjectMeta: metav1.ObjectMeta{Name: "general-x86"}}
	expect(t, "pool without spec", c.Create(ctx, empty), "")
	sp := empty.Spec
	if sp.Enrollment.Approval != infrav1.EnrollmentApprovalManual || sp.ReuseAcrossClusters != infrav1.ReuseReenroll ||
		sp.ReclaimPolicy != infrav1.ReclaimConfirmWipe || sp.AllowedClusters != nil || sp.Bootstrap.AllowCustomCommands {
		t.Fatalf("空 spec 的默认值不对：%+v", sp)
	}

	pool := func(name string, mut func(*infrav1.HostPoolSpec)) *infrav1.HostPool {
		p := &infrav1.HostPool{ObjectMeta: metav1.ObjectMeta{Name: name}, Spec: infrav1.HostPoolSpec{
			AllowedClusters: &metav1.LabelSelector{MatchLabels: map[string]string{infrav1.AccessLabelPrefix + "pool-general-x86": "allowed"}},
			Network:         infrav1.PoolNetwork{VIPRanges: []string{"10.20.0.48/29"}},
		}}
		if mut != nil {
			mut(&p.Spec)
		}
		return p
	}
	cases := []struct {
		name string
		obj  *infrav1.HostPool
		want string
	}{
		{"pool with an access selector", pool("pool-ok", nil), ""},
		{"selector by expression", pool("pool-expr", func(s *infrav1.HostPoolSpec) {
			s.AllowedClusters = &metav1.LabelSelector{MatchExpressions: []metav1.LabelSelectorRequirement{
				{Key: infrav1.AccessLabelPrefix + "tier", Operator: metav1.LabelSelectorOpIn, Values: []string{"prod"}},
				{Key: infrav1.AccessLabelPrefix + "pool-general-x86", Operator: metav1.LabelSelectorOpExists}}}
		}), ""},
		{"automatic approval, direct reuse, auto wipe", pool("pool-auto", func(s *infrav1.HostPoolSpec) {
			s.Enrollment.Approval, s.ReuseAcrossClusters, s.ReclaimPolicy = infrav1.EnrollmentApprovalAutomatic, infrav1.ReuseDirect, infrav1.ReclaimAutoWipe
		}), ""},
		{"name with a dot", pool("general.x86", nil), "pool name must be a DNS label"},
		{"selector on another prefix", pool("pool-bad-key", func(s *infrav1.HostPoolSpec) {
			s.AllowedClusters.MatchLabels = map[string]string{"cluster.matrspace.com/id": "x"}
		}), "allowedClusters keys must start with access.lifecycle.matrspace.com/"},
		{"expression on another prefix", pool("pool-bad-expr", func(s *infrav1.HostPoolSpec) {
			s.AllowedClusters = &metav1.LabelSelector{MatchExpressions: []metav1.LabelSelectorRequirement{
				{Key: "env", Operator: metav1.LabelSelectorOpExists}}}
		}), "allowedClusters keys must start with access.lifecycle.matrspace.com/"},
		{"selector by NotIn", pool("pool-notin", func(s *infrav1.HostPoolSpec) {
			s.AllowedClusters = &metav1.LabelSelector{MatchExpressions: []metav1.LabelSelectorRequirement{
				{Key: infrav1.AccessLabelPrefix + "tier", Operator: metav1.LabelSelectorOpNotIn, Values: []string{"lab"}}}}
		}), "allowedClusters selects clusters by labels the admin granted (In or Exists)"},
		{"selector by DoesNotExist", pool("pool-dne", func(s *infrav1.HostPoolSpec) {
			s.AllowedClusters = &metav1.LabelSelector{MatchExpressions: []metav1.LabelSelectorRequirement{
				{Key: infrav1.AccessLabelPrefix + "x", Operator: metav1.LabelSelectorOpDoesNotExist}}}
		}), "allowedClusters selects clusters by labels the admin granted (In or Exists)"},
		{"granted label next to a NotIn", pool("pool-mixed", func(s *infrav1.HostPoolSpec) {
			s.AllowedClusters.MatchExpressions = []metav1.LabelSelectorRequirement{
				{Key: infrav1.AccessLabelPrefix + "tier", Operator: metav1.LabelSelectorOpNotIn, Values: []string{"lab"}}}
		}), "allowedClusters selects clusters by labels the admin granted (In or Exists)"},
		{"empty selector", pool("pool-empty-sel", func(s *infrav1.HostPoolSpec) { s.AllowedClusters = &metav1.LabelSelector{} }),
			"allowedClusters needs at least one requirement"},
		{"custom commands", pool("pool-custom", func(s *infrav1.HostPoolSpec) { s.Bootstrap.AllowCustomCommands = true }),
			"allowCustomCommands is not supported in v0.3.0"},
		{"VIP range with host bits", pool("pool-vip-host", func(s *infrav1.HostPoolSpec) { s.Network.VIPRanges = []string{"10.20.0.50/29"} }),
			"vipRanges must be IPv4 CIDRs in network form"},
		{"IPv6 VIP range", pool("pool-vip-v6", func(s *infrav1.HostPoolSpec) { s.Network.VIPRanges = []string{"fd00::/64"} }),
			"vipRanges must be IPv4 CIDRs in network form"},
		{"VIP range that is not a CIDR", pool("pool-vip-ip", func(s *infrav1.HostPoolSpec) { s.Network.VIPRanges = []string{"10.20.0.50"} }),
			"vipRanges must be IPv4 CIDRs in network form"},
		{"unknown reclaim policy", pool("pool-reclaim", func(s *infrav1.HostPoolSpec) { s.ReclaimPolicy = "Shred" }), "spec.reclaimPolicy"},
	}
	for _, tc := range cases {
		expect(t, tc.name, c.Create(ctx, tc.obj), tc.want)
	}
}

func hostAction(name string, mut func(*infrav1.HostActionSpec)) *infrav1.HostAction {
	a := &infrav1.HostAction{ObjectMeta: metav1.ObjectMeta{Name: name}, Spec: infrav1.HostActionSpec{
		HostRef:            infrav1.HostRef{Name: "rack3-node07", UID: someUID},
		Action:             infrav1.HostActionConfirmReclaim,
		ObservedGeneration: 27,
		Epoch:              infrav1.EpochRef{Sequence: 1794470400, ID: "b81f0a2c93c2"},
	}}
	if mut != nil {
		mut(&a.Spec)
	}
	return a
}

func testHostAction(ctx context.Context, t *testing.T, c client.Client) {
	ok := hostAction("rack3-node07-reclaim-1", nil)
	expect(t, "confirm reclaim", c.Create(ctx, ok), "")

	cases := []struct {
		name string
		obj  *infrav1.HostAction
		want string
	}{
		{"release claim", hostAction("release-claim", func(s *infrav1.HostActionSpec) { s.Action = infrav1.HostActionReleaseClaim }),
			"ReleaseClaim is only available after a hub restore (v0.6)"},
		{"generation 0", hostAction("gen-0", func(s *infrav1.HostActionSpec) { s.ObservedGeneration = 0 }), "spec.observedGeneration"},
		{"epoch id out of shape", hostAction("epoch-bad", func(s *infrav1.HostActionSpec) { s.Epoch.ID = "B81F" }), "spec.epoch.id"},
		{"host UID missing", hostAction("uid-missing", func(s *infrav1.HostActionSpec) { s.HostRef.UID = "" }), "spec.hostRef.uid"},
	}
	for _, tc := range cases {
		expect(t, tc.name, c.Create(ctx, tc.obj), tc.want)
	}

	changed := ok.DeepCopy()
	changed.Spec.ObservedGeneration = 28
	expect(t, "change the action", c.Update(ctx, changed), "spec is immutable")

	now := metav1.NewTime(time.Date(2026, 11, 14, 11, 2, 40, 0, time.UTC))
	ok.Status = infrav1.HostActionStatus{Phase: infrav1.HostActionRejected, Reason: infrav1.HostActionReasonGenerationMismatch, ExecutionTime: &now}
	expect(t, "write the result", c.Status().Update(ctx, ok), "")
}

func hostCluster(name string, mut func(*infrav1.HostClusterSpec)) *infrav1.HostCluster {
	hc := &infrav1.HostCluster{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: capiNS}, Spec: infrav1.HostClusterSpec{
		ControlPlaneEndpoint: infrav1.APIEndpoint{Host: "10.20.0.50"},
		EndpointMode:         infrav1.EndpointMode{Type: infrav1.EndpointKubeVIPARP, KubeVIP: &infrav1.KubeVIPSpec{Interface: "ens3"}},
	}}
	if mut != nil {
		mut(&hc.Spec)
	}
	return hc
}

func testHostCluster(ctx context.Context, t *testing.T, c client.Client) {
	ok := hostCluster("prod-1", nil)
	expect(t, "kube-vip cluster", c.Create(ctx, ok), "")
	if ok.Spec.ControlPlaneEndpoint.Port != 6443 {
		t.Fatalf("端口的默认值没有补上：%d", ok.Spec.ControlPlaneEndpoint.Port)
	}

	cases := []struct {
		name string
		obj  *infrav1.HostCluster
		want string
	}{
		{"external LB with a DNS endpoint and site time", hostCluster("ext-lb", func(s *infrav1.HostClusterSpec) {
			s.ControlPlaneEndpoint = infrav1.APIEndpoint{Host: "api.prod-1.example", Port: 443}
			s.EndpointMode = infrav1.EndpointMode{Type: infrav1.EndpointExternalLB}
			s.Time = infrav1.ClusterTime{Source: infrav1.TimeSourceSite, Servers: []string{"10.20.0.1", "ntp.example"}}
			s.DNS = infrav1.ClusterDNS{Upstreams: []string{"10.20.0.2", "fd00::53"},
				Hosts: []infrav1.HostAlias{{IP: "10.20.0.10", Hostnames: []string{"hub.matr.test", "auth.matr.test"}}}}
		}), ""},
		{"BGP", hostCluster("bgp", func(s *infrav1.HostClusterSpec) { s.EndpointMode.Type = infrav1.EndpointKubeVIPBGP }),
			"KubeVIPBGP is not supported in v0.3.0"},
		{"external LB with kube-vip", hostCluster("ext-vip", func(s *infrav1.HostClusterSpec) { s.EndpointMode.Type = infrav1.EndpointExternalLB }),
			"kubeVIP is required for kube-vip modes and not allowed for ExternalLB"},
		{"kube-vip without parameters", hostCluster("vip-none", func(s *infrav1.HostClusterSpec) { s.EndpointMode.KubeVIP = nil }),
			"kubeVIP is required for kube-vip modes and not allowed for ExternalLB"},
		{"endpoint that only looks like an IP", hostCluster("ep-bad", func(s *infrav1.HostClusterSpec) { s.ControlPlaneEndpoint.Host = "10.20.0.300" }),
			"host must be an IPv4 address or a DNS name"},
		{"endpoint with a scheme", hostCluster("ep-scheme", func(s *infrav1.HostClusterSpec) { s.ControlPlaneEndpoint.Host = "https://10.20.0.50" }),
			"host must be an IPv4 address or a DNS name"},
		{"time from the hub", hostCluster("time-hub", func(s *infrav1.HostClusterSpec) { s.Time.Source = infrav1.TimeSourceHub }),
			"time source Hub is not supported in v0.3.0"},
		{"site time without servers", hostCluster("time-site", func(s *infrav1.HostClusterSpec) { s.Time.Source = infrav1.TimeSourceSite }),
			"servers are required for source Site and not allowed otherwise"},
		{"servers without site time", hostCluster("time-none", func(s *infrav1.HostClusterSpec) { s.Time.Servers = []string{"10.20.0.1"} }),
			"servers are required for source Site and not allowed otherwise"},
		{"DNS upstream that is a name", hostCluster("dns-name", func(s *infrav1.HostClusterSpec) { s.DNS.Upstreams = []string{"dns.example"} }),
			"upstreams must be IP addresses"},
		{"host alias without names", hostCluster("dns-alias", func(s *infrav1.HostClusterSpec) {
			s.DNS.Hosts = []infrav1.HostAlias{{IP: "10.20.0.10"}}
		}), "spec.dns.hosts[0].hostnames"},
	}
	for _, tc := range cases {
		expect(t, tc.name, c.Create(ctx, tc.obj), tc.want)
	}

	updates := []struct {
		name string
		mut  func(*infrav1.HostClusterSpec)
		want string
	}{
		{"change the endpoint", func(s *infrav1.HostClusterSpec) { s.ControlPlaneEndpoint.Host = "10.20.0.51" }, "controlPlaneEndpoint is immutable"},
		{"change the mode", func(s *infrav1.HostClusterSpec) { s.EndpointMode.KubeVIP.Interface = "ens4" }, "endpointMode is immutable"},
		{"change DNS", func(s *infrav1.HostClusterSpec) { s.DNS.Upstreams = []string{"10.20.0.2"} }, ""},
	}
	for _, u := range updates {
		changed := ok.DeepCopy()
		u.mut(&changed.Spec)
		expect(t, u.name, c.Update(ctx, changed), u.want)
	}

	if err := c.Get(ctx, client.ObjectKeyFromObject(ok), ok); err != nil {
		t.Fatal(err)
	}
	provisioned := true
	ok.Status.Initialization.Provisioned = &provisioned
	ok.Status.Addons = &infrav1.AddonsStatus{CiliumVersion: "1.20.5", CiliumDigest: digest, CorefileDigest: digest}
	expect(t, "mark provisioned", c.Status().Update(ctx, ok), "")
}

func hostMachine(name string, mut func(*infrav1.HostMachineSpec)) *infrav1.HostMachine {
	m := &infrav1.HostMachine{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: capiNS},
		Spec: infrav1.HostMachineSpec{Selector: infrav1.HostSelector{Pool: "general-x86", MatchLabels: map[string]string{"rack": "3"}}}}
	if mut != nil {
		mut(&m.Spec)
	}
	return m
}

func testHostMachine(ctx context.Context, t *testing.T, c client.Client) {
	ok := hostMachine("prod-1-md-0-abc12", nil)
	expect(t, "fresh HostMachine", c.Create(ctx, ok), "")

	expect(t, "providerID without hostRef", c.Create(ctx, hostMachine("pid-only", func(s *infrav1.HostMachineSpec) {
		s.ProviderID = infrav1.ProviderIDForHost(hostID)
	})), "providerID is written after hostRef")
	expect(t, "providerID of another provider", c.Create(ctx, hostMachine("pid-bad", func(s *infrav1.HostMachineSpec) {
		s.HostRef = &infrav1.HostRef{Name: "rack3-node07", UID: someUID}
		s.ProviderID = "aws:///us-east-1a/i-0123"
	})), "spec.providerID")

	ok.Spec.HostRef = &infrav1.HostRef{Name: "rack3-node07", UID: someUID}
	expect(t, "write hostRef", c.Update(ctx, ok), "")
	ok.Spec.ProviderID = infrav1.ProviderIDForHost(hostID)
	expect(t, "write providerID", c.Update(ctx, ok), "")

	updates := []struct {
		name string
		mut  func(*infrav1.HostMachineSpec)
		want string
	}{
		{"change providerID", func(s *infrav1.HostMachineSpec) { s.ProviderID = infrav1.ProviderIDForHost(hostID2) }, "providerID is immutable once set"},
		{"clear hostRef", func(s *infrav1.HostMachineSpec) { s.HostRef = nil }, "hostRef is immutable once set"},
		{"change hostRef", func(s *infrav1.HostMachineSpec) { s.HostRef.UID = otherUID }, "hostRef is immutable once set"},
		{"change selector", func(s *infrav1.HostMachineSpec) { s.Selector.Pool = "other" }, "selector is immutable"},
	}
	for _, u := range updates {
		changed := ok.DeepCopy()
		u.mut(&changed.Spec)
		expect(t, u.name, c.Update(ctx, changed), u.want)
	}

	provisioned := true
	ok.Status.Initialization.Provisioned = &provisioned
	ok.Status.Addresses = []infrav1.MachineAddress{{Type: infrav1.MachineInternalIP, Address: "10.20.3.17"},
		{Type: infrav1.MachineHostName, Address: "rack3-node07"}}
	expect(t, "mark provisioned", c.Status().Update(ctx, ok), "")
}

func testHostMachineTemplate(ctx context.Context, t *testing.T, c client.Client) {
	tmpl := func(name string, mut func(*infrav1.HostMachineTemplateResource)) *infrav1.HostMachineTemplate {
		m := &infrav1.HostMachineTemplate{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: capiNS},
			Spec: infrav1.HostMachineTemplateSpec{Template: infrav1.HostMachineTemplateResource{
				ObjectMeta: infrav1.TemplateObjectMeta{Labels: map[string]string{"tier": "workers"}},
				Spec:       infrav1.HostMachineSpec{Selector: infrav1.HostSelector{Pool: "general-x86"}},
			}}}
		if mut != nil {
			mut(&m.Spec.Template)
		}
		return m
	}
	ok := tmpl("prod-1-md-0", nil)
	expect(t, "template", c.Create(ctx, ok), "")
	expect(t, "template with hostRef", c.Create(ctx, tmpl("with-ref", func(r *infrav1.HostMachineTemplateResource) {
		r.Spec.HostRef = &infrav1.HostRef{Name: "rack3-node07", UID: someUID}
	})), "a template carries no providerID or hostRef")

	changed := ok.DeepCopy()
	changed.Spec.Template.Spec.Selector.MatchLabels = map[string]string{"rack": "4"}
	expect(t, "edit the template", c.Update(ctx, changed), "spec is immutable; create a new template and change the reference")
	relabel := ok.DeepCopy()
	relabel.Labels = map[string]string{"owner": "ops"}
	expect(t, "relabel the template object", c.Update(ctx, relabel), "")
}

func hostTask(name string, mut func(*infrav1.HostTaskSpec)) *infrav1.HostTask {
	ht := &infrav1.HostTask{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: infrav1.HostsNamespace}, Spec: infrav1.HostTaskSpec{
		HostID: hostID,
		Epoch:  infrav1.EpochRef{Sequence: 1, ID: "b81f0a2c93c2"},
	}}
	if mut != nil {
		mut(&ht.Spec)
	}
	return ht
}

func preconditions() *infrav1.TaskPreconditions {
	return &infrav1.TaskPreconditions{ClusterID: "prod-1-id", MachineUID: someUID, NodeName: "rack3-node07"}
}

func origin() *infrav1.TaskOrigin {
	return &infrav1.TaskOrigin{Kind: "HostMachine", Namespace: capiNS, Name: "prod-1-md-0-abc12", UID: otherUID}
}

func op(mut func(*infrav1.HostTaskSpec), seq int64, o infrav1.HostOperation) func(*infrav1.HostTaskSpec) {
	return func(s *infrav1.HostTaskSpec) {
		s.Sequence, s.Operation = seq, o.DeepCopy()
		if mut != nil {
			mut(s)
		}
	}
}

func testHostTask(ctx context.Context, t *testing.T, c client.Client) {
	withPre := func(s *infrav1.HostTaskSpec) { s.Preconditions, s.Origin = preconditions(), origin() }
	bootstrap := infrav1.HostOperation{Type: infrav1.OperationBootstrap, Bootstrap: &infrav1.BootstrapOp{
		DataSecret:        infrav1.ObjectRef{Namespace: capiNS, Name: "prod-1-cp-xk2p9"},
		KubernetesVersion: "v1.36.8", ControlPlane: true, NodeIP: "10.20.3.17",
		KubeVIP: &infrav1.KubeVIPConfig{Address: "10.20.0.50", Interface: "ens3", Image: "ghcr.io/kube-vip/kube-vip:v1.3.2"},
	}}

	cases := []struct {
		name string
		obj  *infrav1.HostTask
		want string
	}{
		{"no operation yet", hostTask("task-empty", nil), ""},
		{"preflight with GPU and probes", hostTask("task-preflight", op(nil, 1, infrav1.HostOperation{Type: infrav1.OperationPreflight,
			Preflight: &infrav1.PreflightOp{Profile: infrav1.PreflightProfileControlPlane,
				AdditionalProfiles: []infrav1.PreflightProfile{infrav1.PreflightProfileGPU},
				PeerProbe:          &infrav1.PeerProbe{Targets: []infrav1.ProbeTarget{{Address: "10.20.3.18", TCPPorts: []int32{2379, 2380, 6443}}}},
				VIPProbe:           &infrav1.VIPProbe{Address: "10.20.0.50"}}})), ""},
		{"remediate from the osrepo", hostTask("task-remediate", op(nil, 1, infrav1.HostOperation{Type: infrav1.OperationRemediate,
			Remediate: &infrav1.RemediateOp{Fixes: []infrav1.PreflightFixID{"S-01", "C-01"}, OSRepo: "osrepo/rocky9.8", ReleaseManifestDigest: digest}})), ""},
		{"stage artifacts", hostTask("task-stage", op(nil, 1, infrav1.HostOperation{Type: infrav1.OperationStageArtifacts,
			StageArtifacts: &infrav1.StageArtifactsOp{ReleaseManifestDigest: digest, Artifacts: []string{"host-binaries/v1.36.8", "host-images/v1.36.8"}}})), ""},
		{"bootstrap", hostTask("task-bootstrap", op(withPre, 1, bootstrap)), ""},
		{"apply node config", hostTask("task-anc", op(withPre, 1, infrav1.HostOperation{Type: infrav1.OperationApplyNodeConfig,
			ApplyNodeConfig: &infrav1.ApplyNodeConfigOp{
				KubeVIP:      &infrav1.KubeVIPDesired{Present: false, Config: *bootstrap.Bootstrap.KubeVIP},
				RegistryHost: &infrav1.RegistryHost{Address: "10.20.0.10:5000"}}})), ""},
		{"reset reentry", hostTask("task-reentry", op(withPre, 1, infrav1.HostOperation{Type: infrav1.OperationReset,
			Reset: &infrav1.ResetOp{Semantics: infrav1.ResetReentry}})), ""},
		{"reset reclaim of an unbound host", hostTask("task-reclaim", op(nil, 1, infrav1.HostOperation{Type: infrav1.OperationReset,
			Reset: &infrav1.ResetOp{Semantics: infrav1.ResetReclaim}})), ""},
		{"retire", hostTask("task-retire", op(nil, 1, infrav1.HostOperation{Type: infrav1.OperationRetire, Retire: &infrav1.RetireOp{}})), ""},

		{"name with a dot", hostTask("task.dot", nil), "host task name must be a DNS label"},
		{"operation at sequence 0", hostTask("task-seq0", op(nil, 0, infrav1.HostOperation{Type: infrav1.OperationRetire, Retire: &infrav1.RetireOp{}})),
			"an operation needs a sequence above 0"},
		{"member of another type", hostTask("task-mismatch", op(nil, 1, infrav1.HostOperation{Type: infrav1.OperationPreflight,
			Retire: &infrav1.RetireOp{}})), "exactly the member named by type is set"},
		{"two members", hostTask("task-two", op(nil, 1, infrav1.HostOperation{Type: infrav1.OperationRetire,
			Retire: &infrav1.RetireOp{}, Reset: &infrav1.ResetOp{Semantics: infrav1.ResetReclaim}})), "exactly the member named by type is set"},
		{"no member", hostTask("task-none", op(nil, 1, infrav1.HostOperation{Type: infrav1.OperationRetire})), "exactly the member named by type is set"},
		{"reserved type", hostTask("task-reserved", op(nil, 1, infrav1.HostOperation{Type: "RunCommand"})), "spec.operation.type"},
		{"bootstrap without preconditions", hostTask("task-bs-nopre", op(nil, 1, bootstrap)), "Bootstrap and ApplyNodeConfig carry preconditions"},
		{"reset reentry without preconditions", hostTask("task-re-nopre", op(nil, 1, infrav1.HostOperation{Type: infrav1.OperationReset,
			Reset: &infrav1.ResetOp{Semantics: infrav1.ResetReentry}})), "Reset with semantics Reentry carries preconditions"},
		{"GPU as the base profile", hostTask("task-gpu", op(nil, 1, infrav1.HostOperation{Type: infrav1.OperationPreflight,
			Preflight: &infrav1.PreflightOp{Profile: infrav1.PreflightProfileGPU}})), "profile is Install or ControlPlane"},
		{"osrepo without a manifest", hostTask("task-osrepo", op(nil, 1, infrav1.HostOperation{Type: infrav1.OperationRemediate,
			Remediate: &infrav1.RemediateOp{Fixes: []infrav1.PreflightFixID{"S-01"}, OSRepo: "osrepo/rocky9.8"}})), "osrepo needs releaseManifestDigest"},
		{"remediate a check that has no fix", hostTask("task-fix", op(nil, 1, infrav1.HostOperation{Type: infrav1.OperationRemediate,
			Remediate: &infrav1.RemediateOp{Fixes: []infrav1.PreflightFixID{"S-03"}}})), "spec.operation.remediate.fixes[0]"},
		{"bootstrap data outside matr-capi", hostTask("task-bs-ns", op(withPre, 1, func() infrav1.HostOperation {
			o := *bootstrap.DeepCopy()
			o.Bootstrap.DataSecret.Namespace = "kube-system"
			return o
		}())), "dataSecret lives in a matr-capi-<cluster> namespace"},
		{"kube-vip on a worker", hostTask("task-bs-worker", op(withPre, 1, func() infrav1.HostOperation {
			o := *bootstrap.DeepCopy()
			o.Bootstrap.ControlPlane = false
			return o
		}())), "kubeVIP is only for control-plane hosts"},
		{"empty node config", hostTask("task-anc-empty", op(withPre, 1, infrav1.HostOperation{Type: infrav1.OperationApplyNodeConfig,
			ApplyNodeConfig: &infrav1.ApplyNodeConfigOp{}})), "applyNodeConfig names at least one item"},
		{"artifact name without a kind", hostTask("task-art", op(nil, 1, infrav1.HostOperation{Type: infrav1.OperationStageArtifacts,
			StageArtifacts: &infrav1.StageArtifactsOp{ReleaseManifestDigest: digest, Artifacts: []string{"kubelet"}}})), "spec.operation.stageArtifacts.artifacts[0]"},
	}
	for _, tc := range cases {
		expect(t, tc.name, c.Create(ctx, tc.obj), tc.want)
	}

	// 一个任务对象上的序列：每个新操作都换新的序号，同一序号下操作不变。
	task := hostTask("rack3-node07", nil)
	if err := c.Create(ctx, task); err != nil {
		t.Fatal(err)
	}
	reentry := infrav1.HostOperation{Type: infrav1.OperationReset, Reset: &infrav1.ResetOp{Semantics: infrav1.ResetReentry}}
	deadline := metav1.NewTime(time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC))
	op(func(s *infrav1.HostTaskSpec) { withPre(s); s.Deadline = &deadline }, 1, reentry)(&task.Spec)
	expect(t, "first operation", c.Update(ctx, task), "")

	steps := []struct {
		name string
		mut  func(*infrav1.HostTaskSpec)
		want string
	}{
		{"change the operation under its sequence", func(s *infrav1.HostTaskSpec) { s.Operation.Reset.Semantics = infrav1.ResetReclaim },
			"an operation is written with a new sequence and does not change under it"},
		{"change the preconditions under the sequence", func(s *infrav1.HostTaskSpec) { s.Preconditions.NodeName = "other" },
			"an operation is written with a new sequence and does not change under it"},
		{"move the deadline under the sequence", func(s *infrav1.HostTaskSpec) { s.Deadline = nil },
			"an operation is written with a new sequence and does not change under it"},
		{"change the epoch under the sequence", func(s *infrav1.HostTaskSpec) { s.Epoch.Sequence = 2 },
			"an operation is written with a new sequence and does not change under it"},
		{"lower the sequence", func(s *infrav1.HostTaskSpec) { s.Sequence = 0; s.Operation = nil }, "sequence never decreases"},
		{"change hostID", func(s *infrav1.HostTaskSpec) { s.HostID = hostID2 }, "hostID is immutable"},
	}
	for _, st := range steps {
		changed := task.DeepCopy()
		st.mut(&changed.Spec)
		expect(t, st.name, c.Update(ctx, changed), st.want)
	}

	// 撤下过期未开始的操作：序号不变、操作清空。
	withdrawn := task.DeepCopy()
	withdrawn.Spec.Operation, withdrawn.Spec.Preconditions, withdrawn.Spec.Origin, withdrawn.Spec.Deadline = nil, nil, nil, nil
	expect(t, "withdraw the operation", c.Update(ctx, withdrawn), "")
	again := withdrawn.DeepCopy()
	op(withPre, 1, reentry)(&again.Spec)
	expect(t, "reuse the withdrawn sequence", c.Update(ctx, again), "an operation is written with a new sequence and does not change under it")
	next := withdrawn.DeepCopy()
	op(withPre, 2, reentry)(&next.Spec)
	expect(t, "next operation", c.Update(ctx, next), "")

	now := metav1.NewTime(time.Date(2026, 11, 14, 9, 31, 0, 0, time.UTC))
	next.Status = infrav1.HostTaskStatus{
		Completed: &infrav1.CompletedOp{TaskUID: next.UID, Epoch: next.Spec.Epoch, Sequence: 1},
		Current: &infrav1.CurrentOp{Sequence: 2, Type: infrav1.OperationReset, Phase: infrav1.OperationRunning, Step: "KubeadmReset",
			StartTime: &now},
		Messages: []string{"kubeadm reset ok; removed 37 registered items; kept 2 data paths"},
	}
	expect(t, "agent writes status", c.Status().Update(ctx, next), "")
	tooMany := next.DeepCopy()
	for range 11 {
		tooMany.Status.Messages = append(tooMany.Status.Messages, "m")
	}
	expect(t, "eleven messages", c.Status().Update(ctx, tooMany), "Too many")
	long := next.DeepCopy()
	long.Status.Messages = []string{strings.Repeat("x", 257)}
	expect(t, "message over 256 bytes", c.Status().Update(ctx, long), "Too long")
}

func hostFacts() *clusterv1alpha1.HostEnrollmentFacts {
	return &clusterv1alpha1.HostEnrollmentFacts{
		Pool: "general-x86", Hostname: "localhost.localdomain",
		MachineID: "4f1c9e2d7a3b4c5d6e7f8091a2b3c4e2", ProductUUID: "2b5e1c3d-4f6a-4b8c-9d0e-1f2a3b4c5d91",
		OSID: "rocky", OSVersionID: "9.8", Kernel: "5.14.0-611.el9.x86_64", Arch: "amd64",
		MACs: []string{"52:54:00:3a:7c:11"}, Addresses: []string{"10.20.3.17"}, SSHHostKeys: []string{sshKey},
	}
}

func testHostEnrollment(ctx context.Context, t *testing.T, c client.Client) {
	const requestID = "1f0c9a7e-4b2d-4c8e-9a1b-2c3d4e5f6a7b"
	enr := func(mut func(*clusterv1alpha1.EnrollmentSpec)) *clusterv1alpha1.Enrollment {
		e := &clusterv1alpha1.Enrollment{
			ObjectMeta: metav1.ObjectMeta{Namespace: infrav1.HostsNamespace},
			Spec: clusterv1alpha1.EnrollmentSpec{
				Type:            clusterv1alpha1.EnrollmentInitial,
				Subject:         clusterv1alpha1.EnrollmentSubject{Kind: clusterv1alpha1.SubjectHost},
				RequestID:       requestID,
				TokenID:         "k3x9p2ab0c",
				TokenSecretHash: digest,
				PublicKey:       "-----BEGIN PUBLIC KEY-----\nAAAA\n-----END PUBLIC KEY-----\n",
				CSR:             "-----BEGIN CERTIFICATE REQUEST-----\nAAAA\n-----END CERTIFICATE REQUEST-----\n",
				Reported:        &clusterv1alpha1.EnrollmentFacts{SourceAddress: "10.20.3.17", Host: hostFacts()},
			},
		}
		if mut != nil {
			mut(&e.Spec)
		}
		e.Name = clusterv1alpha1.HostInitialEnrollmentName(e.Spec.TokenID, requestID)
		return e
	}

	ok := enr(nil)
	expect(t, "host initial with facts", c.Create(ctx, ok), "")

	n := 0
	named := func(mut func(*clusterv1alpha1.EnrollmentSpec)) *clusterv1alpha1.Enrollment {
		n++
		e := enr(mut)
		e.Name = clusterv1alpha1.HostInitialEnrollmentName("case", strings.Repeat("0", n))
		return e
	}
	cases := []struct {
		name string
		obj  *clusterv1alpha1.Enrollment
		want string
	}{
		{"host initial without facts", named(func(s *clusterv1alpha1.EnrollmentSpec) { s.Reported.Host = nil }),
			"an Initial Host request carries reported.host"},
		{"host initial without reported", named(func(s *clusterv1alpha1.EnrollmentSpec) { s.Reported = nil }),
			"an Initial Host request carries reported.host"},
		{"agent request with host facts", named(func(s *clusterv1alpha1.EnrollmentSpec) {
			s.Subject = clusterv1alpha1.EnrollmentSubject{Kind: clusterv1alpha1.SubjectAgent, ClusterID: "prod-1-id"}
		}), "only Host requests carry reported.host"},
		{"host renewal without facts", named(func(s *clusterv1alpha1.EnrollmentSpec) {
			s.Type, s.TokenID, s.TokenSecretHash, s.Proof = clusterv1alpha1.EnrollmentRenewal, "", "", "MEUCIQ=="
			s.Subject.HostID, s.Reported = hostID, nil
		}), ""},
		{"machine-id not initialized", named(func(s *clusterv1alpha1.EnrollmentSpec) { s.Reported.Host.MachineID = "uninitialized" }),
			"spec.reported.host.machineID"},
		{"no MAC", named(func(s *clusterv1alpha1.EnrollmentSpec) { s.Reported.Host.MACs = nil }), "spec.reported.host.macs"},
		{"uppercase MAC", named(func(s *clusterv1alpha1.EnrollmentSpec) { s.Reported.Host.MACs = []string{"52:54:00:3A:7C:11"} }),
			"spec.reported.host.macs[0]"},
		{"address that is not an IP", named(func(s *clusterv1alpha1.EnrollmentSpec) { s.Reported.Host.Addresses = []string{"10.20.3.17/24"} }),
			"addresses must be IP addresses"},
		{"pool with a dot", named(func(s *clusterv1alpha1.EnrollmentSpec) { s.Reported.Host.Pool = "a.b" }), "spec.reported.host.pool"},
		{"malformed SSH fingerprint", named(func(s *clusterv1alpha1.EnrollmentSpec) { s.Reported.Host.SSHHostKeys = []string{"SHA256:short"} }),
			"spec.reported.host.sshHostKeys[0]"},
	}
	for _, tc := range cases {
		expect(t, tc.name, c.Create(ctx, tc.obj), tc.want)
	}

	changed := ok.DeepCopy()
	changed.Spec.Reported.Host.Hostname = "rack3-node07"
	expect(t, "change the host facts", c.Update(ctx, changed), "reported and expiresAt are immutable")

	// status.hostID 与 status.hostName 由注册控制器在批准与签发时写，之后不能改也不能删：provider 按
	// hostName 把一次写入的身份给那台 Host（生命周期规格 §8.4.5）。
	bad := ok.DeepCopy()
	bad.Status = clusterv1alpha1.EnrollmentStatus{Phase: clusterv1alpha1.EnrollmentPhaseApproved, HostName: "rack3.node07"}
	expect(t, "hostName with a dot", c.Status().Update(ctx, bad), "status.hostName")
	ok.Status = clusterv1alpha1.EnrollmentStatus{Phase: clusterv1alpha1.EnrollmentPhaseApproved, HostID: hostID}
	expect(t, "write hostID at approval", c.Status().Update(ctx, ok), "")
	ok.Status.Phase, ok.Status.HostName = clusterv1alpha1.EnrollmentPhaseIssued, "rack3-node07"
	expect(t, "write hostName at issuance", c.Status().Update(ctx, ok), "")

	rewrites := []struct {
		name string
		mut  func(*clusterv1alpha1.EnrollmentStatus)
		want string
	}{
		{"point the issued identity at another Host", func(s *clusterv1alpha1.EnrollmentStatus) { s.HostName = "rack3-node08" },
			"status.hostName is written once"},
		{"drop hostName", func(s *clusterv1alpha1.EnrollmentStatus) { s.HostName = "" }, "status.hostName is written once"},
		{"change hostID", func(s *clusterv1alpha1.EnrollmentStatus) { s.HostID = hostID2 }, "status.hostID is written once"},
		{"drop hostID", func(s *clusterv1alpha1.EnrollmentStatus) { s.HostID = "" }, "status.hostID is written once"},
		{"other status fields", func(s *clusterv1alpha1.EnrollmentStatus) { s.Message = "issued" }, ""},
	}
	for _, r := range rewrites {
		changed := ok.DeepCopy()
		r.mut(&changed.Status)
		expect(t, r.name, c.Status().Update(ctx, changed), r.want)
	}
	if err := c.Get(ctx, client.ObjectKeyFromObject(ok), ok); err != nil {
		t.Fatal(err)
	}
	// 经状态子资源去掉整段 status：类型上的转换规则不求值，根上的规则照样拦住。
	expect(t, "drop the whole status", c.Status().Patch(ctx, ok.DeepCopy(), mergePatch(`{"status":null}`)), "status.hostID is written once")
	// 改主资源时 status 取旧值，不受影响。
	relabel := ok.DeepCopy()
	relabel.Labels = map[string]string{"owner": "ops"}
	expect(t, "relabel the enrollment", c.Update(ctx, relabel), "")

	// Agent 主体的请求不带这两个字段。
	agent := &clusterv1alpha1.Enrollment{
		ObjectMeta: metav1.ObjectMeta{Name: "agent-initial", Namespace: infrav1.HostsNamespace},
		Spec: clusterv1alpha1.EnrollmentSpec{
			Type:            clusterv1alpha1.EnrollmentInitial,
			Subject:         clusterv1alpha1.EnrollmentSubject{Kind: clusterv1alpha1.SubjectAgent, ClusterID: "prod-1-id"},
			RequestID:       requestID,
			TokenID:         "a1b2c3d4e5",
			TokenSecretHash: digest,
			PublicKey:       ok.Spec.PublicKey,
			CSR:             ok.Spec.CSR,
		},
	}
	expect(t, "agent request", c.Create(ctx, agent), "")
	for _, st := range []clusterv1alpha1.EnrollmentStatus{{HostID: hostID}, {HostName: "rack3-node07"}} {
		changed := agent.DeepCopy()
		changed.Status = st
		expect(t, "host fields on an agent request", c.Status().Update(ctx, changed), "only Host requests carry status.hostID and status.hostName")
	}
}

// testSamples 确认 config/samples 里本组的样例能被 CRD 接受，样例不随字段变化而失效。
func testSamples(ctx context.Context, t *testing.T, c client.Client) {
	for _, name := range []string{"infrastructure_v1alpha1_host.yaml", "infrastructure_v1alpha1_hostpool.yaml"} {
		f, err := os.Open(filepath.Join(envtestutil.RootDir(t), "config", "samples", name))
		if err != nil {
			t.Fatal(err)
		}
		obj := &unstructured.Unstructured{}
		err = utilyaml.NewYAMLOrJSONDecoder(f, 4096).Decode(&obj.Object)
		_ = f.Close()
		if err != nil {
			t.Fatalf("%s：%v", name, err)
		}
		expect(t, name, c.Create(ctx, obj), "")
	}
}
