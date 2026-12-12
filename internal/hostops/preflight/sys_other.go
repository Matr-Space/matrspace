//go:build !linux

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

package preflight

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"time"
)

// OSSystem 是 System 的本机实现。主机预检只在 Linux 上运行；这里的实现让包能在开发机上编译与测试，
// 每个调用都返回 errors.ErrUnsupported。
type OSSystem struct{}

var _ System = OSSystem{}

// Statfs 实现 System。
func (OSSystem) Statfs(string) (Space, error) { return Space{}, errors.ErrUnsupported }

// OverlayProbe 实现 System。
func (OSSystem) OverlayProbe(context.Context, string) error { return errors.ErrUnsupported }

// FsyncProbe 实现 System。
func (OSSystem) FsyncProbe(context.Context, string, int, int) ([]time.Duration, error) {
	return nil, errors.ErrUnsupported
}

func osARPProbe(context.Context, string, netip.Addr, netip.Addr, int, time.Duration) (net.HardwareAddr, bool, error) {
	return nil, false, errors.ErrUnsupported
}
