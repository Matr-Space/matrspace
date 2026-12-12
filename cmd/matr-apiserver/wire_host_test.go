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
	"reflect"
	"testing"
)

// 主机面接线还是桩（计划 X0.1）：不缓存、不包过滤器、不起后台任务、不绑参数；单独挂上不填 Handlers 的
// 任何字段，与其余接线一起挂上之后 h.hostPlane 与 h.hostPools 都为空（/host/v1/ 随机器端点处理，
// 主机面不另占 Handlers 的字段）。X1-4b、X1-4c 接上之后改写本测试。
func TestHostWiringIsInert(t *testing.T) {
	h := newTestHub()
	w := h.hostWiring()
	if w.name != "host" {
		t.Fatalf("name = %q", w.name)
	}
	if len(w.cache) != 0 || w.wrap != nil || len(w.run) != 0 {
		t.Fatalf("桩不应缓存、包过滤器或起后台任务：cache=%d wrap=%v run=%d", len(w.cache), w.wrap != nil, len(w.run))
	}

	alone := &hubDeps{opts: h.opts, wirings: []wiring{w}}
	hs, err := alone.handlers(nil)
	if err != nil {
		t.Fatal(err)
	}
	v := reflect.ValueOf(hs)
	for i := range v.NumField() {
		if !v.Field(i).IsNil() {
			t.Errorf("单独挂上主机面接线后 Handlers.%s 不为空", v.Type().Field(i).Name)
		}
	}
	if alone.hostPlane != nil || alone.hostPools != nil {
		t.Error("单独挂上主机面接线后 hostPlane 或 hostPools 不为空")
	}

	if _, err := h.handlers(nil); err != nil {
		t.Fatal(err)
	}
	if h.hostPlane != nil || h.hostPools != nil {
		t.Fatalf("hostPlane = %v，hostPools = %v，期望都为空", h.hostPlane, h.hostPools)
	}

	if got := flagDefaults(h.opts.wire.host.bindFlags); len(got) != 0 {
		t.Fatalf("桩不应绑定参数：%v", got)
	}
	if err := h.opts.wire.host.validate(); err != nil {
		t.Fatal(err)
	}
}
