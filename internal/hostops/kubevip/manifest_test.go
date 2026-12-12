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

package kubevip

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/yaml"
)

var update = flag.Bool("update", false, "rewrite the golden files under testdata/")

func testConfig() Config {
	return Config{Address: "192.0.2.10", Port: 6443, Interface: "enp1s0", Image: "ghcr.io/kube-vip/kube-vip:v1.3.2"}
}

// TestManifestGolden：super-admin 与 admin 两种清单与金样逐字节相同（lc §13.1）。改了清单就用 -update 重写金样，
// 并在评审里看金样的差异。
func TestManifestGolden(t *testing.T) {
	for _, k := range []Kubeconfig{SuperAdmin, Admin} {
		t.Run(string(k), func(t *testing.T) {
			got, err := Manifest(testConfig(), k)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join("testdata", "kube-vip-"+string(k)+".yaml")
			if *update {
				if err := os.WriteFile(path, got, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("清单与金样 %s 不同（go test -run TestManifestGolden -update 重写）：\n%s", path, got)
			}
			again, _ := Manifest(testConfig(), k)
			if !bytes.Equal(got, again) {
				t.Fatal("同样的参数两次得到不同的字节")
			}
		})
	}
}

// TestManifestShape 逐项核对 lc §9.6 的要求，不只靠金样：金样被 -update 改坏时这里还挡得住。
func TestManifestShape(t *testing.T) {
	for _, tc := range []struct {
		k        Kubeconfig
		hostPath string
	}{{SuperAdmin, SuperAdminKubeconfig}, {Admin, AdminKubeconfig}} {
		raw, err := Manifest(testConfig(), tc.k)
		if err != nil {
			t.Fatal(err)
		}
		var pod corev1.Pod
		if err := yaml.UnmarshalStrict(raw, &pod); err != nil {
			t.Fatal(err)
		}
		if pod.Name != "kube-vip" || pod.Namespace != "kube-system" || !pod.Spec.HostNetwork {
			t.Fatalf("%s：名字、命名空间或 hostNetwork 不对", tc.k)
		}
		if len(pod.Spec.Volumes) != 1 || pod.Spec.Volumes[0].HostPath == nil {
			t.Fatalf("%s：应只有一个 hostPath 卷", tc.k)
		}
		hp := pod.Spec.Volumes[0].HostPath
		if hp.Path != tc.hostPath || hp.Type == nil || *hp.Type != corev1.HostPathFile {
			t.Fatalf("%s：hostPath %s 类型 %v，期望 %s、File（文件不在时不能被建成目录）", tc.k, hp.Path, hp.Type, tc.hostPath)
		}
		c := pod.Spec.Containers[0]
		if c.Image != testConfig().Image || c.ImagePullPolicy != corev1.PullIfNotPresent {
			t.Fatalf("%s：镜像 %s %s", tc.k, c.Image, c.ImagePullPolicy)
		}
		if len(c.Ports) != 0 {
			t.Fatalf("%s：不应声明端口", tc.k)
		}
		if m := c.VolumeMounts[0]; m.MountPath != "/etc/kubernetes/admin.conf" || !m.ReadOnly {
			t.Fatalf("%s：挂载 %+v", tc.k, m)
		}
		caps := c.SecurityContext.Capabilities
		if len(caps.Drop) != 1 || caps.Drop[0] != "ALL" || len(caps.Add) != 2 {
			t.Fatalf("%s：capabilities %+v", tc.k, caps)
		}
		env := map[string]string{}
		for _, e := range c.Env {
			env[e.Name] = e.Value
		}
		for k, v := range map[string]string{
			"vip_arp": "true", "port": "6443", "vip_interface": "enp1s0", "vip_subnet": "32", "cp_enable": "true",
			"cp_namespace": "kube-system", "vip_leaderelection": "true", "vip_leasename": "plndr-cp-lock",
			"vip_leaseduration": "15", "vip_renewdeadline": "10", "vip_retryperiod": "2", "address": "192.0.2.10",
			"prometheus_server": "",
		} {
			got, ok := env[k]
			if !ok || got != v {
				t.Errorf("%s：环境变量 %s=%q（存在 %v），期望 %q", tc.k, k, got, ok, v)
			}
		}
		if len(env) != 14 {
			t.Errorf("%s：环境变量多出或少了：%v", tc.k, env)
		}
		if len(pod.Spec.HostAliases) != 1 || pod.Spec.HostAliases[0].IP != "127.0.0.1" || pod.Spec.HostAliases[0].Hostnames[0] != "kubernetes" {
			t.Errorf("%s：hostAliases %+v", tc.k, pod.Spec.HostAliases)
		}
	}
}

func TestValidate(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*Config)
		want   string
	}{
		{"IPv6", func(c *Config) { c.Address = "2001:db8::1" }, "IPv4"},
		{"不是地址", func(c *Config) { c.Address = "vip.example" }, "IPv4"},
		{"未指定地址", func(c *Config) { c.Address = "0.0.0.0" }, "IPv4"},
		{"环回", func(c *Config) { c.Address = "127.0.0.1" }, "IPv4"},
		{"组播", func(c *Config) { c.Address = "224.0.0.1" }, "IPv4"},
		{"带前缀长度", func(c *Config) { c.Address = "192.0.2.10/32" }, "IPv4"},
		{"非规范写法", func(c *Config) { c.Address = "192.0.2.010" }, "IPv4"},
		{"端口 0", func(c *Config) { c.Port = 0 }, "port"},
		{"端口越界", func(c *Config) { c.Port = 70000 }, "port"},
		{"网卡名过长", func(c *Config) { c.Interface = "a234567890123456" }, "interface"},
		{"网卡名带斜杠", func(c *Config) { c.Interface = "eth0/1" }, "interface"},
		{"网卡名带空白", func(c *Config) { c.Interface = "eth 0" }, "interface"},
		{"网卡名为空", func(c *Config) { c.Interface = "" }, "interface"},
		{"网卡名 ..", func(c *Config) { c.Interface = ".." }, "interface"},
		{"空镜像", func(c *Config) { c.Image = "" }, "empty image"},
		{"镜像缺 tag", func(c *Config) { c.Image = "ghcr.io/kube-vip/kube-vip" }, "fully qualified"},
		{"镜像缺仓库主机", func(c *Config) { c.Image = "kube-vip/kube-vip:v1.3.2" }, "fully qualified"},
		{"别的仓库", func(c *Config) { c.Image = "registry.example/kube-vip/kube-vip:v1.3.2" }, "not in repository"},
		{"别的镜像", func(c *Config) { c.Image = "ghcr.io/kube-vip/kube-vip-cloud-provider:v1" }, "not in repository"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := testConfig()
			tc.mutate(&c)
			err := c.Validate()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("得到 %v，期望含 %q 的错误", err, tc.want)
			}
			if _, err := Manifest(c, Admin); err == nil {
				t.Fatal("参数不合法时 Manifest 应当报错")
			}
		})
	}

	c := testConfig()
	c.Image = "ghcr.io/kube-vip/kube-vip@sha256:" + strings.Repeat("a", 64)
	if err := c.Validate(); err != nil {
		t.Fatalf("按 digest 引用应当接受：%v", err)
	}
	if _, err := Manifest(testConfig(), Kubeconfig("root")); err == nil {
		t.Fatal("未知的 kubeconfig 应当报错")
	}
	if got := testConfig().Endpoint(); got != "192.0.2.10:6443" {
		t.Fatalf("Endpoint() = %s", got)
	}
	if got := (Config{Address: "x", Port: 6443}).Endpoint(); got != "" {
		t.Fatalf("不合法的地址应得到空串，得到 %q", got)
	}
}
