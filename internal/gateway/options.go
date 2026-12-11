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

package gateway

import (
	"errors"
	"flag"
	"time"

	"matrspace.com/matrspace/internal/gateway/console"
)

const (
	// DefaultBindAddress 是业务端口的默认监听地址（与 charts/ 的约定一致）。
	DefaultBindAddress = ":8443"

	defaultShutdownTimeout = 30 * time.Second
)

// Options 是网关业务端口的配置。
//
// 参数按子系统分组，每组一个嵌入的结构体、一个 options_*.go 文件（TLS、Origin、长连接……）；字段经
// 提升直接可用，例如 o.TLSCertFile。各子系统只改自己那组的文件，加一组时在这里嵌入并加进 groups
// （v0.3.0 计划 K55–K58 的接缝）。
type Options struct {
	// BindAddress 是业务端口的监听地址，默认 :8443。
	BindAddress string
	// ConsoleAssetsDir 是控制台构建产物的目录（internal/gateway/console）；为空时不提供控制台。
	ConsoleAssetsDir string
	// ShutdownTimeout 是收到退出信号后等待进行中请求结束的上限。
	ShutdownTimeout time.Duration

	TLSOptions
	OriginOptions
	LongConnOptions
	AssertionOptions
}

// optionGroup 是 Options 里的一组参数。
type optionGroup interface {
	// setDefaults 写入这组参数的默认值；在 BindFlags 之前调用（flag 以当前值作默认值）。
	setDefaults()
	bindFlags(fs *flag.FlagSet)
	validate() error
}

// groups 按校验顺序列出各组参数：先校验的组的错误先报。
func (o *Options) groups() []optionGroup {
	return []optionGroup{&o.TLSOptions, &o.OriginOptions, &o.LongConnOptions, &o.AssertionOptions}
}

// DefaultOptions 返回默认配置。
func DefaultOptions() Options {
	o := Options{
		BindAddress:      DefaultBindAddress,
		ConsoleAssetsDir: console.DefaultAssetsDir,
		ShutdownTimeout:  defaultShutdownTimeout,
	}
	for _, g := range o.groups() {
		g.setDefaults()
	}
	return o
}

// BindFlags 把配置绑定到命令行参数。
func (o *Options) BindFlags(fs *flag.FlagSet) {
	fs.StringVar(&o.BindAddress, "bind-address", o.BindAddress, "业务端口的监听地址")
	for _, g := range o.groups() {
		g.bindFlags(fs)
	}
	fs.StringVar(&o.ConsoleAssetsDir, "console-assets-dir", o.ConsoleAssetsDir, "控制台构建产物的目录；为空时不提供控制台")
	fs.DurationVar(&o.ShutdownTimeout, "shutdown-timeout", o.ShutdownTimeout, "退出时等待进行中请求结束的上限")
}

// Validate 检查配置：没有证书且没有显式的 --insecure-serve-plaintext 时拒绝启动。
func (o Options) Validate() error {
	if o.BindAddress == "" {
		return errors.New("--bind-address is required")
	}
	for _, g := range o.groups() {
		if err := g.validate(); err != nil {
			return err
		}
	}
	return nil
}
