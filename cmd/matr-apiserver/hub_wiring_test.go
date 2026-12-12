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
	"errors"
	"flag"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/go-logr/logr"

	clusterv1alpha1 "matrspace.com/matrspace/api/cluster/v1alpha1"
	"matrspace.com/matrspace/internal/gateway"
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

// 参数钩子的调用点：singleClusterOptions.bindFlags 要经 wireOptions 绑定各块的参数，newHubDeps 要在建任何
// 客户端之前调用各块的 validate，并保留每块的错误。真实的两块暂时没有参数、validate 恒为 nil，删掉调用
// 点也看不出来，所以换成两个假的钩子：各绑一个参数、各返回一个固定的错误。
func TestWireHooksAreCalled(t *testing.T) {
	errA, errB := errors.New("fake wire a: bad flag"), errors.New("fake wire b: bad flag")
	a := &fakeWireHook{flag: "fake-wire-a", err: errA}
	b := &fakeWireHook{flag: "fake-wire-b", err: errB}
	var listed []*wireOptions
	swapWireHooks(t, func(o *wireOptions) []wireFlagHook {
		listed = append(listed, o)
		return []wireFlagHook{a, b}
	})

	var sc singleClusterOptions
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	sc.bindFlags(fs)
	for _, name := range []string{a.flag, b.flag} {
		if fs.Lookup(name) == nil {
			t.Errorf("singleClusterOptions.bindFlags 没有绑定接线的参数 --%s", name)
		}
	}
	// 钩子取的是 sc 自己的 wire 字段：参数解析进去的值要随 singleClusterOptions 原样到 hubDeps.opts。
	if len(listed) != 1 || listed[0] != &sc.wire {
		t.Errorf("bindFlags 取钩子用的是 %v，期望只取一次、用 singleClusterOptions.wire（%p）", listed, &sc.wire)
	}
	if err := fs.Parse([]string{"--fake-wire-a=on"}); err != nil {
		t.Fatal(err)
	}
	if a.value != "on" || b.value != "off" {
		t.Errorf("解析之后 --%s = %q、--%s = %q，期望 on、off", a.flag, a.value, b.flag, b.value)
	}

	// cfg 为空：validate 没有先调用的话，newHubDeps 会在建客户端时报别的错。
	_, err := newHubDeps(nil, testGatewayOptions(), testSingleCluster, logr.Discard())
	if err == nil || !strings.HasPrefix(err.Error(), "invalid flags: ") {
		t.Fatalf("newHubDeps = %v，期望在建客户端之前以 invalid flags 报错", err)
	}
	if !errors.Is(err, errA) || !errors.Is(err, errB) {
		t.Fatalf("newHubDeps 的错误 %q 应同时保留两块接线的错误", err)
	}
}

// 零值与命令行默认值都要通过 validate（约定见 wireOptions）。零值另由 hub_test.go 的测试核对“表示关闭”：
// testSingleCluster 与 newTestHub 的 wire 是零值，TestHubCachesTheSameObjects 与
// TestHubWiresTheSameHandlers 用它核对缓存、后台任务与处理器都与 v0.3.0-alpha.1 相同。
func TestWireOptionsZeroAndDefaults(t *testing.T) {
	var zero wireOptions
	if err := zero.validate(); err != nil {
		t.Errorf("零值的 validate = %v，期望 nil", err)
	}
	if !reflect.DeepEqual(testSingleCluster.wire, zero) || !reflect.DeepEqual(newTestHub().opts.wire, zero) {
		t.Error("testSingleCluster 与 newTestHub 的 wire 应是零值")
	}
	def := defaultWireOptions()
	if err := def.validate(); err != nil {
		t.Errorf("命令行默认值的 validate = %v，期望 nil：不带参数启动的网关起不来", err)
	}
}

// defaultWireOptions 返回各块参数的命令行默认值：绑定到一个用完即弃的 FlagSet，不解析任何参数。各块的
// 测试要按默认值（而不是零值）构造参数时用它。
func defaultWireOptions() wireOptions {
	var o wireOptions
	o.bindFlags(flag.NewFlagSet("defaults", flag.ContinueOnError))
	return o
}

// swapWireHooks 在本测试内把 wireHookList 换成 list，结束时换回。改的是包级变量，用它的测试不能并行。
func swapWireHooks(t *testing.T, list func(*wireOptions) []wireFlagHook) {
	t.Helper()
	orig := wireHookList
	wireHookList = list
	t.Cleanup(func() { wireHookList = orig })
}

// fakeWireHook 绑定一个字符串参数（默认 off），validate 返回 err。
type fakeWireHook struct {
	flag  string
	err   error
	value string
}

func (f *fakeWireHook) bindFlags(fs *flag.FlagSet) {
	fs.StringVar(&f.value, f.flag, "off", "测试用的接线参数")
}

func (f *fakeWireHook) validate() error { return f.err }

// stubRoute 是经某个挂载点处理的一条请求：mount 是路由表里的挂载点，handler 取出 Handlers 里处理它的字段。
type stubRoute struct {
	method, path, mount string
	handler             func(gateway.Handlers) http.Handler
}

// assertStubRoutes 核对接线桩 stub 不占路由：全部接线挂上之后与去掉 stub 之后，同一请求的状态码相同；
// 处理它的字段还为空时（P2.1 接上机器端点之前），另外核对它回那个挂载点的 501。P2.1 接上之后只剩前一项：
// 那时机器端点怎么回答是 P2.1 的事，本测试只管桩没有改变它。
func assertStubRoutes(t *testing.T, stub string, routes []stubRoute) {
	t.Helper()
	serve := func(drop string) (gateway.Handlers, []*httptest.ResponseRecorder) {
		h := newTestHub()
		if drop != "" {
			n := len(h.wirings)
			h.wirings = slices.DeleteFunc(h.wirings, func(w wiring) bool { return w.name == drop })
			if len(h.wirings) != n-1 {
				t.Fatalf("接线 %q 应恰有一块", drop)
			}
		}
		hs, err := h.handlers(nil)
		if err != nil {
			t.Fatal(err)
		}
		router := gateway.NewRouter(hs)
		var recs []*httptest.ResponseRecorder
		for _, r := range routes {
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(r.method, r.path, nil))
			recs = append(recs, rec)
		}
		return hs, recs
	}
	hs, with := serve("")
	_, without := serve(stub)
	for i, r := range routes {
		got := with[i]
		if want := without[i]; got.Code != want.Code {
			t.Errorf("%s %s：挂上 %s 接线 = %d，去掉它 = %d，桩不应改变路由", r.method, r.path, stub, got.Code, want.Code)
		}
		if r.handler(hs) != nil {
			continue
		}
		if got.Code != http.StatusNotImplemented || !strings.Contains(got.Body.String(), "not implemented: "+r.mount+" ") {
			t.Errorf("%s %s = %d：%s，期望挂载点 %s 的 501", r.method, r.path, got.Code, got.Body.String(), r.mount)
		}
	}
}
