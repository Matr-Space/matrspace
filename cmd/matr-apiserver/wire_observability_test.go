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
	"net/http"
	"reflect"
	"testing"

	"matrspace.com/matrspace/internal/gateway"
)

// 可观测接线还是桩（计划 X0.1）：不缓存、不包过滤器、不起后台任务、不绑参数；单独挂上不填 Handlers 的
// 任何字段，与其余接线一起挂上之后 Handlers.Observability 与 h.metricsWrite 都为空，
// /ext/-/observability/ 回 501，/agent/v1/metrics/write 的回答不变。X2.5 接上之后改写本测试。
func TestObservabilityWiringIsInert(t *testing.T) {
	h := newTestHub()
	w := h.observabilityWiring()
	if w.name != "observability" {
		t.Fatalf("name = %q", w.name)
	}
	if len(w.cache) != 0 || w.wrap != nil || len(w.run) != 0 {
		t.Fatalf("桩不应缓存、包过滤器或起后台任务：cache=%d wrap=%v run=%d", len(w.cache), w.wrap != nil, len(w.run))
	}

	// 接线要从 alone 自己构造：mount 闭包写的是构造它的那个 hubDeps 的字段。
	alone := newTestHub()
	alone.wirings = []wiring{alone.observabilityWiring()}
	hs, err := alone.handlers(nil)
	if err != nil {
		t.Fatal(err)
	}
	v := reflect.ValueOf(hs)
	for i := range v.NumField() {
		if !v.Field(i).IsNil() {
			t.Errorf("单独挂上可观测接线后 Handlers.%s 不为空", v.Type().Field(i).Name)
		}
	}
	if alone.metricsWrite != nil {
		t.Error("单独挂上可观测接线后 metricsWrite 不为空")
	}

	hs, err = h.handlers(nil)
	if err != nil {
		t.Fatal(err)
	}
	if hs.Observability != nil || h.metricsWrite != nil {
		t.Fatalf("Handlers.Observability = %v，metricsWrite = %v，期望都为空", hs.Observability, h.metricsWrite)
	}
	assertStubRoutes(t, "observability", []stubRoute{
		{method: http.MethodGet, path: "/ext/-/observability/api/v1/query?query=up", mount: "/ext/-/observability/",
			handler: func(hs gateway.Handlers) http.Handler { return hs.Observability }},
		{method: http.MethodPost, path: "/agent/v1/metrics/write", mount: "/agent/v1/",
			handler: func(hs gateway.Handlers) http.Handler { return hs.Machine }},
	})

	if got := flagDefaults(h.opts.wire.observability.bindFlags); len(got) != 0 {
		t.Fatalf("桩不应绑定参数：%v", got)
	}
	if err := h.opts.wire.observability.validate(); err != nil {
		t.Fatal(err)
	}
}
