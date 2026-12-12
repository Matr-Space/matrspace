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

package registry

import (
	"errors"
	"fmt"
	"path"
	"strings"
)

// UnitOptions 是渲染 systemd unit 的输入；零值字段取默认值。
type UnitOptions struct {
	// BinaryPath 是 zot 的路径，默认 /usr/local/bin/zot。
	BinaryPath string
	// ConfigDir 是配置目录，默认 /etc/matrspace/registry；ExecStart 读其中的 config.json。
	ConfigDir string
	// DataDir 是存储根目录，默认 /var/lib/matrspace/registry；unit 只放开它的写权限。
	DataDir string
}

// RenderUnit 渲染 matr-registry.service（实现规格 supplychain §12.1）。
//
// 加固项的理由：zot 只需要读配置目录、写存储目录，所以 ProtectSystem=strict 把整个文件系统设为只读，只用
// ReadWritePaths 放开存储目录；以专用的系统账号运行，NoNewPrivileges 防止经 setuid 提权；Restart=always 让
// 仓库在崩溃或主机重启后自己回来（主机 agent 与扩展的拉取都依赖它）。LimitNOFILE 按大批并发推送设得较高。
func RenderUnit(o UnitOptions) ([]byte, error) {
	if o.BinaryPath == "" {
		o.BinaryPath = DefaultBinaryPath
	}
	if o.ConfigDir == "" {
		o.ConfigDir = DefaultConfigDir
	}
	if o.DataDir == "" {
		o.DataDir = DefaultDataDir
	}
	var errs []error
	for name, p := range map[string]string{"binary": o.BinaryPath, "config directory": o.ConfigDir, "data directory": o.DataDir} {
		if err := checkAbsDir(p); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
		} else if strings.ContainsAny(p, " \t\n\"'\\$%;") {
			// systemd 会对这些字符做引号、转义或替换处理；路径里不该有它们，有就拒绝而不是去转义。
			errs = append(errs, fmt.Errorf("%s %q contains characters that systemd would interpret", name, p))
		}
	}
	if err := errors.Join(errs...); err != nil {
		return nil, fmt.Errorf("systemd unit: %w", err)
	}
	unit := `# 由 MatrSpace 生成（hostops/registry），重新安装时会被覆盖。
[Unit]
Description=MatrSpace built-in registry (zot)
After=network-online.target
Wants=network-online.target

[Service]
User=` + SystemUser + `
Group=` + SystemGroup + `
ExecStart=` + o.BinaryPath + ` serve ` + path.Join(o.ConfigDir, ConfigFile) + `
Restart=always
RestartSec=5
LimitNOFILE=1048576
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
ReadWritePaths=` + o.DataDir + `

[Install]
WantedBy=multi-user.target
`
	return []byte(unit), nil
}
