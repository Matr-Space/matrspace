//go:build integration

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

package supplychain

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path"
	"path/filepath"
	"testing"
	"time"

	"matrspace.com/matrspace/internal/hostops/registry"
	"matrspace.com/matrspace/internal/pki"
	"matrspace.com/matrspace/internal/supplychain/oci"
)

// 两个仓库的镜像，按多架构索引的 digest 钉住：CI 的 ubuntu-24.04 是 linux/amd64，开发机上的 docker 可能是 linux/arm64，
// docker 按索引取本架构的那一份，再按 digest 校验。升级时按同样的办法取上游仓库对新标签的应答，不要自己算。
const (
	// zot v2.1.24（实现规格 supplychain §12.1 钉的版本）：ghcr.io/project-zot/zot:v2.1.24 的 OCI image index。digest 是
	// ghcr.io 对这个标签的 manifest 应答里的 Docker-Content-Digest，与应答内容的 sha256 一致（2026-12-13 查得）；索引里
	// linux/amd64 是 sha256:9988964dc3f76fed99ad9097d096724d2ebce996643de27fc3915c83491b5a91，linux/arm64 是
	// sha256:cf4b15ee30f0c2068d502423e00af2fbaee861c0f16cec9a97e98a4541bb7caa。镜像里的 zot 是上游 make binary 的完整
	// 构建（镜像注解 io.stackeroci.stacker.stacker_yaml），与 tools/zot 制品同一个构建目标；入口
	// /usr/local/bin/zot-linux-<架构>，这里只把 CMD 换成 serve <本测试的配置>。
	zotImage = "ghcr.io/project-zot/zot@sha256:d8e106547699efc16c0267d7ff29efd7b17d93ecfc8c3b4d76437c2a690d9030"
	// distribution 3.1.4（2026-12-08 发布，3.x 的最新版；验证 10 测的是 3.1.2）：ghcr.io/distribution/distribution:3.1.4
	// 的 OCI image index，digest 同样取自 ghcr.io 对这个标签的应答（2026-12-13 查得）。用上游项目自己的镜像，不用 Docker
	// Hub 的 registry 官方镜像：CI 的匿名拉取不受 Docker Hub 的限流影响。
	distributionImage = "ghcr.io/distribution/distribution@sha256:94008c394651b45f139c049c66cb4cdeb419b58bbc209af22d89165896a3813f"
)

// 容器里的路径：zot 用实现规格 §12.1 的生产路径（registry.RenderZotConfig 的默认值），配置里写的路径因此与 hub 上
// 完全相同；distribution 用它镜像里的配置目录。
const (
	zotConfigParent       = "/etc/matrspace"
	distributionConfigDir = "/etc/distribution"
	distributionDataDir   = "/var/lib/registry"
)

// account 是一个仓库用户：口令在文件里（oci.EndpointOptions 只从文件读口令，不经进程参数）。
type account struct {
	user         string
	password     string
	passwordFile string
}

// testRegistry 是一个跑在容器里的仓库，TLS 证书由平台 PKI（pki.IssueRegistry）签发，用户按实现规格 §12.2。
type testRegistry struct {
	kind string
	c    *container
	// host 是 127.0.0.1:<端口>；证书的主体备用名含 127.0.0.1 与 localhost。
	host string
	// caFile 是平台根证书（registry.crt 由服务端中间 CA 签发，链随叶子一起发出）。
	caFile string
	// importer 可读写 matrspace/**（zot）；reader 只读（zot）。distribution 没有按路径的权限，两个用户都能读写。
	importer, reader account
	// referrersAPI 是仓库是否提供 Referrers API：zot 有，distribution 没有（验证 10 §5.2）。
	referrersAPI bool
	// prefix 是平台制品的路径前缀。
	prefix string
}

// endpoint 返回以 a 的身份访问前缀 matrspace 的端点。
func (r *testRegistry) endpoint(t testing.TB, a account) oci.Endpoint {
	t.Helper()
	return r.endpointAt(t, a, r.prefix)
}

func (r *testRegistry) endpointAt(t testing.TB, a account, prefix string) oci.Endpoint {
	t.Helper()
	ep, err := oci.NewRegistry(r.host, prefix, oci.EndpointOptions{CAFile: r.caFile, Username: a.user, PasswordFile: a.passwordFile})
	if err != nil {
		t.Fatal(err)
	}
	return ep
}

// ref 返回仓库 repo（前缀之下）里 digest 的完整引用，给 cosign 用。
func (r *testRegistry) ref(repo, dgst string) string {
	return r.host + "/" + path.Join(r.prefix, repo) + "@" + dgst
}

// serverMaterial 用平台 PKI 签一张仓库证书（registry.crt 是叶子加服务端中间 CA，ca.crt 是根），写进 dir。
func serverMaterial(t testing.TB, dir string) (certPEM, keyPEM []byte, caFile string) {
	t.Helper()
	pkiDir := filepath.Join(dir, "pki")
	if _, err := pki.IssueRegistry(pkiDir, pki.Names{DNS: []string{"localhost"}, IPs: []net.IP{net.IPv4(127, 0, 0, 1)}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	read := func(name string) []byte {
		b, err := os.ReadFile(filepath.Join(pkiDir, name))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	return read(pki.RegistryCertFile), read(pki.RegistryKeyFile), filepath.Join(pkiDir, pki.RootCertFile)
}

// newAccounts 生成两个用户（口令按 registry.GeneratePassword）与它们的 htpasswd（bcrypt，代价同生产）。
func newAccounts(t testing.TB, dir string) (importer, reader account, htpasswd []byte) {
	t.Helper()
	mk := func(user string) account {
		pw, err := registry.GeneratePassword()
		if err != nil {
			t.Fatal(err)
		}
		f := filepath.Join(dir, "users", user+".password")
		writeFile(t, f, []byte(pw+"\n"))
		return account{user: user, password: pw, passwordFile: f}
	}
	importer, reader = mk(registry.ImportUser), mk(registry.ReaderUser)
	htpasswd, err := registry.Htpasswd([]registry.Credential{
		{Username: importer.user, Password: importer.password},
		{Username: reader.user, Password: reader.password},
	})
	if err != nil {
		t.Fatal(err)
	}
	return importer, reader, htpasswd
}

// waitReady 用 hub 安装时的就绪检查（不带凭据 401、带 matr-reader 200）等仓库起来。
func (r *testRegistry) waitReady(t testing.TB) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	err := registry.WaitReady(ctx, registry.ReadyOptions{Address: r.host, CAFile: r.caFile,
		Username: r.reader.user, PasswordFile: r.reader.passwordFile, Attempts: 90, Interval: time.Second})
	if err != nil {
		t.Fatalf("%s is not ready: %v", r.kind, err)
	}
}

// zotOptions 是 startZot 的选项。
type zotOptions struct {
	// purpose 进容器名。
	purpose string
	// GCDelay、GCInterval、RetentionDelay 交给 registry.ZotConfig；零值取生产默认值（1h、24h、24h）。
	gcDelay, gcInterval, retentionDelay time.Duration
	// mutate 在渲染结果上改配置（对照组去掉保留策略）；nil 时除 ensureDockerCompat 之外原样使用
	// registry.RenderZotConfig 的输出。
	mutate func(t testing.TB, cfg map[string]any)
	// noDockerCompat 为真时不补 http.compat（TestZotDockerSchema2Compat 用它给出不补时的结果）。
	noDockerCompat bool
}

// dockerCompat 是 zot 接受 docker schema 2 manifest 与 manifest list 的开关（zot v2.1.24 pkg/compat，
// examples/config-docker-compat.json）。不写时 zot 对 application/vnd.docker.distribution.manifest.v2+json 的
// PUT 回 415 MANIFEST_INVALID。
const dockerCompat = "docker2s2"

// ensureDockerCompat 在渲染出的配置缺 http.compat ["docker2s2"] 时补上，返回是否补了。
//
// 这是本测试第一次运行发现的产品缺陷（跟进项，归 internal/hostops/registry/zot.go 的负责人）：版本里的上游镜像原样
// 保留（决定 K-100），linux/amd64 平台 manifest 可能是 docker schema 2（manifest.MediaTypeDockerManifest，夹具里的
// coredns 就是），按实现规格 §12.2 渲染的配置没有 compat，install.sh 第 5 步的 mirror push 因此在第一个这样的镜像上
// 失败，版本清单不会推进去。zot.go 改好之后渲染结果自带这一项，这里不再改动任何东西；TestZotDockerSchema2Compat
// 固定“不补就拒收”的行为，说明这一项为什么必须有。
func ensureDockerCompat(t testing.TB, cfg map[string]any) bool {
	t.Helper()
	httpCfg, ok := cfg["http"].(map[string]any)
	if !ok {
		t.Fatalf("rendered zot config has no http object: %v", cfg)
	}
	list, _ := httpCfg["compat"].([]any)
	for _, v := range list {
		if v == dockerCompat {
			return false
		}
	}
	httpCfg["compat"] = append(list, dockerCompat)
	return true
}

// stripDockerCompat 去掉 http.compat 里的 docker2s2（zot.go 补上之后，对照仍要得到“不带它”的配置）。
func stripDockerCompat(t testing.TB, cfg map[string]any) {
	t.Helper()
	httpCfg, ok := cfg["http"].(map[string]any)
	if !ok {
		t.Fatalf("rendered zot config has no http object: %v", cfg)
	}
	list, _ := httpCfg["compat"].([]any)
	var keep []any
	for _, v := range list {
		if v != dockerCompat {
			keep = append(keep, v)
		}
	}
	if len(keep) == 0 {
		delete(httpCfg, "compat")
		return
	}
	httpCfg["compat"] = keep
}

// startZot 按实现规格 §12.2 渲染配置（registry.RenderZotConfig），以 TLS 与 htpasswd 启动 zot v2.1.24。
func startZot(t testing.TB, o zotOptions) *testRegistry {
	t.Helper()
	requireDocker(t)
	dir := t.TempDir()
	certPEM, keyPEM, caFile := serverMaterial(t, dir)
	importer, reader, htpasswd := newAccounts(t, dir)
	cfg, err := registry.RenderZotConfig(registry.ZotConfig{GCDelay: o.gcDelay, GCInterval: o.gcInterval, RetentionDelay: o.retentionDelay})
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(cfg, &m); err != nil {
		t.Fatal(err)
	}
	if o.noDockerCompat {
		stripDockerCompat(t, m)
	} else if ensureDockerCompat(t, m) {
		t.Logf("FOLLOW-UP: registry.RenderZotConfig does not set http.compat [%q]; zot v2.1.24 then rejects docker schema 2 "+
			"manifests (upstream images kept as-is, decision K-100) with 415, so mirror push to the built-in registry fails. "+
			"The test adds it until internal/hostops/registry/zot.go does.", dockerCompat)
	}
	if o.mutate != nil {
		o.mutate(t, m)
	}
	if cfg, err = json.MarshalIndent(m, "", "  "); err != nil {
		t.Fatal(err)
	}
	// 宿主机上按容器里的布局摆好 /etc/matrspace/registry/…，整个目录 docker cp 进去。
	stage := filepath.Join(dir, "etc-matrspace")
	confDir := filepath.Join(stage, filepath.Base(registry.DefaultConfigDir))
	caPEM, err := os.ReadFile(caFile)
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{
		registry.ConfigFile:   cfg,
		registry.HtpasswdFile: htpasswd,
		registry.TLSCertFile:  certPEM,
		registry.TLSKeyFile:   keyPEM,
		registry.CAFile:       caPEM,
	} {
		writeFile(t, filepath.Join(confDir, name), data)
	}
	if path.Dir(registry.DefaultConfigDir) != zotConfigParent {
		t.Fatalf("registry.DefaultConfigDir %s is not under %s", registry.DefaultConfigDir, zotConfigParent)
	}
	purpose := o.purpose
	if purpose == "" {
		purpose = "zot"
	}
	c := startContainer(t, containerSpec{
		purpose: purpose,
		image:   zotImage,
		files:   map[string]string{stage: zotConfigParent},
		volumes: []string{registry.DefaultDataDir},
		cmd:     []string{"serve", path.Join(registry.DefaultConfigDir, registry.ConfigFile)},
	})
	r := &testRegistry{kind: "zot", c: c, host: c.host, caFile: caFile, importer: importer, reader: reader,
		referrersAPI: true, prefix: registry.DefaultPrefix}
	r.waitReady(t)
	return r
}

// startDistribution 以 TLS 与 htpasswd 启动 distribution 3.1.4（不开删除，与它的默认值相同）。
func startDistribution(t testing.TB, purpose string) *testRegistry {
	t.Helper()
	requireDocker(t)
	dir := t.TempDir()
	certPEM, keyPEM, caFile := serverMaterial(t, dir)
	importer, reader, htpasswd := newAccounts(t, dir)
	// distribution 的配置（configuration.md）：文件系统存储、TLS、htpasswd（只认 bcrypt）。删除保持关闭：mirror 不删除
	// 被替换的回退索引（oci.Endpoint 设了 SkipReferrersGC），目标仓库不必允许删除。
	cfg := `version: 0.1
log:
  level: info
storage:
  filesystem:
    rootdirectory: ` + distributionDataDir + `
  delete:
    enabled: false
http:
  addr: :5000
  tls:
    certificate: ` + distributionConfigDir + `/tls.crt
    key: ` + distributionConfigDir + `/tls.key
auth:
  htpasswd:
    realm: ` + registry.Realm + `
    path: ` + distributionConfigDir + `/htpasswd
`
	stage := filepath.Join(dir, "etc-distribution")
	for name, data := range map[string][]byte{"config.yml": []byte(cfg), "htpasswd": htpasswd, "tls.crt": certPEM, "tls.key": keyPEM} {
		writeFile(t, filepath.Join(stage, name), data)
	}
	if purpose == "" {
		purpose = "distribution"
	}
	c := startContainer(t, containerSpec{
		purpose: purpose,
		image:   distributionImage,
		files:   map[string]string{stage: distributionConfigDir},
		volumes: []string{distributionDataDir},
	})
	r := &testRegistry{kind: "distribution", c: c, host: c.host, caFile: caFile, importer: importer, reader: reader,
		referrersAPI: false, prefix: registry.DefaultPrefix}
	r.waitReady(t)
	return r
}
