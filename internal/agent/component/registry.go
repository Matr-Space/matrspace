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

// Package component 是 agent 一侧的 Component 引擎（RFC 0002 §6.3、§6.8、§7.3；实现规格 components §7）：
// 从本集群的仓库按 digest 取 chart，按本地信任根验签，再以 matr-installer 的身份用 Helm 4 SDK 安装。
//
// 本包的这几个文件是引擎的输入一侧：
//   - registry.go：拉取来源，agent 本地的 Secret matr-system/matr-registry（决定 X3-D10）；
//   - fetch.go：按 digest 取 chart 制品并核对形状；
//   - verify.go：按 matr-system/matr-trust 验签（internal/agent/trust，决定 X3-D4）。
package component

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"oras.land/oras-go/v2/registry"
	"oras.land/oras-go/v2/registry/remote/auth"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"matrspace.com/matrspace/internal/supplychain/oci"
	"matrspace.com/matrspace/internal/version"
)

// matr-registry 的名字与各项（实现规格 components §7.1）。
const (
	// RegistrySecretName 是成员集群 matr-system 里的拉取来源 Secret。随 agent 安装写入，由 agent 读，
	// hub 从不写它（RFC 0002 §6.4“由 agent 按本集群的配置补上”）。
	RegistrySecretName = "matr-registry"
	// RegistryKeyEndpoint 是 host[:port]/prefix，如 hub.matr.test:5000/matrspace。
	RegistryKeyEndpoint = "endpoint"
	// RegistryKeyCA 是可选的 CA（PEM）；没有时用系统的根证书。
	RegistryKeyCA = "ca.crt"
	// RegistryKeyDockerConfigJSON 是可选的拉取凭据。它也会被复制成各组件命名空间里的 matr-registry-pull，
	// 供 kubelet 拉镜像（集成计划 XK9）。
	RegistryKeyDockerConfigJSON = corev1.DockerConfigJsonKey
	// RegistryKeyPlainHTTP 为 "true" 时用明文 HTTP，只用于（匿名的）测试仓库，每次取用都告警；不能与
	// ca.crt、.dockerconfigjson 同时给。
	RegistryKeyPlainHTTP = "plainHTTP"
)

// 拉取来源的两类问题，BD 的条件原因都是 RegistryNotConfigured（Applied=False，实现规格 components §7.7），
// 由引擎的状态表（status.go）按这两个哨兵错误映射，本文件不另定义原因常量。
var (
	// ErrRegistryNotConfigured 表示没有 matr-registry。
	ErrRegistryNotConfigured = errors.New("component: registry is not configured (RegistryNotConfigured)")
	// ErrRegistryInvalid 表示 matr-registry 的内容不对；条件原因同样是 RegistryNotConfigured，消息写明哪一项。
	ErrRegistryInvalid = errors.New("component: registry configuration is invalid (RegistryNotConfigured)")
)

// endpointRE 与 agent chart 的 values.schema.json 里 registry.endpoint 的写法相同（实现规格 components §9.1）：
// 远端仓库加至少一段前缀。只接受这一种写法：oci.ParseEndpoint 另认的 oci-layout:<目录> 与“已存在的目录”
// 两种会让 agent 读容器里的本地文件，Secret 里的值不应有这种能力（形如 etc/kubernetes 的字符串在根目录
// 下就是一个已存在的目录，所以这里也不经 ParseEndpoint）。
var endpointRE = regexp.MustCompile(`^[a-z0-9.-]+(:[0-9]+)?(/[a-z0-9._-]+)+$`)

// RegistryConfig 是本集群的拉取来源。Component chart 从这里按 digest 取；chart 里的镜像地址由 hub 按集群
// 注入（matrspace.imageRegistry，RFC 0003 §3.6），agent 在 ClusterReport 里报这里的 Endpoint，两边不一致
// 时 hub 冻结该集群（决定 X3-D10）。
type RegistryConfig struct {
	// Endpoint 是 host[:port]/prefix。
	Endpoint string
	// CA 是校验仓库证书用的 CA（PEM），为空时用系统的根证书。
	CA []byte
	// DockerConfigJSON 是拉取凭据（kubernetes.io/dockerconfigjson 的格式），为空时匿名拉取。
	DockerConfigJSON []byte
	// PlainHTTP 用明文 HTTP（只用于测试仓库）。
	PlainHTTP bool
}

// LoadRegistry 读取命名空间 ns 里的 matr-registry。Secret 不存在时返回 ErrRegistryNotConfigured；内容不对
// 时返回包着 ErrRegistryInvalid 的错误；读不到（apiserver 不可用等）时返回原错误，由调用方重试。
func LoadRegistry(ctx context.Context, c client.Reader, ns string) (RegistryConfig, error) {
	var s corev1.Secret
	if err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: RegistrySecretName}, &s); err != nil {
		if apierrors.IsNotFound(err) {
			return RegistryConfig{}, fmt.Errorf("%w: secret %s/%s not found", ErrRegistryNotConfigured, ns, RegistrySecretName)
		}
		return RegistryConfig{}, fmt.Errorf("component: read secret %s/%s: %w", ns, RegistrySecretName, err)
	}
	return RegistryFromSecret(&s)
}

// RegistryFromSecret 从 matr-registry 的 Secret 读出并校验拉取来源。不认识的项一律拒绝：写错名字的
// ca.pem、username 之类不会被悄悄忽略，否则错误要到连接仓库时才以证书或认证失败的样子出现。
func RegistryFromSecret(s *corev1.Secret) (RegistryConfig, error) {
	known := []string{RegistryKeyEndpoint, RegistryKeyCA, RegistryKeyDockerConfigJSON, RegistryKeyPlainHTTP}
	for _, k := range slices.Sorted(maps.Keys(s.Data)) {
		if !slices.Contains(known, k) {
			return RegistryConfig{}, fmt.Errorf("%w: secret %s/%s has unexpected key %q (allowed: %s)", ErrRegistryInvalid, s.Namespace, s.Name, k, strings.Join(known, ", "))
		}
	}
	r := RegistryConfig{
		Endpoint:         string(s.Data[RegistryKeyEndpoint]),
		CA:               s.Data[RegistryKeyCA],
		DockerConfigJSON: s.Data[RegistryKeyDockerConfigJSON],
	}
	if v, ok := s.Data[RegistryKeyPlainHTTP]; ok {
		switch string(v) {
		case "true":
			r.PlainHTTP = true
		case "false":
		default:
			return RegistryConfig{}, fmt.Errorf("%w: %s must be \"true\" or \"false\", got %q", ErrRegistryInvalid, RegistryKeyPlainHTTP, v)
		}
	}
	if err := r.Validate(); err != nil {
		return RegistryConfig{}, err
	}
	return r, nil
}

// Validate 校验拉取来源，错误一律包着 ErrRegistryInvalid：
//   - Endpoint 是 host[:port]/prefix，端口在 1–65535；
//   - CA 里每个 PEM 块都是能解析的证书、至少一个（误贴进来的私钥不接受）；
//   - 明文 HTTP 既不带 CA（两者矛盾），也不带凭据：口令（或换令牌时的口令）会以明文过网，而同一份凭据
//     还复制进每个组件命名空间；测试用的明文仓库都是匿名的；
//   - 凭据恰好一项，且 kubelet 会把它用于 Endpoint 下的镜像（键的写法见 checkDockerConfigKey），是用户名
//     加口令：这份凭据会原样复制进每个组件命名空间（matr-registry-pull），别的仓库的凭据不应随之扩散；
//     kubelet 只认用户名与口令（或 auth），identitytoken 与 registrytoken 它不用，agent 能取 chart、
//     kubelet 却拉不了镜像的配置不接受。
func (r RegistryConfig) Validate() error {
	host, prefix, err := splitEndpoint(r.Endpoint)
	if err != nil {
		return err
	}
	if r.PlainHTTP {
		if len(r.CA) > 0 {
			return fmt.Errorf("%w: %s is set together with %s", ErrRegistryInvalid, RegistryKeyCA, RegistryKeyPlainHTTP)
		}
		if len(r.DockerConfigJSON) > 0 {
			return fmt.Errorf("%w: %s is set together with %s; credentials are not sent over plain HTTP", ErrRegistryInvalid, RegistryKeyDockerConfigJSON, RegistryKeyPlainHTTP)
		}
	}
	if len(r.CA) > 0 {
		if _, err := parseCA(r.CA); err != nil {
			return err
		}
	}
	if len(r.DockerConfigJSON) > 0 {
		if _, err := parseDockerConfig(r.DockerConfigJSON, host, prefix); err != nil {
			return err
		}
	}
	return nil
}

// Host 返回 Endpoint 的 host[:port]；Endpoint 不合写法时为空。
func (r RegistryConfig) Host() string {
	h, _, err := splitEndpoint(r.Endpoint)
	if err != nil {
		return ""
	}
	return h
}

// SecretData 返回写进 matr-registry 的各项，是 RegistryFromSecret 的逆过程（agent 的安装渲染与 matrctl
// 用它写 Secret，格式只在本包定义）。
func (r RegistryConfig) SecretData() (map[string][]byte, error) {
	if err := r.Validate(); err != nil {
		return nil, err
	}
	d := map[string][]byte{RegistryKeyEndpoint: []byte(r.Endpoint)}
	if len(r.CA) > 0 {
		d[RegistryKeyCA] = bytes.Clone(r.CA)
	}
	if len(r.DockerConfigJSON) > 0 {
		d[RegistryKeyDockerConfigJSON] = bytes.Clone(r.DockerConfigJSON)
	}
	if r.PlainHTTP {
		d[RegistryKeyPlainHTTP] = []byte("true")
	}
	return d, nil
}

// OCIEndpoint 构造访问这个仓库的端点：按 CA 校验证书，带凭据，明文 HTTP 只在 PlainHTTP 时用。
// 每次调用都新建 HTTP 客户端；agent 里应经 EndpointCache 复用。
func (r RegistryConfig) OCIEndpoint() (oci.Endpoint, error) {
	// 先整体校验（明文 HTTP 与 CA、凭据的组合等），再构造。
	if err := r.Validate(); err != nil {
		return oci.Endpoint{}, err
	}
	host, prefix, err := splitEndpoint(r.Endpoint)
	if err != nil {
		return oci.Endpoint{}, err
	}
	o := oci.EndpointOptions{
		PlainHTTP: r.PlainHTTP,
		UserAgent: "matr-agent/" + version.Get().GitVersion + " component",
	}
	if len(r.CA) > 0 {
		if o.RootCAs, err = parseCA(r.CA); err != nil {
			return oci.Endpoint{}, err
		}
	}
	if len(r.DockerConfigJSON) > 0 {
		cred, err := parseDockerConfig(r.DockerConfigJSON, host, prefix)
		if err != nil {
			return oci.Endpoint{}, err
		}
		// StaticCredential 只在访问这个 host 时给出凭据，别的 host 得到空凭据。
		o.Credential = auth.StaticCredential(host, cred)
	}
	ep, err := oci.NewRegistry(host, prefix, o)
	if err != nil {
		return oci.Endpoint{}, fmt.Errorf("%w: %w", ErrRegistryInvalid, err)
	}
	return ep, nil
}

// splitEndpoint 把 host[:port]/prefix 拆成 host[:port] 与 prefix。
func splitEndpoint(s string) (host, prefix string, err error) {
	if s == "" {
		return "", "", fmt.Errorf("%w: %s is empty", ErrRegistryInvalid, RegistryKeyEndpoint)
	}
	if len(s) > 255 || !endpointRE.MatchString(s) {
		return "", "", fmt.Errorf("%w: %s %q is not host[:port]/prefix (lowercase, at most 255 characters)", ErrRegistryInvalid, RegistryKeyEndpoint, s)
	}
	host, prefix, _ = strings.Cut(s, "/")
	if h, p, ok := strings.Cut(host, ":"); ok {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 || p[0] == '0' {
			return "", "", fmt.Errorf("%w: %s %q has an invalid port", ErrRegistryInvalid, RegistryKeyEndpoint, s)
		}
		host = h + ":" + p
	}
	// 再按 oras-go 的规则核对一遍，使这里接受的写法一定能构造出端点。
	ref := registry.Reference{Registry: host, Repository: prefix + "/x"}
	if err := ref.ValidateRegistry(); err != nil {
		return "", "", fmt.Errorf("%w: %s %q: %w", ErrRegistryInvalid, RegistryKeyEndpoint, s, err)
	}
	if err := ref.ValidateRepository(); err != nil {
		return "", "", fmt.Errorf("%w: %s %q: invalid prefix: %w", ErrRegistryInvalid, RegistryKeyEndpoint, s, err)
	}
	return host, prefix, nil
}

// parseCA 解析 CA 的 PEM：每个块都必须是能解析的证书，至少一个。块之外的文字（如 openssl x509 -text 的
// 输出）不影响结果。
func parseCA(b []byte) (*x509.CertPool, error) {
	pool := x509.NewCertPool()
	n := 0
	for rest := b; ; {
		var blk *pem.Block
		blk, rest = pem.Decode(rest)
		if blk == nil {
			break
		}
		if blk.Type != "CERTIFICATE" {
			return nil, fmt.Errorf("%w: %s contains a %q PEM block; only certificates are allowed", ErrRegistryInvalid, RegistryKeyCA, blk.Type)
		}
		c, err := x509.ParseCertificate(blk.Bytes)
		if err != nil {
			return nil, fmt.Errorf("%w: %s: certificate %d: %w", ErrRegistryInvalid, RegistryKeyCA, n+1, err)
		}
		pool.AddCert(c)
		n++
	}
	if n == 0 {
		return nil, fmt.Errorf("%w: %s contains no PEM certificate", ErrRegistryInvalid, RegistryKeyCA)
	}
	return pool, nil
}

// dockerConfigFile 是 .dockerconfigjson 里 agent 与 kubelet 都认的部分。别的顶层项（credsStore、credHelpers
// 等）kubelet 不用，这里也不用。
type dockerConfigFile struct {
	Auths map[string]dockerConfigEntry `json:"auths"`
}

type dockerConfigEntry struct {
	Auth          string `json:"auth,omitempty"`
	Username      string `json:"username,omitempty"`
	Password      string `json:"password,omitempty"`
	Email         string `json:"email,omitempty"`
	IdentityToken string `json:"identitytoken,omitempty"`
	RegistryToken string `json:"registrytoken,omitempty"`
}

// parseDockerConfig 解析凭据并取出仓库 host/prefix 的用户名与口令（规则见 Validate）。auth 与
// username/password 同时给出时必须一致：kubelet 与 oras-go 都以 auth 为准，两者不一致时读 Secret 的人
// 看到的不是实际用的。
func parseDockerConfig(b []byte, host, prefix string) (auth.Credential, error) {
	var c dockerConfigFile
	if err := json.Unmarshal(b, &c); err != nil {
		return auth.Credential{}, fmt.Errorf("%w: %s: %w", ErrRegistryInvalid, RegistryKeyDockerConfigJSON, err)
	}
	if len(c.Auths) != 1 {
		return auth.Credential{}, fmt.Errorf("%w: %s must hold exactly one entry, for %s (has %d)", ErrRegistryInvalid, RegistryKeyDockerConfigJSON, host, len(c.Auths))
	}
	var key string
	var a dockerConfigEntry
	for k, v := range c.Auths {
		key, a = k, v
	}
	if err := checkDockerConfigKey(key, host, prefix); err != nil {
		return auth.Credential{}, fmt.Errorf("%w: %s: %w", ErrRegistryInvalid, RegistryKeyDockerConfigJSON, err)
	}
	if a.IdentityToken != "" || a.RegistryToken != "" {
		return auth.Credential{}, fmt.Errorf("%w: %s: identitytoken and registrytoken are not supported (kubelet uses username and password only)", ErrRegistryInvalid, RegistryKeyDockerConfigJSON)
	}
	user, pass := a.Username, a.Password
	if a.Auth != "" {
		dec, err := base64.StdEncoding.DecodeString(a.Auth)
		if err != nil {
			return auth.Credential{}, fmt.Errorf("%w: %s: auth is not base64: %w", ErrRegistryInvalid, RegistryKeyDockerConfigJSON, err)
		}
		u, p, ok := strings.Cut(string(dec), ":")
		if !ok {
			return auth.Credential{}, fmt.Errorf("%w: %s: auth is not base64(username:password)", ErrRegistryInvalid, RegistryKeyDockerConfigJSON)
		}
		if (user != "" && user != u) || (pass != "" && pass != p) {
			return auth.Credential{}, fmt.Errorf("%w: %s: auth disagrees with username/password", ErrRegistryInvalid, RegistryKeyDockerConfigJSON)
		}
		user, pass = u, p
	}
	if user == "" || pass == "" {
		return auth.Credential{}, fmt.Errorf("%w: %s: the entry for %s needs a username and a password", ErrRegistryInvalid, RegistryKeyDockerConfigJSON, host)
	}
	return auth.Credential{Username: user, Password: pass}, nil
}

// checkDockerConfigKey 核对 .dockerconfigjson 的键：kubelet 会把这一项用于 host/prefix 下的镜像。agent
// 取 chart 时只按 host 给凭据（auth.StaticCredential），kubelet 却按键的 host 与路径挑凭据，所以这里按
// kubelet 的读法（credentialprovider 的 BasicDockerKeyring.Add 与 URLsMatch）核对，而不是按 agent 的：
//   - 去掉可有可无的 http:// 或 https://，余下按 URL 拆成 host 与路径；
//   - host 必须与 Endpoint 的 host[:port] 完全相同：kubelet 逐段用 filepath.Match 比较，区分大小写，端口
//     也要相同，而镜像地址里的 host 就是 Endpoint 的（小写）；
//   - 路径以 /v1/ 或 /v2/ 开头时去掉这三个字符（docker login 旧版写 https://host/v1/），余下为空或 / 时
//     算整个 host；否则 kubelet 只把它用于路径以它开头的镜像，这里要求它是 /prefix/ 按段的前缀，
//     prefix 下的镜像才都用得上；
//   - 带用户名、查询串或片段的键 kubelet 会忽略这些部分，读的人却可能当真，一律不接受。
func checkDockerConfigKey(key, host, prefix string) error {
	v := key
	if !strings.HasPrefix(v, "https://") && !strings.HasPrefix(v, "http://") {
		v = "https://" + v
	}
	u, err := url.Parse(v)
	if err != nil {
		return fmt.Errorf("key %q is not a registry address: %w", key, err)
	}
	if u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" {
		return fmt.Errorf("key %q carries user info, a query or a fragment", key)
	}
	if u.Host != host {
		return fmt.Errorf("holds credentials for %q, not for the registry %s (the host must match exactly, case included)", key, host)
	}
	p := u.Path
	if strings.HasPrefix(p, "/v1/") || strings.HasPrefix(p, "/v2/") {
		p = p[3:]
	}
	p = strings.TrimSuffix(p, "/")
	if p != "" && !strings.HasPrefix("/"+prefix+"/", p+"/") {
		return fmt.Errorf("key %q limits the credentials to images under %s, which does not cover the registry prefix /%s", key, p, prefix)
	}
	return nil
}

// DockerConfigJSON 生成只含 host 一项的 .dockerconfigjson（username、password 与 auth 三项都写，kubelet
// 与 oras-go 都认）。
func DockerConfigJSON(host, username, password string) ([]byte, error) {
	if username == "" || password == "" {
		return nil, errors.New("component: registry credentials need a username and a password")
	}
	if strings.Contains(username, ":") {
		return nil, errors.New("component: registry username must not contain ':'")
	}
	return json.Marshal(dockerConfigFile{Auths: map[string]dockerConfigEntry{host: {
		Username: username,
		Password: password,
		Auth:     base64.StdEncoding.EncodeToString([]byte(username + ":" + password)),
	}}})
}

// EndpointCache 按配置内容缓存端点：配置不变时复用同一个端点，HTTP 连接、仓库的认证令牌与 Referrers
// API 的探测结果随之复用；配置一变就换新的（matr-registry 由管理员改过、agent 不重启也生效）。
// 可并发使用，零值可用。
type EndpointCache struct {
	// Log 收到使用明文 HTTP 的告警：每次取用都告警（实现规格 components §7.1），测试仓库之外不该这样配。
	Log logr.Logger

	mu  sync.Mutex
	key [sha256.Size]byte
	ep  oci.Endpoint
	ok  bool
}

// Endpoint 返回配置 r 的端点。
func (c *EndpointCache) Endpoint(r RegistryConfig) (oci.Endpoint, error) {
	if r.PlainHTTP {
		c.Log.Info("WARNING: the component registry is accessed over plain HTTP; use this only for test registries",
			"registry", r.Endpoint, "secret", RegistrySecretName, "key", RegistryKeyPlainHTTP)
	}
	k := r.cacheKey()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ok && c.key == k {
		return c.ep, nil
	}
	ep, err := r.OCIEndpoint()
	if err != nil {
		return oci.Endpoint{}, err
	}
	c.key, c.ep, c.ok = k, ep, true
	return ep, nil
}

// cacheKey 是配置内容的摘要：各项带长度前缀拼接，不同的配置拼不出同一串。
func (r RegistryConfig) cacheKey() [sha256.Size]byte {
	h := sha256.New()
	for _, f := range [][]byte{[]byte(r.Endpoint), r.CA, r.DockerConfigJSON, []byte(strconv.FormatBool(r.PlainHTTP))} {
		_ = binary.Write(h, binary.BigEndian, uint64(len(f)))
		h.Write(f)
	}
	var k [sha256.Size]byte
	h.Sum(k[:0])
	return k
}
