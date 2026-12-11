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

package controllers

import (
	"errors"
	"slices"
	"strings"
	"testing"

	ctrl "sigs.k8s.io/controller-runtime"
)

func TestRegistryRejectsBadRegistrations(t *testing.T) {
	noop := func(ctrl.Manager, Options) error { return nil }
	cases := []struct {
		name  string
		setup func(r registry)
	}{
		{name: "名字为空", setup: func(r registry) { r.register("", noop) }},
		{name: "SetupFunc 为 nil", setup: func(r registry) { r.register("a", nil) }},
		{name: "名字重复", setup: func(r registry) { r.register("a", noop); r.register("a", noop) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatal("应 panic")
				}
			}()
			tc.setup(registry{})
		})
	}
}

// setup 按名字顺序调用，与登记顺序无关；参数原样传给每个 SetupFunc；第一个错误带上控制器名返回，
// 后面的不再调用。
func TestRegistrySetupOrderAndErrors(t *testing.T) {
	var calls []string
	r := registry{}
	boom := errors.New("boom")
	for _, name := range []string{"tenant-project", "cluster", "iam-user", "crd-lifecycle"} {
		r.register(name, func(_ ctrl.Manager, opts Options) error {
			calls = append(calls, name+"@"+opts.AgentNamespace)
			if name == "iam-user" {
				return boom
			}
			return nil
		})
	}
	if got, want := r.names(), []string{"cluster", "crd-lifecycle", "iam-user", "tenant-project"}; !slices.Equal(got, want) {
		t.Fatalf("names() = %v，期望 %v", got, want)
	}

	err := r.setup(nil, Options{AgentNamespace: "ns"})
	if !errors.Is(err, boom) || !strings.Contains(err.Error(), "setup controller iam-user") {
		t.Fatalf("setup() = %v，期望带控制器名的 boom", err)
	}
	if want := []string{"cluster@ns", "crd-lifecycle@ns", "iam-user@ns"}; !slices.Equal(calls, want) {
		t.Fatalf("调用顺序 = %v，期望 %v", calls, want)
	}
}

// 登记表为空（进程入口没有引入 internal/controllers/all）时 setup 报错，而不是让 Manager 空跑。
func TestRegistrySetupRefusesEmptyRegistry(t *testing.T) {
	if err := (registry{}).setup(nil, Options{}); err == nil || !strings.Contains(err.Error(), "internal/controllers/all") {
		t.Fatalf("setup() = %v，期望提示引入 internal/controllers/all", err)
	}
}
