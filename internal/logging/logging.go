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

// Package logging 统一五个二进制与主机 provider 的日志：接口用 logr，实现用
// controller-runtime 的 zap（sigs.k8s.io/controller-runtime/pkg/log/zap）。
//
// 用法：
//
//	opts := logging.NewOptions()
//	opts.BindFlags(flag.CommandLine) // --zap-devel、--zap-log-level、--zap-encoder 等
//	flag.Parse()
//	log := logging.Setup(opts)
//
// Setup 同时设置 controller-runtime 与 klog 的全局 logger，client-go 的日志因此也走同一个输出。
//
// TODO(总体设计 4.1“审计”)：审计流不是日志，另有结构化输出（本地文件、标准输出、OTLP、
// webhook），不经本包。
package logging

import (
	"github.com/go-logr/logr"
	"k8s.io/klog/v2"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
)

// Options 是日志选项，即 controller-runtime 的 zap.Options；BindFlags 注册 --zap-* 参数。
type Options = zap.Options

// NewOptions 返回默认的日志选项：生产模式（JSON 编码、info 级别）。开发时用 --zap-devel。
func NewOptions() *Options {
	return &Options{Development: false}
}

// New 按选项构造一个 logger，不改全局状态。
func New(opts *Options) logr.Logger {
	if opts == nil {
		opts = NewOptions()
	}
	return zap.New(zap.UseFlagOptions(opts))
}

// Setup 按选项构造 logger，设为 controller-runtime 与 klog 的全局 logger，并返回它。
func Setup(opts *Options) logr.Logger {
	l := New(opts)
	ctrl.SetLogger(l)
	klog.SetLogger(l)
	return l
}
