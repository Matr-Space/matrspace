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
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/opencontainers/go-digest"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func dg(s string) digest.Digest { return digest.FromString(s) }

const (
	apiserverRef = "registry.k8s.io/kube-apiserver:v1.36.8"
	ciliumRef    = "quay.io/cilium/cilium:v1.20.5"
	pauseRef     = "registry.k8s.io/pause:3.10.2"
	kubeVIPRef   = "ghcr.io/kube-vip/kube-vip:v1.3.2"
	matrAPIRef   = "registry.matrspace.invalid/matrspace/matr-apiserver:v0.3.0"
	agentRef     = "registry.matrspace.invalid/matrspace/matr-agent:v0.3.0"
	capiRef      = "registry.k8s.io/cluster-api/cluster-api-controller:v1.15.0"
	hubPrefix    = "10.0.0.10:5000/matrspace"
)

var manifestImages = []Image{
	{Ref: apiserverRef, Digest: dg("apiserver"), Roles: []string{RoleHubSystem, RoleMemberSystem}},
	{Ref: ciliumRef, Digest: dg("cilium"), Roles: []string{RoleHubSystem, RoleMemberSystem}},
	{Ref: pauseRef, Digest: dg("pause"), Roles: []string{RoleHubSystem, RoleMemberSystem}},
	{Ref: kubeVIPRef, Digest: dg("kube-vip"), Roles: []string{RoleMemberSystem}},
	{Ref: matrAPIRef, Digest: dg("matr-apiserver"), Roles: []string{RoleHubSystem}},
	{Ref: agentRef, Digest: dg("matr-agent"), Roles: []string{RoleMemberSystem}},
	{Ref: capiRef, Digest: dg("capi"), Roles: []string{"hub-extension:cluster-lifecycle"}},
}

func repoOf(ref string) string { return ref[:strings.LastIndex(ref, ":")] }

func digestRef(ref, d string) string { return repoOf(ref) + "@" + dg(d).String() }

// pod 造一个 Pod：一个容器，拉取策略 IfNotPresent，调度在 node-1，状态里的 imageID 按 containerd 的写法。
func pod(ns, name, image string, mutate ...func(*corev1.Pod)) corev1.Pod {
	p := corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name},
		Spec: corev1.PodSpec{
			NodeName:   "node-1",
			Containers: []corev1.Container{{Name: "main", Image: image, ImagePullPolicy: corev1.PullIfNotPresent}},
		},
	}
	for _, m := range mutate {
		m(&p)
	}
	return p
}

func running(imageID string) func(*corev1.Pod) {
	return func(p *corev1.Pod) {
		p.Status.ContainerStatuses = []corev1.ContainerStatus{{Name: "main", ImageID: imageID}}
	}
}

// pinnedNode 是 node-1 上的 CRI 镜像：清单里的系统镜像都按两个名字导入并钉住（hostops.ImportImages 的结果）。
func pinnedNode() map[string][]CRIImage {
	var imgs []CRIImage
	for _, img := range manifestImages {
		imgs = append(imgs, CRIImage{
			ID: "sha256:" + strings.Repeat("c", 64), RepoTags: []string{img.Ref},
			RepoDigests: []string{repoOf(img.Ref) + "@" + img.Digest.String()}, Pinned: true,
		})
	}
	return map[string][]CRIImage{"node-1": imgs}
}

func healthyHubPods() []corev1.Pod {
	return []corev1.Pod{
		pod("kube-system", "kube-apiserver-node-1", apiserverRef, running(digestRef(apiserverRef, "apiserver"))),
		pod("kube-system", "cilium-x", ciliumRef+"@"+dg("cilium").String()),
		pod("matr-platform", "matr-apiserver-0", digestRef(matrAPIRef, "matr-apiserver"), running("sha256:"+strings.Repeat("e", 64))),
		pod("default", "user-app", "nginx", func(p *corev1.Pod) { p.Spec.Containers[0].ImagePullPolicy = corev1.PullAlways }),
	}
}

func reasons(fs []Finding) []string {
	var out []string
	for _, f := range fs {
		out = append(out, f.Pod+":"+string(f.Reason))
	}
	return out
}

// TestAuditHealthyHub：按 hub 规则审计一个合规的 hub 没有发现；别的命名空间（default）不审计；可选命名空间
// 不存在也不算发现。
func TestAuditHealthyHub(t *testing.T) {
	got := Audit(Input{
		Images:     manifestImages,
		Policies:   HubPolicies(hubPrefix),
		Namespaces: []string{"default", "kube-system", "matr-platform"},
		Pods:       healthyHubPods(),
		NodeImages: pinnedNode(),
	})
	if len(got) != 0 {
		t.Fatalf("findings on a healthy hub: %v", got)
	}
}

// TestAuditFindings：每条规则单独违反一次。
func TestAuditFindings(t *testing.T) {
	unpinned := pinnedNode()
	for i := range unpinned["node-1"] {
		if unpinned["node-1"][i].RepoTags[0] == ciliumRef {
			unpinned["node-1"][i].Pinned = false
		}
	}
	cases := []struct {
		name  string
		pods  []corev1.Pod
		nodes map[string][]CRIImage
		ns    []string
		want  []string
	}{
		{"pull policy Always", []corev1.Pod{pod("kube-system", "a", ciliumRef, func(p *corev1.Pod) {
			p.Spec.Containers[0].ImagePullPolicy = corev1.PullAlways
		})}, nil, nil, []string{"a:PullPolicyAlways"}},
		{"defaulted policy of an untagged image", []corev1.Pod{pod("kube-system", "a", "registry.k8s.io/pause", func(p *corev1.Pod) {
			p.Spec.Containers[0].ImagePullPolicy = ""
		})}, nil, nil, []string{"a:NotInManifest", "a:PullPolicyAlways"}},
		{"tag drift", []corev1.Pod{pod("kube-system", "a", "registry.k8s.io/pause:3.9")}, nil, nil, []string{"a:NotInManifest"}},
		{"index digest instead of the platform digest", []corev1.Pod{pod("kube-system", "a", ciliumRef+"@"+dg("cilium-index").String())},
			nil, nil, []string{"a:NotInManifest"}},
		{"member-only image on the hub", []corev1.Pod{pod("kube-system", "a", kubeVIPRef)}, nil, nil, []string{"a:RoleNotAllowed"}},
		{"running another digest", []corev1.Pod{pod("kube-system", "a", ciliumRef, running(digestRef(ciliumRef, "evil")))},
			nil, nil, []string{"a:RunningDigestMismatch"}},
		{"not pinned", []corev1.Pod{pod("kube-system", "a", ciliumRef)}, unpinned, nil, []string{"a:NotPinned"}},
		{"not on the node", []corev1.Pod{pod("kube-system", "a", ciliumRef)}, map[string][]CRIImage{"node-1": {}}, nil, []string{"a:NotOnNode"}},
		{"digest name missing on the node", []corev1.Pod{pod("matr-platform", "a", digestRef(matrAPIRef, "matr-apiserver"))},
			map[string][]CRIImage{"node-1": {{RepoTags: []string{matrAPIRef}, Pinned: true}}}, nil, []string{"a:NotOnNode"}},
		{"node not inspected", []corev1.Pod{pod("kube-system", "a", ciliumRef)}, map[string][]CRIImage{}, nil, []string{"a:NodeNotInspected"}},
		{"unscheduled", []corev1.Pod{pod("kube-system", "a", ciliumRef, func(p *corev1.Pod) { p.Spec.NodeName = "" })}, nil, nil,
			[]string{"a:Unscheduled"}},
		{"invalid reference", []corev1.Pod{pod("kube-system", "a", "Bad Image")}, nil, nil, []string{"a:InvalidReference"}},
		{"init container", []corev1.Pod{pod("kube-system", "a", ciliumRef, func(p *corev1.Pod) {
			p.Spec.InitContainers = []corev1.Container{{Name: "init", Image: "busybox:1.37", ImagePullPolicy: corev1.PullIfNotPresent}}
		})}, nil, nil, []string{"a:NotInManifest"}},
		{"ephemeral containers are not audited", []corev1.Pod{pod("kube-system", "a", ciliumRef, func(p *corev1.Pod) {
			p.Spec.EphemeralContainers = []corev1.EphemeralContainer{{EphemeralContainerCommon: corev1.EphemeralContainerCommon{
				Name: "debug", Image: "busybox", ImagePullPolicy: corev1.PullAlways}}}
		})}, nil, nil, nil},
		{"namespace missing", nil, nil, []string{"kube-system"}, []string{":NamespaceMissing", ":NamespaceEmpty"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			nodes := maps.Clone(tc.nodes)
			if nodes == nil {
				nodes = pinnedNode()
			}
			pods := tc.pods
			// 两个系统命名空间各放一个合规的 Pod（在另一个节点上），免得出现 NamespaceEmpty。
			if tc.ns == nil {
				nodes["node-2"] = pinnedNode()["node-1"]
				onNode2 := func(p *corev1.Pod) { p.Spec.NodeName = "node-2" }
				pods = append(pods, pod("matr-platform", "ok", matrAPIRef, onNode2), pod("kube-system", "ok", pauseRef, onNode2))
			}
			got := reasons(Audit(Input{Images: manifestImages, Policies: HubPolicies(hubPrefix), Namespaces: tc.ns, Pods: pods, NodeImages: nodes}))
			slices.Sort(got)
			want := slices.Clone(tc.want)
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Errorf("findings = %v, want %v", got, want)
			}
		})
	}
}

// TestAuditLifecycleNamespace：系统扩展的组件按 digest、经 hub 仓库引用，不要求钉住（lc §11.2）。
func TestAuditLifecycleNamespace(t *testing.T) {
	viaHub := hubPrefix + "/images/" + repoOf(capiRef) + "@" + dg("capi").String()
	cases := []struct {
		name, image string
		want        []string
	}{
		{"digest via the hub registry", viaHub, nil},
		{"tag via the hub registry", hubPrefix + "/images/" + capiRef, []string{"c:DigestRequired"}},
		{"upstream digest", digestRef(capiRef, "capi"), []string{"c:NotFromRegistry"}},
		{"other prefix", "10.0.0.10:5000/other/images/" + repoOf(capiRef) + "@" + dg("capi").String(), []string{"c:NotFromRegistry", "c:NotInManifest"}},
		{"mapping without the canonical host", hubPrefix + "/images/cluster-api/cluster-api-controller@" + dg("capi").String(),
			[]string{"c:NotFromRegistry", "c:NotInManifest"}},
		{"hub-system image in the extension namespace", hubPrefix + "/images/" + repoOf(pauseRef) + "@" + dg("pause").String(),
			[]string{"c:RoleNotAllowed"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pods := append(healthyHubPods(), pod("matr-ext-cluster-lifecycle", "c", tc.image))
			got := reasons(Audit(Input{Images: manifestImages, Policies: HubPolicies(hubPrefix), Pods: pods,
				NodeImages: map[string][]CRIImage{"node-1": pinnedNode()["node-1"]}}))
			slices.Sort(got)
			if !slices.Equal(got, tc.want) {
				t.Errorf("findings = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestAuditLifecycleWithoutRegistryPrefix：没给 hub 仓库的前缀时，系统扩展命名空间里经仓库的合规引用与直接拉
// 上游的引用都只记一条 NotFromRegistry（无从核对来源），不会出现前者报 NotInManifest、后者通过的颠倒结果；
// 那里没有 Pod 时仍然没有发现。
func TestAuditLifecycleWithoutRegistryPrefix(t *testing.T) {
	healthy := Audit(Input{Images: manifestImages, Policies: HubPolicies(""), Pods: healthyHubPods(), NodeImages: pinnedNode()})
	if len(healthy) != 0 {
		t.Fatalf("findings on a healthy hub without lifecycle Pods: %v", healthy)
	}
	for name, image := range map[string]string{
		"digest via the hub registry": hubPrefix + "/images/" + repoOf(capiRef) + "@" + dg("capi").String(),
		"upstream digest":             digestRef(capiRef, "capi"),
	} {
		t.Run(name, func(t *testing.T) {
			pods := append(healthyHubPods(), pod(LifecycleNamespace, "c", image))
			got := Audit(Input{Images: manifestImages, Policies: HubPolicies(""), Pods: pods, NodeImages: pinnedNode()})
			if r := reasons(got); !slices.Equal(r, []string{"c:NotFromRegistry"}) {
				t.Fatalf("findings = %v, want [c:NotFromRegistry]", got)
			}
			if !strings.Contains(got[0].Detail, "registry prefix not configured") {
				t.Errorf("detail = %q", got[0].Detail)
			}
		})
	}
}

// TestAuditInvalidImageEntries：Input.Images 没经过 LoadImages 时逐项核对：没有标签、端口被当成标签、digest 不
// 合法、没有角色、重复的项各记一条 InvalidImageEntry 而不是 panic 或被错拆；合法的项照常参与比对。
func TestAuditInvalidImageEntries(t *testing.T) {
	images := append(slices.Clone(manifestImages),
		Image{Ref: "busybox", Digest: dg("busybox"), Roles: []string{RoleHubSystem}},
		Image{Ref: "host:5000/app", Digest: dg("app"), Roles: []string{RoleHubSystem}},
		Image{Ref: "registry.k8s.io/etcd:3.6.5", Digest: "sha256:1", Roles: []string{RoleHubSystem}},
		Image{Ref: "registry.k8s.io/coredns/coredns:v1.13.1", Digest: dg("coredns")},
		Image{Ref: pauseRef, Digest: dg("pause-again"), Roles: []string{RoleHubSystem}},
	)
	got := Audit(Input{Images: images, Policies: HubPolicies(hubPrefix), Pods: healthyHubPods(), NodeImages: pinnedNode()})
	var invalid []string
	for _, f := range got {
		if f.Reason != ReasonInvalidImageEntry || f.Namespace != "" {
			t.Errorf("unexpected finding %v", f)
			continue
		}
		invalid = append(invalid, f.Image)
	}
	want := []string{"busybox", "host:5000/app", "registry.k8s.io/etcd:3.6.5", "registry.k8s.io/coredns/coredns:v1.13.1", pauseRef}
	if !slices.Equal(invalid, want) {
		t.Errorf("invalid entries = %v, want %v", invalid, want)
	}
	if s := got[0].String(); !strings.HasPrefix(s, "image list: InvalidImageEntry busybox: ") {
		t.Errorf("String = %q", s)
	}
}

// TestAuditMember：成员集群的系统 Pod 只能用 member-system 镜像；name:tag@digest 按 digest 名在节点上查。
func TestAuditMember(t *testing.T) {
	pods := []corev1.Pod{
		pod("kube-system", "cilium", ciliumRef+"@"+dg("cilium").String()),
		pod("kube-system", "kube-vip-node-1", kubeVIPRef),
		pod("matr-system", "matr-agent", digestRef(agentRef, "matr-agent"), running(digestRef(agentRef, "matr-agent"))),
	}
	if got := Audit(Input{Images: manifestImages, Policies: MemberPolicies(), Pods: pods, NodeImages: pinnedNode()}); len(got) != 0 {
		t.Fatalf("findings on a healthy member: %v", got)
	}
	pods = append(pods, pod("matr-system", "hub-only", matrAPIRef))
	got := reasons(Audit(Input{Images: manifestImages, Policies: MemberPolicies(), Pods: pods, NodeImages: pinnedNode()}))
	if !slices.Equal(got, []string{"hub-only:RoleNotAllowed"}) {
		t.Errorf("findings = %v", got)
	}
}

func TestLoadImages(t *testing.T) {
	good := fmt.Sprintf(`[{"ref":%q,"digest":%q,"roles":["hub-system","hub-extension:cluster-lifecycle"]}]`, pauseRef, dg("pause"))
	imgs, err := LoadImages(strings.NewReader(good))
	if err != nil || len(imgs) != 1 || imgs[0].Digest != dg("pause") {
		t.Fatalf("LoadImages = %+v, %v", imgs, err)
	}
	d := dg("x").String()
	for name, in := range map[string]string{
		"unknown field":   `[{"ref":"registry.k8s.io/pause:3.10.2","digest":"` + d + `","roles":["hub-system"],"extra":1}]`,
		"short name":      `[{"ref":"pause:3.10.2","digest":"` + d + `","roles":["hub-system"]}]`,
		"ref with digest": `[{"ref":"registry.k8s.io/pause@` + d + `","digest":"` + d + `","roles":["hub-system"]}]`,
		"bad digest":      `[{"ref":"registry.k8s.io/pause:3.10.2","digest":"sha256:1","roles":["hub-system"]}]`,
		"no roles":        `[{"ref":"registry.k8s.io/pause:3.10.2","digest":"` + d + `","roles":[]}]`,
		"bad role":        `[{"ref":"registry.k8s.io/pause:3.10.2","digest":"` + d + `","roles":["admin"]}]`,
		"duplicate": `[{"ref":"registry.k8s.io/pause:3.10.2","digest":"` + d + `","roles":["hub-system"]},` +
			`{"ref":"registry.k8s.io/pause:3.10.2","digest":"` + d + `","roles":["member-system"]}]`,
		"empty":    `[]`,
		"trailing": `[{"ref":"registry.k8s.io/pause:3.10.2","digest":"` + d + `","roles":["hub-system"]}] []`,
		"object":   `{}`,
	} {
		if _, err := LoadImages(strings.NewReader(in)); err == nil {
			t.Errorf("%s: LoadImages accepted %s", name, in)
		}
	}
}

func TestParseCRIImages(t *testing.T) {
	// crictl v1.36 的输出形状（protojson，EmitDefaultValues）。
	out := `{
  "images": [
    {
      "id": "sha256:` + strings.Repeat("a", 64) + `",
      "repoTags": ["registry.k8s.io/pause:3.10.2"],
      "repoDigests": ["registry.k8s.io/pause@` + dg("pause").String() + `"],
      "size": "320368",
      "uid": null,
      "username": "",
      "spec": null,
      "pinned": true
    }
  ]
}`
	imgs, err := ParseCRIImages([]byte(out))
	if err != nil || len(imgs) != 1 || !imgs[0].Pinned || imgs[0].RepoTags[0] != pauseRef {
		t.Fatalf("ParseCRIImages = %+v, %v", imgs, err)
	}
	if imgs, err := ParseCRIImages([]byte(`{"images":[]}`)); err != nil || len(imgs) != 0 {
		t.Errorf("empty list = %v, %v", imgs, err)
	}
	for _, bad := range []string{``, `{}`, `[]`, `{"images":{}}`, `not json`} {
		if _, err := ParseCRIImages([]byte(bad)); err == nil {
			t.Errorf("ParseCRIImages(%q) accepted", bad)
		}
	}
}

func TestFindingString(t *testing.T) {
	f := Finding{Namespace: "kube-system", Pod: "p", Container: "c", Node: "n", Image: "i", Reason: ReasonNotPinned, Detail: "d"}
	if got := f.String(); got != "kube-system/p[c]: NotPinned i on n: d" {
		t.Errorf("String = %q", got)
	}
	if got := (Finding{Namespace: "ns", Reason: ReasonNamespaceMissing}).String(); got != "ns: NamespaceMissing" {
		t.Errorf("String = %q", got)
	}
}

func TestRunningDigest(t *testing.T) {
	d := dg("x")
	for in, want := range map[string]digest.Digest{
		"registry.k8s.io/pause@" + d.String():                   d,
		"docker-pullable://registry.k8s.io/pause@" + d.String(): d,
		"sha256:" + strings.Repeat("a", 64):                     "",
		"registry.k8s.io/pause@sha256:short":                    "",
		"":                                                      "",
	} {
		if got := runningDigest(in); got != want {
			t.Errorf("runningDigest(%q) = %q, want %q", in, got, want)
		}
	}
}
