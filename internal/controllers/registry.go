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
	"fmt"
	"slices"

	ctrl "sigs.k8s.io/controller-runtime"
)

// SetupFunc 把一个控制器（或一个随 Manager 运行的任务）注册到 Manager。
type SetupFunc func(mgr ctrl.Manager, opts Options) error

// registry 是控制器的登记表：名字到 SetupFunc。
//
// 各控制器包在自己的 setup.go 里、于 init() 中登记，本包不引用任何控制器包：加一个控制器只改它自己的
// 包，不改 manager.go（v0.3.0 计划 K57）。控制器包由 internal/controllers/all 统一引入。
type registry map[string]SetupFunc

// controllerRegistry 是进程里唯一的登记表；只在 init() 里写，之后只读，所以不加锁。
var controllerRegistry = registry{}

// Register 登记一个控制器，只在 init() 里调用。名字出现在日志与错误里，必须唯一；名字为空、
// setup 为 nil 或名字重复都是编程错误，直接 panic。
func Register(name string, setup SetupFunc) {
	controllerRegistry.register(name, setup)
}

// Registered 返回已登记的控制器名，按名字排序。
func Registered() []string {
	return controllerRegistry.names()
}

func (r registry) register(name string, setup SetupFunc) {
	switch {
	case name == "":
		panic("controllers: Register with an empty name")
	case setup == nil:
		panic(fmt.Sprintf("controllers: Register %q with a nil SetupFunc", name))
	}
	if _, dup := r[name]; dup {
		panic(fmt.Sprintf("controllers: %q is registered twice", name))
	}
	r[name] = setup
}

func (r registry) names() []string {
	names := make([]string, 0, len(r))
	for n := range r {
		names = append(names, n)
	}
	slices.Sort(names)
	return names
}

// setup 按名字顺序逐个调用 SetupFunc，遇到第一个错误就返回。顺序与 init() 的执行顺序无关，
// 日志与错误因此可复现。
func (r registry) setup(mgr ctrl.Manager, opts Options) error {
	for _, name := range r.names() {
		if err := r[name](mgr, opts); err != nil {
			return fmt.Errorf("setup controller %s: %w", name, err)
		}
	}
	return nil
}
