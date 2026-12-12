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

package main

import (
	"flag"
	"maps"
	"reflect"
	"slices"
	"testing"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
)

// 接线的顺序就是 mount 的顺序。可观测与主机面要排在机器端点之前：它们填的 hubDeps.metricsWrite、
// hostPlane、hostPools 由 wire_machine.go 在 mount 时取用（计划 XK12），排到后面就取到空值，机器端点
// 对这些路径一律 404 而不报错。
func TestWiringListOrder(t *testing.T) {
	var got []string
	for _, w := range newTestHub().wirings {
		got = append(got, w.name)
	}
	want := []string{
		"authn", "oauth", "reauth", "longconn", "hubproxy", "clusterproxy", "agent-local",
		"observability", "host", "machine", "mcp", "query",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("接线顺序 = %v，期望 %v", got, want)
	}
	machine := slices.Index(got, "machine")
	for _, name := range []string{"observability", "host"} {
		if i := slices.Index(got, name); i < 0 || i > machine {
			t.Errorf("%s 排在第 %d，应在 machine（第 %d）之前", name, i, machine)
		}
	}
}

// hooks 要列全 wireOptions 的每个字段、顺序一致：漏掉一个，那块接线的参数就不会被绑定，命令行上给了
// 也报“未定义的参数”。每块接线的参数类型各不相同，按类型核对就能发现漏列与重列。
func TestWireOptionsHooks(t *testing.T) {
	var o wireOptions
	hooks := o.hooks()
	v := reflect.ValueOf(&o).Elem()
	if len(hooks) != v.NumField() {
		t.Fatalf("hooks() 有 %d 项，wireOptions 有 %d 个字段", len(hooks), v.NumField())
	}
	for i, hk := range hooks {
		f := v.Field(i)
		if got := reflect.TypeOf(hk); got != f.Addr().Type() || reflect.ValueOf(hk).Pointer() != f.Addr().Pointer() {
			t.Errorf("hooks()[%d] 是 %v，应是字段 %s（%v）的地址", i, got, v.Type().Field(i).Name, f.Addr().Type())
		}
	}
}

// singleClusterOptions.bindFlags 绑定的参数 = v0.3.0-alpha.1 的五个单集群参数（名字与默认值不变）
// + 各块接线经 wireOptions 绑定的参数。
func TestHubFlags(t *testing.T) {
	all := flagDefaults(func(fs *flag.FlagSet) { new(singleClusterOptions).bindFlags(fs) })
	wire := flagDefaults(func(fs *flag.FlagSet) { new(wireOptions).bindFlags(fs) })
	own := maps.Clone(all)
	for name, def := range wire {
		if got, ok := all[name]; !ok || got != def {
			t.Errorf("接线的参数 --%s 没有经 singleClusterOptions 绑定（或默认值不同）", name)
		}
		delete(own, name)
	}
	want := map[string]string{
		"hub-cluster-name":    clusterv1alpha1.HubClusterName,
		"platform-namespace":  "matr-platform",
		"agent-namespace":     "matr-system",
		"hub-impersonator":    "matr-hub-impersonator-console",
		"member-impersonator": "matr-impersonator-console",
	}
	if !maps.Equal(own, want) {
		t.Fatalf("单集群参数 = %v，期望 %v", own, want)
	}
}

// flagDefaults 返回 bind 绑定的参数名与默认值。
func flagDefaults(bind func(*flag.FlagSet)) map[string]string {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	bind(fs)
	out := map[string]string{}
	fs.VisitAll(func(f *flag.Flag) { out[f.Name] = f.DefValue })
	return out
}
