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
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// 主机上的路径与名字（实现规格 supplychain §12.1）。
const (
	// ServiceName 是 systemd 服务名，也是运行 zot 的系统用户与组。
	ServiceName = "matr-registry"
	// UnitName 是 unit 文件名。
	UnitName = ServiceName + ".service"
	// SystemUser 与 SystemGroup 是运行 zot 的系统账号（无家目录、不能登录）。
	SystemUser  = ServiceName
	SystemGroup = ServiceName

	// DefaultBinaryPath 是 zot 的安装位置。
	DefaultBinaryPath = "/usr/local/bin/zot"
	// DefaultConfigDir 放 config.json、htpasswd、TLS 文件与用户口令。
	DefaultConfigDir = "/etc/matrspace/registry"
	// DefaultDataDir 是 zot 的存储根目录。
	DefaultDataDir = "/var/lib/matrspace/registry"
	// DefaultUnitPath 是 unit 文件的位置。
	DefaultUnitPath = "/etc/systemd/system/" + UnitName

	// DefaultPort 是仓库端口，首装时固定（决定 K-99：地址 <hub 地址>:5000）。
	DefaultPort = 5000
	// DefaultListenAddress 是监听地址：所有 IPv4 地址。
	DefaultListenAddress = "0.0.0.0"
	// DefaultPrefix 是平台制品在仓库里的路径前缀（实现规格 supplychain §4.1）。
	DefaultPrefix = "matrspace"
	// Realm 是 basic 认证的 realm。
	Realm = "matrspace"

	// ImportUser 可以读、建、改 <前缀>/**（安装与导入离线包时 mirror push 用）。
	ImportUser = "matr-import"
	// ReaderUser 只读 <前缀>/**（主机 agent、扩展的拉取凭据）。
	ReaderUser = "matr-reader"
)

// ConfigDir 里的文件名。
const (
	ConfigFile   = "config.json"
	HtpasswdFile = "htpasswd"
	TLSCertFile  = "tls.crt"
	TLSKeyFile   = "tls.key"
	CAFile       = "ca.crt"
	// UsersDir 是 ConfigDir 下放用户口令的子目录：users/<用户>.password，只有 root 可读。
	UsersDir = "users"
)

// zot 配置里的默认值（实现规格 supplychain §12.2）。
const (
	// distSpecVersion 是 zot v2.1.24 支持的 distribution-spec 版本；写别的值 zot 只告警并改用自己的。
	distSpecVersion       = "1.1.1"
	defaultGCDelay        = time.Hour
	defaultGCInterval     = 24 * time.Hour
	defaultRetentionDelay = 24 * time.Hour
	defaultLogLevel       = "info"

	// compatDockerSchema2 是 zot 接受 docker schema 2 manifest 与 manifest list 的开关（zot v2.1.24 pkg/compat 的
	// DockerManifestV2SchemaV2，examples/config-docker-compat.json；决定 K-108）。版本里的上游镜像保留上游的 manifest
	// 与 digest（决定 K-100），registry.k8s.io 的 coredns、etcd 等镜像的平台 manifest 就是 docker schema 2；不写这一项
	// zot 对 application/vnd.docker.distribution.manifest.v2+json 的 PUT 回 415，install.sh 的 mirror push 推不进版本。
	// zot 带着它时按原样存放这两种媒体类型，不转换、digest 不变；之后用 zot sync 同步的实例（决定 K-99）也要它，
	// 否则 sync 拒收 docker 的媒体类型。它只放宽能存的媒体类型，不影响认证与访问控制。
	compatDockerSchema2 = "docker2s2"
)

// PasswordFile 返回某个仓库用户的口令文件路径。
func PasswordFile(configDir, user string) string {
	return path.Join(configDir, UsersDir, user+".password")
}

// ZotConfig 是渲染 zot 配置的输入；零值字段取默认值。
type ZotConfig struct {
	// ListenAddress 是监听的 IP 地址，默认 0.0.0.0。
	ListenAddress string
	// Port 是监听端口，默认 5000。
	Port int
	// ConfigDir 是 htpasswd 与 TLS 文件所在的目录，默认 /etc/matrspace/registry。
	ConfigDir string
	// DataDir 是存储根目录，默认 /var/lib/matrspace/registry。
	DataDir string
	// Prefix 是平台制品的路径前缀，默认 matrspace。两个用户的权限都只在 <前缀>/** 上。
	Prefix string
	// GCDelay、GCInterval 是 zot 回收无引用 blob 的延迟与周期，默认 1h、24h。集成测试缩短它们来观察回收。
	GCDelay, GCInterval time.Duration
	// RetentionDelay 是保留策略对未打标签清单与 referrer 的延迟，默认 24h。
	RetentionDelay time.Duration
	// LogLevel 是 zot 的日志级别：debug、info、warn、error，默认 info。
	LogLevel string
}

func (c ZotConfig) withDefaults() ZotConfig {
	if c.ListenAddress == "" {
		c.ListenAddress = DefaultListenAddress
	}
	if c.Port == 0 {
		c.Port = DefaultPort
	}
	if c.ConfigDir == "" {
		c.ConfigDir = DefaultConfigDir
	}
	if c.DataDir == "" {
		c.DataDir = DefaultDataDir
	}
	if c.Prefix == "" {
		c.Prefix = DefaultPrefix
	}
	if c.GCDelay == 0 {
		c.GCDelay = defaultGCDelay
	}
	if c.GCInterval == 0 {
		c.GCInterval = defaultGCInterval
	}
	if c.RetentionDelay == 0 {
		c.RetentionDelay = defaultRetentionDelay
	}
	if c.LogLevel == "" {
		c.LogLevel = defaultLogLevel
	}
	return c
}

// prefixComponentRE 是仓库路径的一段（distribution-spec 的仓库名语法）。
var prefixComponentRE = regexp.MustCompile(`^[a-z0-9]+(?:(?:[._]|__|[-]+)[a-z0-9]+)*$`)

func (c ZotConfig) validate() error {
	var errs []error
	addr, err := netip.ParseAddr(c.ListenAddress)
	if err != nil || addr.Zone() != "" {
		errs = append(errs, fmt.Errorf("listen address %q is not an IP address", c.ListenAddress))
	}
	if c.Port < 1 || c.Port > 65535 {
		errs = append(errs, fmt.Errorf("port %d out of range", c.Port))
	}
	dirsOK := true
	for name, dir := range map[string]string{"config directory": c.ConfigDir, "data directory": c.DataDir} {
		if err := checkAbsDir(dir); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
			dirsOK = false
		}
	}
	// 存储目录归 matr-registry 所有。配置目录若在它之下，zot 的账号就能把配置目录换成指向别处的符号链接，下一次
	// 以 root 运行的安装会替它改写那里的属主并写进私钥与口令；反过来，存储目录在配置目录之下时，root 才能改的
	// 配置目录里就有了 zot 能写的子树。两者必须互不包含。
	if dirsOK && pathsOverlap(c.ConfigDir, c.DataDir) {
		errs = append(errs, fmt.Errorf("config directory %s and data directory %s must not be the same or nested in each other",
			c.ConfigDir, c.DataDir))
	}
	for comp := range strings.SplitSeq(c.Prefix, "/") {
		if !prefixComponentRE.MatchString(comp) {
			errs = append(errs, fmt.Errorf("prefix %q: invalid path component %q", c.Prefix, comp))
			break
		}
	}
	for name, d := range map[string]time.Duration{"gc delay": c.GCDelay, "gc interval": c.GCInterval, "retention delay": c.RetentionDelay} {
		if d <= 0 {
			errs = append(errs, fmt.Errorf("%s %s must be positive", name, d))
		}
	}
	switch c.LogLevel {
	case "debug", "info", "warn", "error":
	default:
		errs = append(errs, fmt.Errorf("log level %q is not one of debug, info, warn, error", c.LogLevel))
	}
	return errors.Join(errs...)
}

// checkAbsDir 要求路径是绝对的、已规整的，且不是根目录。
func checkAbsDir(dir string) error {
	if !path.IsAbs(dir) || path.Clean(dir) != dir || dir == "/" {
		return fmt.Errorf("%q must be a clean absolute path other than /", dir)
	}
	return nil
}

// pathsOverlap 判断两个已规整的绝对路径是否相同，或一个在另一个之下。
func pathsOverlap(a, b string) bool { return pathWithin(a, b) || pathWithin(b, a) }

// pathWithin 判断已规整的绝对路径 p 是否就是 dir 或在 dir 之下（按路径段比较，/srv/reg2 不在 /srv/reg 之下）。
func pathWithin(p, dir string) bool {
	return dir == "/" || p == dir || strings.HasPrefix(p, dir+"/")
}

// zot 配置的 JSON 形状：只有用到的字段，按实现规格 supplychain §12.2 的顺序。
type (
	zotFile struct {
		DistSpecVersion string     `json:"distSpecVersion"`
		Storage         zotStorage `json:"storage"`
		HTTP            zotHTTP    `json:"http"`
		Log             zotLog     `json:"log"`
	}
	zotStorage struct {
		RootDirectory string       `json:"rootDirectory"`
		Dedupe        bool         `json:"dedupe"`
		GC            bool         `json:"gc"`
		GCDelay       string       `json:"gcDelay"`
		GCInterval    string       `json:"gcInterval"`
		Retention     zotRetention `json:"retention"`
	}
	zotRetention struct {
		DryRun   bool                 `json:"dryRun"`
		Delay    string               `json:"delay"`
		Policies []zotRetentionPolicy `json:"policies"`
	}
	zotRetentionPolicy struct {
		Repositories    []string `json:"repositories"`
		DeleteReferrers bool     `json:"deleteReferrers"`
		// DeleteUntagged 在 zot 里是 *bool，缺省为“删”；这里总是显式写 false。
		DeleteUntagged bool `json:"deleteUntagged"`
	}
	zotHTTP struct {
		Address       string           `json:"address"`
		Port          string           `json:"port"`
		Realm         string           `json:"realm"`
		TLS           zotTLS           `json:"tls"`
		Auth          zotAuth          `json:"auth"`
		AccessControl zotAccessControl `json:"accessControl"`
		// Compat 总是 ["docker2s2"]（compatDockerSchema2 的说明）；不带 omitempty，渲染结果里一定有这一项。
		Compat []string `json:"compat"`
	}
	zotTLS struct {
		Cert string `json:"cert"`
		Key  string `json:"key"`
	}
	zotAuth struct {
		HTPasswd zotHTPasswd `json:"htpasswd"`
	}
	zotHTPasswd struct {
		Path string `json:"path"`
	}
	zotAccessControl struct {
		Repositories map[string]zotPolicyGroup `json:"repositories"`
		AdminPolicy  zotPolicy                 `json:"adminPolicy"`
	}
	zotPolicyGroup struct {
		Policies      []zotPolicy `json:"policies"`
		DefaultPolicy []string    `json:"defaultPolicy"`
	}
	zotPolicy struct {
		Users   []string `json:"users"`
		Actions []string `json:"actions"`
	}
	zotLog struct {
		Level string `json:"level"`
	}
)

// RenderZotConfig 渲染 zot 的 config.json（实现规格 supplychain §12.2）：
//   - TLS 与 htpasswd 认证；没有 bearer 模式（旧的 bearer 会绕过 accessControl，调研 12 第 22 条）；
//   - matr-import 在 <前缀>/** 上 read、create、update，matr-reader 只 read；任何路径都没有 delete，也没有
//     管理员；其他路径一律拒绝（defaultPolicy 为空，匿名不可读）；
//   - 回收开启，但保留策略对所有路径都不删未打标签的清单与 referrer，标签不设保留规则（不删标签）；
//   - http.compat 为 ["docker2s2"]：上游镜像的 docker schema 2 manifest 与 manifest list 原样存放（决定 K-100、K-108）。
//
// 输出是确定的：同样的输入得到同样的字节，安装时据此判断配置有没有变、要不要重启。
func RenderZotConfig(c ZotConfig) ([]byte, error) {
	c = c.withDefaults()
	if err := c.validate(); err != nil {
		return nil, fmt.Errorf("zot config: %w", err)
	}
	platform := c.Prefix + "/**"
	keep := []zotRetentionPolicy{
		{Repositories: []string{platform}, DeleteReferrers: false, DeleteUntagged: false},
		{Repositories: []string{"**"}, DeleteReferrers: false, DeleteUntagged: false},
	}
	f := zotFile{
		DistSpecVersion: distSpecVersion,
		Storage: zotStorage{
			RootDirectory: c.DataDir,
			Dedupe:        true,
			GC:            true,
			GCDelay:       formatDuration(c.GCDelay),
			GCInterval:    formatDuration(c.GCInterval),
			Retention:     zotRetention{DryRun: false, Delay: formatDuration(c.RetentionDelay), Policies: keep},
		},
		HTTP: zotHTTP{
			Address: c.ListenAddress,
			Port:    strconv.Itoa(c.Port),
			Realm:   Realm,
			TLS:     zotTLS{Cert: path.Join(c.ConfigDir, TLSCertFile), Key: path.Join(c.ConfigDir, TLSKeyFile)},
			Auth:    zotAuth{HTPasswd: zotHTPasswd{Path: path.Join(c.ConfigDir, HtpasswdFile)}},
			AccessControl: zotAccessControl{
				Repositories: map[string]zotPolicyGroup{
					platform: {
						Policies: []zotPolicy{
							{Users: []string{ImportUser}, Actions: []string{"read", "create", "update"}},
							{Users: []string{ReaderUser}, Actions: []string{"read"}},
						},
						DefaultPolicy: []string{},
					},
					"**": {Policies: []zotPolicy{}, DefaultPolicy: []string{}},
				},
				AdminPolicy: zotPolicy{Users: []string{}, Actions: []string{}},
			},
			Compat: []string{compatDockerSchema2},
		},
		Log: zotLog{Level: c.LogLevel},
	}
	out, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

// formatDuration 把时长写成 zot（mapstructure 的 StringToTimeDurationHook，即 time.ParseDuration）认得的最短
// 形式：整小时写 1h、24h，整分钟写 1m，其余用 time.Duration 的写法。
func formatDuration(d time.Duration) string {
	switch {
	case d%time.Hour == 0:
		return strconv.FormatInt(int64(d/time.Hour), 10) + "h"
	case d%time.Minute == 0:
		return strconv.FormatInt(int64(d/time.Minute), 10) + "m"
	case d%time.Second == 0:
		return strconv.FormatInt(int64(d/time.Second), 10) + "s"
	}
	return d.String()
}
