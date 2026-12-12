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

package kubeadm

import (
	"bytes"
	"compress/gzip"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"sigs.k8s.io/yaml"
)

// maxFileBytes 是单个文件解码（含解压）后的上限，挡住压缩炸弹。kubeadm 配置与证书都远小于它。
const maxFileBytes = 1 << 20

// allowedFileKeys 是 write_files 条目里接受的键（RFC 0004 §5.6 第 3 条；lc §9.6）。defer 接受但不起作用：
// 文件总在 kubeadm 之前写好（CABPK v1.15 的模板在 Defer 为真时输出 defer: true）。
var allowedFileKeys = []string{"path", "owner", "permissions", "content", "encoding", "append", "defer"}

// maxPermissions 是文件权限的上限：CABPK 自己的文件只用 0640（配置、证书、占位文件）与 0600（私钥）。
// 不许执行位、组写与其他人的任何权限。
const maxPermissions fs.FileMode = 0o640

// writeFile 是 write_files 里的一条，解码之后。
type writeFile struct {
	path    string
	mode    fs.FileMode
	content []byte
}

// ParseCloudConfig 按 RFC 0004 §5.6 的解析契约检查一份 CABPK 引导数据，按约束表检查其中的 kubeadm 配置，
// 做确定性补全，返回要执行的 Plan。value 与 format 是引导数据 Secret 的 value 与 format 两个键。
//
// 被拒绝时返回 *RejectError，Rule 说明依据哪一条；错误里只有路径、字段名与非机密的值。
func ParseCloudConfig(value []byte, format string, opts AdapterOptions) (*Plan, error) {
	if err := opts.validate(); err != nil {
		return nil, err
	}
	// 第 1 条：只认 cloud-config。CABPK 的 format 为空时就是 cloud-config，但它写 Secret 时总会填上
	// （storeBootstrapData），所以这里不接受空值。
	if format != FormatCloudConfig {
		return nil, reject(RuleFormat, "format", "%q is not supported; only %s is", format, FormatCloudConfig)
	}
	if len(value) > MaxBootstrapDataBytes {
		return nil, reject(RuleInput, "", "bootstrap data is %d bytes, over the %d byte limit", len(value), MaxBootstrapDataBytes)
	}

	// 第 5 条最后一句（第 7 条）：头部的 “## template: jinja” 与 “#cloud-config” 是 YAML 注释，不渲染模板。
	var top map[string]json.RawMessage
	if err := yaml.UnmarshalStrict(value, &top); err != nil {
		return nil, reject(RuleInput, "", "not a cloud-config YAML mapping: %s", yamlError(err))
	}

	// 第 2 条：顶层只接受 write_files 与 runcmd。bootcmd 只在 allowCustomCommands 时接受，v0.3.0 不支持
	// （opts.validate 已拒绝），所以出现即拒绝。
	for _, k := range slices.Sorted(maps.Keys(top)) {
		if k != "write_files" && k != "runcmd" {
			return nil, reject(RuleTopLevelKey, k, "top-level key is not allowed (only write_files and runcmd are)")
		}
	}
	for _, k := range []string{"write_files", "runcmd"} {
		if _, ok := top[k]; !ok {
			return nil, reject(RuleTopLevelKey, k, "required top-level key is missing")
		}
	}

	files, err := parseWriteFiles(top["write_files"])
	if err != nil {
		return nil, err
	}
	cmdMode, verbosity, err := parseRunCmd(top["runcmd"])
	if err != nil {
		return nil, err
	}

	plan, err := buildPlan(files, cmdMode, verbosity, opts)
	if err != nil {
		return nil, err
	}
	return plan, nil
}

// parseWriteFiles 按第 3 条解析并校验 write_files。
func parseWriteFiles(raw json.RawMessage) ([]writeFile, error) {
	var entries []json.RawMessage
	if err := json.Unmarshal(raw, &entries); err != nil || entries == nil {
		return nil, reject(RuleWriteFiles, "write_files", "must be a non-empty list")
	}
	var out []writeFile
	seen := map[string]bool{}
	for i, e := range entries {
		field := fmt.Sprintf("write_files[%d]", i)
		var m map[string]json.RawMessage
		if err := json.Unmarshal(e, &m); err != nil || m == nil {
			return nil, reject(RuleWriteFiles, field, "entry is not a mapping")
		}
		for _, k := range slices.Sorted(maps.Keys(m)) {
			if !slices.Contains(allowedFileKeys, k) {
				return nil, reject(RuleWriteFiles, field+"."+k, "key is not allowed")
			}
		}
		p, err := stringField(m, "path", field)
		if err != nil {
			return nil, err
		}
		if err := checkFilePath(p, field); err != nil {
			return nil, err
		}
		field = fmt.Sprintf("write_files[%s]", p)
		if seen[p] {
			return nil, reject(RuleWriteFiles, field, "path is written twice")
		}
		seen[p] = true

		owner, err := stringField(m, "owner", field)
		if err != nil {
			return nil, err
		}
		if owner != "" && owner != "root" && owner != "root:root" {
			return nil, reject(RuleWriteFiles, field+".owner", "%q is not root:root", owner)
		}
		mode, err := parsePermissions(m, field)
		if err != nil {
			return nil, err
		}
		for _, k := range []string{"append", "defer"} {
			b, err := boolField(m, k, field)
			if err != nil {
				return nil, err
			}
			// 整文件写入：路径表里的文件都由 CABPK 整份给出，append 会把内容拼到主机上已有的东西后面。
			if k == "append" && b {
				return nil, reject(RuleWriteFiles, field+".append", "appending is not allowed; files are written whole")
			}
		}
		encoding, err := stringField(m, "encoding", field)
		if err != nil {
			return nil, err
		}
		content, err := stringField(m, "content", field)
		if err != nil {
			return nil, err
		}
		data, err := decodeContent(content, encoding, field)
		if err != nil {
			return nil, err
		}
		out = append(out, writeFile{path: p, mode: mode, content: data})
	}
	return out, nil
}

// checkFilePath 按 RFC 的精确路径表检查路径。禁止前缀单独报，说明为什么任何时候都不许写。
func checkFilePath(p, field string) error {
	if p == "" || !path.IsAbs(p) || path.Clean(p) != p {
		return reject(RuleWriteFiles, field+".path", "%q is not a clean absolute path", p)
	}
	for _, prefix := range forbiddenPrefixes {
		if strings.HasPrefix(p, prefix) {
			return reject(RuleWriteFiles, field+".path", "%q is under %s, which bootstrap data may never write", p, prefix)
		}
	}
	if p == InitConfigPath || p == JoinConfigPath || p == PlaceholderPath {
		return nil
	}
	if slices.ContainsFunc(pkiFiles, func(f pkiFile) bool { return f.path == p }) {
		return nil
	}
	if strings.HasPrefix(p, PKIDir+"/") {
		// 外置 etcd 的客户端证书（apiserver-etcd-client 等）与其他证书：1.0 不支持外置 etcd，其余证书由
		// kubeadm 自己签。
		return reject(RuleWriteFiles, field+".path", "%q is not one of the cluster CA files bootstrap data may carry", p)
	}
	return reject(RuleWriteFiles, field+".path", "%q is not in the allowed path table", p)
}

// parsePermissions 解析 permissions（八进制字符串，CABPK 写成 '0640'）。未给出时按 cloud-init 的默认 0644，
// 也就超出了上限。数字形式不接受：YAML 1.1 把不带引号的 0640 读成八进制数 416，写法有歧义。
func parsePermissions(m map[string]json.RawMessage, field string) (fs.FileMode, error) {
	raw, ok := m["permissions"]
	if !ok {
		return 0, reject(RuleWriteFiles, field+".permissions", "missing; the cloud-init default 0644 exceeds %#o", maxPermissions)
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return 0, reject(RuleWriteFiles, field+".permissions", "must be a quoted octal string such as '0640'")
	}
	if len(s) < 3 || len(s) > 4 {
		return 0, reject(RuleWriteFiles, field+".permissions", "%q is not an octal mode", s)
	}
	v, err := strconv.ParseUint(s, 8, 32)
	if err != nil {
		return 0, reject(RuleWriteFiles, field+".permissions", "%q is not an octal mode", s)
	}
	mode := fs.FileMode(v)
	if mode&^maxPermissions != 0 {
		return 0, reject(RuleWriteFiles, field+".permissions", "%s exceeds %#o", s, maxPermissions)
	}
	return mode, nil
}

// decodeContent 按 encoding 解码 content。接受 RFC/lc 列出的写法与 CABPK 的 bootstrapv1.Encoding 写出的
// gzip+base64；不接受裸 gzip（二进制无法作为 YAML 字符串传递）。
func decodeContent(content, encoding, field string) ([]byte, error) {
	var gz bool
	switch encoding {
	case "":
		if len(content) > maxFileBytes {
			return nil, reject(RuleWriteFiles, field+".content", "content exceeds %d bytes", maxFileBytes)
		}
		return []byte(content), nil
	case "b64", "base64":
	case "gz+b64", "gzip+base64":
		gz = true
	default:
		return nil, reject(RuleWriteFiles, field+".encoding", "%q is not one of \"\", b64, base64, gz+b64, gzip+base64", encoding)
	}
	data, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(content), ""))
	if err != nil {
		return nil, reject(RuleWriteFiles, field+".content", "invalid base64")
	}
	if !gz {
		if len(data) > maxFileBytes {
			return nil, reject(RuleWriteFiles, field+".content", "content exceeds %d bytes", maxFileBytes)
		}
		return data, nil
	}
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, reject(RuleWriteFiles, field+".content", "invalid gzip data")
	}
	out, err := io.ReadAll(io.LimitReader(zr, maxFileBytes+1))
	if err != nil {
		return nil, reject(RuleWriteFiles, field+".content", "invalid gzip data")
	}
	if len(out) > maxFileBytes {
		return nil, reject(RuleWriteFiles, field+".content", "decompressed content exceeds %d bytes", maxFileBytes)
	}
	return out, nil
}

// parseRunCmd 按第 4 条检查 runcmd：恰好一条，形如
//
//	kubeadm init --config /run/kubeadm/kubeadm.yaml [--v N] && echo success > /run/cluster-api/bootstrap-success.complete
//	kubeadm join --config /run/kubeadm/kubeadm-join-config.yaml [--v N] && echo success > /run/cluster-api/bootstrap-success.complete
//
// CABPK v1.15.0 的冗长级别写成 “--v N”（kubeadmconfig_controller.go），没有设时模板里留下两个空格；这里按
// 空格切分后逐词比对，两种写法（--v N 与 --v=N）都接受，别的任何差异都拒绝。命令从不执行（第 5 条），
// 检查它是为了确认没有夹带用户命令，并判定是 init 还是 join。读出的级别只记进 Plan，不用于调用 kubeadm
// （Run 固定 --v=2）。
func parseRunCmd(raw json.RawMessage) (Mode, int, error) {
	var cmds []json.RawMessage
	if err := json.Unmarshal(raw, &cmds); err != nil {
		return "", 0, reject(RuleRunCmd, "runcmd", "must be a list")
	}
	if len(cmds) != 1 {
		return "", 0, reject(RuleRunCmd, "runcmd", "has %d entries; exactly one kubeadm command is allowed", len(cmds))
	}
	var cmd string
	if err := json.Unmarshal(cmds[0], &cmd); err != nil {
		return "", 0, reject(RuleRunCmd, "runcmd[0]", "must be a string (argument lists are not accepted)")
	}
	for _, r := range cmd {
		if r != ' ' && (r < 0x21 || r > 0x7e) {
			return "", 0, reject(RuleRunCmd, "runcmd[0]", "contains a character other than printable ASCII and spaces")
		}
	}
	tokens := strings.Fields(cmd)
	sentinel := []string{"&&", "echo", "success", ">", SentinelPath}
	var mode Mode
	switch {
	case len(tokens) >= 4 && slices.Equal(tokens[:4], []string{"kubeadm", "init", "--config", InitConfigPath}):
		mode = ModeInit
	case len(tokens) >= 4 && slices.Equal(tokens[:4], []string{"kubeadm", "join", "--config", JoinConfigPath}):
		mode = ModeJoinWorker // 是否控制面由 JoinConfiguration 判定
	default:
		return "", 0, reject(RuleRunCmd, "runcmd[0]", "is not the fixed kubeadm init/join command")
	}
	rest := tokens[4:]
	verbosity := -1
	switch {
	case len(rest) >= 2 && rest[0] == "--v" && isVerbosity(rest[1]):
		verbosity, _ = strconv.Atoi(rest[1])
		rest = rest[2:]
	case len(rest) >= 1 && strings.HasPrefix(rest[0], "--v=") && isVerbosity(strings.TrimPrefix(rest[0], "--v=")):
		verbosity, _ = strconv.Atoi(strings.TrimPrefix(rest[0], "--v="))
		rest = rest[1:]
	}
	if !slices.Equal(rest, sentinel) {
		return "", 0, reject(RuleRunCmd, "runcmd[0]", "is not the fixed kubeadm init/join command")
	}
	return mode, verbosity, nil
}

func isVerbosity(s string) bool {
	if len(s) < 1 || len(s) > 2 {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// buildPlan 判定模式、核对文件集合、检查证书、补全 kubeadm 配置。
func buildPlan(files []writeFile, cmdMode Mode, verbosity int, opts AdapterOptions) (*Plan, error) {
	byPath := map[string]writeFile{}
	for _, f := range files {
		byPath[f.path] = f
	}
	configPath := InitConfigPath
	other := JoinConfigPath
	if cmdMode != ModeInit {
		configPath, other = JoinConfigPath, InitConfigPath
	}
	cfg, ok := byPath[configPath]
	if !ok {
		return nil, reject(RuleWriteFiles, configPath, "the kubeadm configuration named by runcmd is missing")
	}
	if _, ok := byPath[other]; ok {
		return nil, reject(RuleWriteFiles, other, "bootstrap data carries both init and join configurations")
	}
	if _, ok := byPath[PlaceholderPath]; !ok {
		return nil, reject(RuleWriteFiles, PlaceholderPath, "missing (CABPK always writes it)")
	}

	completed, mode, endpoint, err := completeConfig(cmdMode, cfg.content, opts)
	if err != nil {
		return nil, err
	}
	// 补全会加几行；原文贴着上限时，补全后的文件也不能超过它（Plan.Validate 按同一个上限核对）。
	if len(completed) > maxFileBytes {
		return nil, reject(RuleWriteFiles, configPath, "the completed kubeadm configuration exceeds %d bytes", maxFileBytes)
	}
	if mode.ControlPlane() != opts.ControlPlane {
		return nil, reject(RuleOptions, "controlPlane", "the operation says controlPlane=%v but the bootstrap data is for %s", opts.ControlPlane, mode)
	}

	// 证书：控制面要整套集群 CA（CABPK 对内置 etcd 的控制面总是写这八个文件，join 的控制面没有它们就无法
	// 加入）；工作节点一个也不该有（CABPK 不给工作节点写 CA 私钥，多出来的就是不该到这台主机上的密钥）。
	for _, pf := range pkiFiles {
		f, ok := byPath[pf.path]
		switch {
		case mode.ControlPlane() && !ok:
			return nil, reject(RuleWriteFiles, pf.path, "missing; a control plane needs the cluster CA files")
		case !mode.ControlPlane() && ok:
			return nil, reject(RuleWriteFiles, pf.path, "a worker must not receive cluster CA files")
		case ok:
			if err := checkPEM(f.content, pf.kind, pf.path); err != nil {
				return nil, err
			}
			if pf.kind == pemPrivateKey && f.mode&0o077 != 0 {
				return nil, reject(RuleWriteFiles, pf.path, "a private key must not be readable by group or others (got %#o)", f.mode)
			}
		}
	}

	plan := &Plan{
		Mode:              mode,
		ConfigPath:        configPath,
		Endpoint:          endpoint,
		KubernetesVersion: opts.KubernetesVersion,
		NodeName:          opts.NodeName,
		Verbosity:         verbosity,
	}
	for _, f := range files {
		content := f.content
		if f.path == configPath {
			content = completed
		}
		plan.Files = append(plan.Files, File{Path: f.path, Mode: f.mode, Content: content})
	}
	return plan, nil
}

// pemKind 是证书目录里一个文件应有的 PEM 内容。
type pemKind int

const (
	pemCertificate pemKind = iota
	pemPrivateKey
	pemPublicKey
)

// checkPEM 检查文件是一个能解析的证书、私钥或公钥，后面没有别的内容。kubeadm 之后也会读它们，这里提前查，
// 是为了在写任何文件之前就把坏数据挡下，并在原因里指出是哪个文件。
func checkPEM(data []byte, kind pemKind, p string) error {
	block, rest := pem.Decode(data)
	if block == nil || len(bytes.TrimSpace(rest)) != 0 {
		return reject(RuleWriteFiles, p, "must hold exactly one PEM block")
	}
	var err error
	switch kind {
	case pemCertificate:
		if block.Type != "CERTIFICATE" {
			return reject(RuleWriteFiles, p, "PEM block is %q, want CERTIFICATE", block.Type)
		}
		var c *x509.Certificate
		if c, err = x509.ParseCertificate(block.Bytes); err == nil && !c.IsCA {
			err = errors.New("not a CA certificate")
		}
	case pemPrivateKey:
		switch block.Type {
		case "RSA PRIVATE KEY":
			_, err = x509.ParsePKCS1PrivateKey(block.Bytes)
		case "EC PRIVATE KEY":
			_, err = x509.ParseECPrivateKey(block.Bytes)
		case "PRIVATE KEY":
			_, err = x509.ParsePKCS8PrivateKey(block.Bytes)
		default:
			return reject(RuleWriteFiles, p, "PEM block is %q, want a private key", block.Type)
		}
	case pemPublicKey:
		if block.Type != "PUBLIC KEY" {
			return reject(RuleWriteFiles, p, "PEM block is %q, want PUBLIC KEY", block.Type)
		}
		_, err = x509.ParsePKIXPublicKey(block.Bytes)
	}
	if err != nil {
		return reject(RuleWriteFiles, p, "cannot be parsed: %v", err)
	}
	return nil
}

// stringField 读一个可选的字符串字段；不在时为空串，类型不对即拒绝。
func stringField(m map[string]json.RawMessage, key, field string) (string, error) {
	raw, ok := m[key]
	if !ok {
		return "", nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", reject(RuleWriteFiles, field+"."+key, "must be a string")
	}
	return s, nil
}

// boolField 读一个可选的布尔字段。
func boolField(m map[string]json.RawMessage, key, field string) (bool, error) {
	raw, ok := m[key]
	if !ok {
		return false, nil
	}
	var b bool
	if err := json.Unmarshal(raw, &b); err != nil {
		return false, reject(RuleWriteFiles, field+"."+key, "must be a boolean")
	}
	return b, nil
}

// yamlError 把解析错误压成一行，去掉其中带引号的原文片段，只留位置与种类：引导数据里有令牌与私钥。
// sigs.k8s.io/yaml 的错误形如 “error converting YAML to JSON: yaml: line 3: …”，重复键时是多行的
// “unmarshal errors: line 30: key "runcmd" already set in map”。
func yamlError(err error) string {
	msg := strings.Join(strings.Fields(err.Error()), " ")
	msg = quotedFragment.ReplaceAllString(msg, "<…>")
	if len(msg) > 200 {
		msg = strings.ToValidUTF8(msg[:200], "") + "…"
	}
	return msg
}

// quotedFragment 是错误消息里带引号或反引号的片段。
var quotedFragment = regexp.MustCompile("\"[^\"]*\"|`[^`]*`|'[^']*'")
