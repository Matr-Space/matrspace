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

package relay

import (
	"flag"
	"strings"
	"testing"
)

func TestDefaultOptions(t *testing.T) {
	for name, o := range map[string]Options{"member": DefaultMemberOptions(), "hub": DefaultHubOptions()} {
		if err := o.Validate(); err != nil {
			t.Errorf("%s：默认配置不合格：%v", name, err)
		}
		if !o.Enabled() || o.BindAddress != ":9440" || o.Audience != "matrspace.com/metrics-relay" {
			t.Errorf("%s：%+v", name, o)
		}
	}
	// 计划 §12.2.3 与规格 X2 §3 的名字。
	if got := DefaultMemberOptions().AllowedSA; got != "matr-ext-observability/observability-cluster-vmagent" {
		t.Errorf("member AllowedSA = %q", got)
	}
	if got := DefaultHubOptions().AllowedSA; got != "matr-ext-observability-cluster/observability-cluster-vmagent" {
		t.Errorf("hub AllowedSA = %q", got)
	}
}

func TestOptionsValidate(t *testing.T) {
	with := func(f func(*Options)) Options {
		o := DefaultMemberOptions()
		f(&o)
		return o
	}
	cases := []struct {
		name string
		o    Options
		want string // 错误里应有的片段；空表示合格
	}{
		{"默认", DefaultMemberOptions(), ""},
		{"只听回环", with(func(o *Options) { o.BindAddress = "127.0.0.1:9440" }), ""},
		{"IPv6", with(func(o *Options) { o.BindAddress = "[::]:9440" }), ""},
		{"随机端口", with(func(o *Options) { o.BindAddress = "127.0.0.1:0" }), ""},
		{"不起中继时不查其余各项", Options{BindAddress: Disabled}, ""},
		{"空地址也是不起中继", Options{}, ""},
		{"缺端口", with(func(o *Options) { o.BindAddress = "9440" }), "bind-address"},
		{"端口不是数字", with(func(o *Options) { o.BindAddress = ":http" }), "invalid port"},
		{"端口越界", with(func(o *Options) { o.BindAddress = ":65536" }), "invalid port"},
		{"端口为空", with(func(o *Options) { o.BindAddress = "127.0.0.1:" }), "invalid port"},
		{"SA 缺斜杠", with(func(o *Options) { o.AllowedSA = "observability-cluster-vmagent" }), "allowed-serviceaccount"},
		{"SA 为空", with(func(o *Options) { o.AllowedSA = "" }), "allowed-serviceaccount"},
		{"SA 多一段", with(func(o *Options) { o.AllowedSA = "a/b/c" }), "allowed-serviceaccount"},
		{"SA 命名空间大写", with(func(o *Options) { o.AllowedSA = "Matr/x" }), "allowed-serviceaccount"},
		{"SA 名字为空", with(func(o *Options) { o.AllowedSA = "matr-ext-observability/" }), "allowed-serviceaccount"},
		{"SA 带冒号（会拼出别的用户名）", with(func(o *Options) { o.AllowedSA = "ns/a:b" }), "allowed-serviceaccount"},
		{"受众为空", with(func(o *Options) { o.Audience = "" }), "audience"},
		{"受众带空格", with(func(o *Options) { o.Audience = " matrspace.com/metrics-relay" }), "audience"},
		{"负的请求体上限", with(func(o *Options) { o.MaxBodyBytes = -1 }), "MaxBodyBytes"},
		{"负的名额", with(func(o *Options) { o.MaxInFlight = -1 }), "MaxInFlight"},
		{"为 0 的上限取默认值，合格", with(func(o *Options) { o.MaxBodyBytes, o.MaxInFlight = 0, 0 }), ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.o.Validate()
			if tc.want == "" {
				if err != nil {
					t.Fatalf("期望合格，得到 %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("期望含 %q 的错误，得到 %v", tc.want, err)
			}
		})
	}
}

func TestParseServiceAccount(t *testing.T) {
	ns, name, err := ParseServiceAccount("matr-ext-observability/observability-cluster-vmagent")
	if err != nil || ns != "matr-ext-observability" || name != "observability-cluster-vmagent" {
		t.Fatalf("%q %q %v", ns, name, err)
	}
	if got := serviceAccountUsername(ns, name); got != "system:serviceaccount:matr-ext-observability:observability-cluster-vmagent" {
		t.Fatalf("用户名 = %q", got)
	}
	// ServiceAccount 的名字是 DNS-1123 子域名：可以带点。
	if _, _, err := ParseServiceAccount("ns/a.b"); err != nil {
		t.Fatalf("带点的名字应合格：%v", err)
	}
	for _, s := range []string{"", "/", "ns/", "/name", "ns", "ns/name/x", "NS/name", "ns/Name", "ns/a_b", "n s/name", strings.Repeat("a", 64) + "/x"} {
		if _, _, err := ParseServiceAccount(s); err == nil {
			t.Errorf("%q 应不合格", s)
		}
	}
}

func TestBindFlags(t *testing.T) {
	o := DefaultMemberOptions()
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	o.BindFlags(fs)
	for _, name := range []string{"metrics-relay-bind-address", "metrics-relay-allowed-serviceaccount", "metrics-relay-audience"} {
		if fs.Lookup(name) == nil {
			t.Fatalf("没有参数 --%s", name)
		}
	}
	if err := fs.Parse([]string{
		"--metrics-relay-bind-address=127.0.0.1:19440",
		"--metrics-relay-allowed-serviceaccount=ns/sa",
		"--metrics-relay-audience=aud",
	}); err != nil {
		t.Fatal(err)
	}
	if o.BindAddress != "127.0.0.1:19440" || o.AllowedSA != "ns/sa" || o.Audience != "aud" {
		t.Fatalf("%+v", o)
	}
	// 默认值取绑定时 o 的值。
	h := DefaultHubOptions()
	fs = flag.NewFlagSet("hub", flag.ContinueOnError)
	h.BindFlags(fs)
	if got := fs.Lookup("metrics-relay-allowed-serviceaccount").DefValue; got != DefaultHubAllowedServiceAccount {
		t.Fatalf("hub 的默认 SA = %q", got)
	}
	if err := fs.Parse([]string{"--metrics-relay-bind-address=0"}); err != nil || h.Enabled() {
		t.Fatalf("--metrics-relay-bind-address=0 应关闭中继：%v %+v", err, h)
	}
}
