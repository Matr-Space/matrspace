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
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"

	"matrspace.com/matrspace/internal/supplychain/manifest"
	"matrspace.com/matrspace/internal/supplychain/oci"
	"matrspace.com/matrspace/internal/supplychain/oci/ocitest"
	"matrspace.com/matrspace/internal/supplychain/sign"
	"matrspace.com/matrspace/internal/supplychain/sigverify"
	"matrspace.com/matrspace/internal/supplychain/trust"
)

// cosignVersion 是互通测试钉的 cosign 版本（实现规格 supplychain §6、§16；决定 K-94）。二进制由 make cosign 按
// mk/supplychain-integration.mk 里的 sha256 下载。
const cosignVersion = "v3.1.6"

// cosignCLI 在隔离的环境里运行 cosign：HOME、DOCKER_CONFIG、TUF_ROOT 都指向测试的临时目录，不读开发者自己的凭据
// 与缓存；HTTP(S)_PROXY 指向一个不可连接的本机端口、只放行回环地址，所以 cosign 若试图联网（取 TUF 根、上传透明
// 日志、取时间戳）会直接失败——互通的结论只在完全离线的条件下成立（验证 10 §5.6 的离线签名）。
type cosignCLI struct {
	t    testing.TB
	bin  string
	dir  string
	auth map[string]map[string]string
}

func requireCosign(t testing.TB) *cosignCLI {
	t.Helper()
	bin := os.Getenv(envCosign)
	if bin == "" {
		bin = filepath.Join(repoRoot(t), "bin", "cosign")
	}
	if _, err := os.Stat(bin); err != nil {
		skipOrFail(t, "cosign %s not found at %s (run make cosign, or set %s)", cosignVersion, bin, envCosign)
	}
	c := &cosignCLI{t: t, bin: bin, dir: t.TempDir(), auth: map[string]map[string]string{}}
	out, _, err := c.run(nil, "version")
	if err != nil {
		t.Fatalf("cosign version: %v", err)
	}
	if !strings.Contains(out, "GitVersion:") || !strings.Contains(out, cosignVersion) {
		t.Fatalf("%s is not cosign %s:\n%s", bin, cosignVersion, out)
	}
	return c
}

// login 把 a 的凭据写进 cosign 用的 docker config.json（不经 --registry-password，口令不出现在进程参数里）。
func (c *cosignCLI) login(r *testRegistry, a account) {
	c.t.Helper()
	c.auth[r.host] = map[string]string{"auth": base64.StdEncoding.EncodeToString([]byte(a.user + ":" + a.password))}
	b, err := json.Marshal(map[string]any{"auths": c.auth})
	if err != nil {
		c.t.Fatal(err)
	}
	writeFile(c.t, filepath.Join(c.dir, "docker", "config.json"), b)
}

// run 运行 cosign，extraEnv 追加环境变量（如 COSIGN_PASSWORD）。
func (c *cosignCLI) run(extraEnv []string, args ...string) (stdout, stderr string, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, c.bin, args...)
	cmd.Env = append([]string{
		"HOME=" + c.dir,
		"DOCKER_CONFIG=" + filepath.Join(c.dir, "docker"),
		"TUF_ROOT=" + filepath.Join(c.dir, "tuf"),
		"HTTPS_PROXY=http://127.0.0.1:9", "HTTP_PROXY=http://127.0.0.1:9",
		"https_proxy=http://127.0.0.1:9", "http_proxy=http://127.0.0.1:9",
		"NO_PROXY=127.0.0.1,localhost", "no_proxy=127.0.0.1,localhost",
	}, extraEnv...)
	var o, e bytes.Buffer
	cmd.Stdout, cmd.Stderr = &o, &e
	err = cmd.Run()
	if err != nil {
		err = fmt.Errorf("cosign %s: %w\nstdout: %s\nstderr: %s", strings.Join(args, " "), err, o.String(), e.String())
	}
	return o.String(), e.String(), err
}

func (c *cosignCLI) mustRun(extraEnv []string, args ...string) string {
	c.t.Helper()
	out, _, err := c.run(extraEnv, args...)
	if err != nil {
		c.t.Fatal(err)
	}
	return out
}

// signingConfig 生成不带任何服务的 signing config（验证 10 §5.6：cosign v3 不再接受 --tlog-upload=false，离线签名
// 的做法是 signing-config create 不带服务，签名时 --signing-config 指向它）。
func (c *cosignCLI) signingConfig() string {
	c.t.Helper()
	p := filepath.Join(c.dir, "signing-config.json")
	c.mustRun(nil, "signing-config", "create", "--out", p)
	b, err := os.ReadFile(p)
	if err != nil {
		c.t.Fatal(err)
	}
	var sc map[string]any
	if err := json.Unmarshal(b, &sc); err != nil {
		c.t.Fatal(err)
	}
	for _, k := range []string{"caUrls", "oidcUrls", "rekorTlogUrls", "tsaUrls"} {
		if v, ok := sc[k].([]any); ok && len(v) > 0 {
			c.t.Fatalf("signing config lists %s services: %s", k, b)
		}
	}
	return p
}

// subject 是一个待签名的制品。
type subject struct {
	name string
	desc ocispec.Descriptor
}

// pushSubjects 在仓库 repo 里推三种 subject：OCI 镜像 manifest、带 artifactType 的 OCI index（样例扩展）、docker
// schema 2 的镜像 manifest（上游镜像原样保留时的形状，决定 K-100）。内容带随机字节，每次调用的 digest 都不同，
// 两个方向的互通各签各的制品，结果不会因为另一方的签名也在而通过。
func pushSubjects(t testing.TB, ep oci.Endpoint, repo string) []subject {
	t.Helper()
	ctx := context.Background()
	r, err := ep.Repo(repo)
	if err != nil {
		t.Fatal(err)
	}
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		t.Fatal(err)
	}
	image := func(layerType, configType string) (ocispec.Descriptor, ocispec.Descriptor) {
		layer, err := oci.TarGz([]oci.File{{Name: "nonce", Mode: 0o644, Data: append([]byte(layerType), nonce...)}}, ocitest.Epoch)
		if err != nil {
			t.Fatal(err)
		}
		ld, err := oci.PushBlob(ctx, r, layerType, layer)
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := json.Marshal(ocispec.Image{Platform: ocispec.Platform{OS: "linux", Architecture: "amd64"},
			RootFS: ocispec.RootFS{Type: "layers", DiffIDs: []digest.Digest{digest.FromBytes(nonce)}}})
		if err != nil {
			t.Fatal(err)
		}
		cd, err := oci.PushBlob(ctx, r, configType, cfg)
		if err != nil {
			t.Fatal(err)
		}
		return cd, ld
	}

	cd, ld := image(ocispec.MediaTypeImageLayerGzip, ocispec.MediaTypeImageConfig)
	ociImage, err := oci.PushManifest(ctx, r, ocispec.Manifest{Config: cd, Layers: []ocispec.Descriptor{ld}})
	if err != nil {
		t.Fatal(err)
	}

	cd, ld = image("application/vnd.docker.image.rootfs.diff.tar.gzip", manifest.MediaTypeDockerImageConfig)
	body, err := json.Marshal(struct {
		SchemaVersion int                  `json:"schemaVersion"`
		MediaType     string               `json:"mediaType"`
		Config        ocispec.Descriptor   `json:"config"`
		Layers        []ocispec.Descriptor `json:"layers"`
	}{2, manifest.MediaTypeDockerManifest, cd, []ocispec.Descriptor{ld}})
	if err != nil {
		t.Fatal(err)
	}
	dockerImage, err := oci.PushBlob(ctx, r, manifest.MediaTypeDockerManifest, body)
	if err != nil {
		t.Fatal(err)
	}

	ext, err := ocitest.BuildExtension(ctx, r, ocitest.ExtensionOptions{Name: "widgets", Version: "0.6.0-" + fmt.Sprintf("%x", nonce[:4])})
	if err != nil {
		t.Fatal(err)
	}
	return []subject{{"oci-image", ociImage}, {"docker-schema2-image", dockerImage}, {"extension-index", ext}}
}

// reopen 探测 Referrers API 后重新打开仓库，使没有 API 的仓库由 oras-go 维护回退标签（sign.SignArtifact 的约定）。
func reopen(t testing.TB, ep oci.Endpoint, repo string, subj ocispec.Descriptor) oci.Target {
	t.Helper()
	if _, err := ep.ProbeReferrersAPI(context.Background(), repo, subj); err != nil {
		t.Fatal(err)
	}
	r, err := ep.Repo(repo)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// writeKeyPair 用 sign.GenerateKey 生成一对钥匙（私钥是 cosign 的加密格式 ENCRYPTED SIGSTORE PRIVATE KEY，决定 K-93），
// 写进 dir，返回私钥文件、公钥文件与口令。
func writeKeyPair(t testing.TB, dir, id string) (keyFile, pubFile string, passphrase []byte) {
	t.Helper()
	passphrase = []byte(base64.RawURLEncoding.EncodeToString(randomBytes(t, 24)))
	priv, pub, _, err := sign.GenerateKey(id, passphrase)
	if err != nil {
		t.Fatal(err)
	}
	keyFile, pubFile = filepath.Join(dir, id+".key"), filepath.Join(dir, id+".pub")
	writeFile(t, keyFile, priv)
	writeFile(t, pubFile, pub)
	return keyFile, pubFile, passphrase
}

func randomBytes(t testing.TB, n int) []byte {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return b
}

func loadPub(t testing.TB, id, file string) trust.PublicKey {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	k, err := trust.ParsePublicKeyPEM(id, b)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// cosignVerifyArgs 是 cosign v3.1.6 离线验平台签名的参数（实现规格 §3.4 要求互通测试之后记下确切的写法）：公钥、
// 不查透明日志（平台的签名不上传，决定 K-93）、仓库的 CA。
func cosignVerifyArgs(pub, caFile, ref string) []string {
	return []string{"verify", "--key", pub, "--insecure-ignore-tlog=true", "--registry-cacert", caFile, ref}
}

// TestCosignInterop：平台的 Go 签名器与 cosign v3.1.6 双向互通（实现规格 supplychain §6 “Interop test (CI, mandatory)”，
// 决定 K-94：不过则退回 cosign 命令行签名）。zot（Referrers API）与 distribution（回退标签）各跑一遍，三种 subject：
//   - 平台签 → cosign verify --key 通过；换一把钥匙验则失败；
//   - cosign sign（--signing-config 不带服务，平台 GenerateKey 生成的加密私钥）→ 平台的 sigverify 通过，谓词类型是
//     cosign/sign/v1，签名经 API 或回退标签找到；
//   - 钥匙格式：cosign generate-key-pair 的私钥由 sign.LoadKey 读入后签名，cosign 用它的公钥验过；反过来 cosign 用
//     平台生成的私钥签名（上一条）。
func TestCosignInterop(t *testing.T) {
	t.Parallel()
	requireDocker(t)
	cosign := requireCosign(t)
	ctx := context.Background()
	keys := t.TempDir()
	sc := cosign.signingConfig()

	// 平台的钥匙（cosign 加密格式），cosign 签名也用它：发版钥匙丢了 Go 签名器时 cosign 是备用签名器（决定 K-93）。
	oursKey, oursPub, oursPass := writeKeyPair(t, keys, "interop-ours")
	privPEM, err := os.ReadFile(oursKey)
	if err != nil {
		t.Fatal(err)
	}
	ours, err := sign.ParseKey(privPEM, oursPass)
	if err != nil {
		t.Fatal(err)
	}
	_, strangerPub, _ := writeKeyPair(t, keys, "interop-stranger")
	// cosign 自己生成的钥匙。
	cosignPass := base64.RawURLEncoding.EncodeToString(randomBytes(t, 24))
	cosign.mustRun([]string{"COSIGN_PASSWORD=" + cosignPass}, "generate-key-pair", "--output-key-prefix", filepath.Join(keys, "cosign"))
	theirs, err := sign.LoadKey(filepath.Join(keys, "cosign.key"), []byte(cosignPass))
	if err != nil {
		t.Fatalf("sign.LoadKey on a cosign generate-key-pair key: %v", err)
	}
	theirsPub := filepath.Join(keys, "cosign.pub")

	for _, start := range []func(testing.TB) *testRegistry{
		func(t testing.TB) *testRegistry { return startZot(t, zotOptions{purpose: "cosign-zot"}) },
		func(t testing.TB) *testRegistry { return startDistribution(t, "cosign-dist") },
	} {
		reg := start(t)
		cosign.login(reg, reg.importer)
		ep := reg.endpoint(t, reg.importer)
		wantSource := "referrers-api"
		if !reg.referrersAPI {
			wantSource = "fallback-tag"
		}

		t.Run(reg.kind+"/go-signer-to-cosign-verify", func(t *testing.T) {
			for _, s := range pushSubjects(t, ep, "interop/go-signed") {
				r := reopen(t, ep, "interop/go-signed", s.desc)
				if _, err := sign.SignArtifact(ctx, r, s.desc, ours); err != nil {
					t.Fatalf("%s: %v", s.name, err)
				}
				ref := reg.ref("interop/go-signed", s.desc.Digest.String())
				out := cosign.mustRun(nil, cosignVerifyArgs(oursPub, reg.caFile, ref)...)
				checkCosignVerifyOutput(t, s, out)
				if _, _, err := cosign.run(nil, cosignVerifyArgs(strangerPub, reg.caFile, ref)...); err == nil {
					t.Fatalf("%s: cosign verify with an unrelated key succeeded", s.name)
				}
			}
			// cosign 生成的私钥经 sign.LoadKey 读入，Go 签名器签，cosign 用它自己的公钥验。
			s := pushSubjects(t, ep, "interop/go-signed-cosign-key")[0]
			r := reopen(t, ep, "interop/go-signed-cosign-key", s.desc)
			if _, err := sign.SignArtifact(ctx, r, s.desc, theirs); err != nil {
				t.Fatal(err)
			}
			cosign.mustRun(nil, cosignVerifyArgs(theirsPub, reg.caFile, reg.ref("interop/go-signed-cosign-key", s.desc.Digest.String()))...)
		})

		t.Run(reg.kind+"/cosign-sign-to-sigverify", func(t *testing.T) {
			check := func(t *testing.T, repo string, s subject, pub trust.PublicKey) {
				t.Helper()
				res, err := sigverify.VerifySubject(ctx, ep, repo, s.desc, trust.Material([]trust.PublicKey{pub}), sigverify.Options{})
				if err != nil || !res.Verified || res.Source != wantSource || len(res.Bundles) != 1 {
					t.Fatalf("%s: sigverify on the cosign signature: %v\n%s", s.name, err, dump(res))
				}
				if b := res.Bundles[0]; !b.Verified || b.PredicateType != oci.CosignSignPredicateType || b.Material != "publicKey" || b.Key != pub.ID {
					t.Fatalf("%s: bundle %s", s.name, dump(b))
				}
				// 换一把钥匙：同一个签名在平台这边必须是“签名无效”，不能因为找得到签名就算过。
				stranger := loadPub(t, "stranger", strangerPub)
				if _, err := sigverify.VerifySubject(ctx, ep, repo, s.desc, trust.Material([]trust.PublicKey{stranger}), sigverify.Options{}); sigverify.Reason(err) != sigverify.ReasonSignatureInvalid {
					t.Fatalf("%s: verify with an unrelated key: %v, want %s", s.name, err, sigverify.ReasonSignatureInvalid)
				}
			}
			for _, s := range pushSubjects(t, ep, "interop/cosign-signed") {
				cosign.mustRun([]string{"COSIGN_PASSWORD=" + string(oursPass)}, "sign", "--key", oursKey, "--signing-config", sc, "--yes",
					"--registry-cacert", reg.caFile, reg.ref("interop/cosign-signed", s.desc.Digest.String()))
				check(t, "interop/cosign-signed", s, loadPub(t, "interop-ours", oursPub))
			}
			// cosign 用它自己生成的钥匙签，平台用 cosign.pub 验。
			s := pushSubjects(t, ep, "interop/cosign-signed-cosign-key")[0]
			cosign.mustRun([]string{"COSIGN_PASSWORD=" + cosignPass}, "sign", "--key", filepath.Join(keys, "cosign.key"), "--signing-config", sc, "--yes",
				"--registry-cacert", reg.caFile, reg.ref("interop/cosign-signed-cosign-key", s.desc.Digest.String()))
			check(t, "interop/cosign-signed-cosign-key", s, loadPub(t, "cosign", theirsPub))
		})
	}

	// SHA256SUMS 的签名（messageSignature bundle 与原始 DER 签名，实现规格 §3.4 的信任引导）。
	t.Run("blob", func(t *testing.T) {
		dir := t.TempDir()
		data := []byte("0123456789abcdef  matrspace-base-v0.3.0-amd64.tar\n" + base64.StdEncoding.EncodeToString(randomBytes(t, 16)) + "\n")
		file := filepath.Join(dir, "SHA256SUMS")
		writeFile(t, file, data)

		bundleJSON, der, err := sign.SignBlob(data, ours)
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, file+".sigstore.json", bundleJSON)
		writeFile(t, file+".sig", der)
		cosign.mustRun(nil, "verify-blob", "--key", oursPub, "--bundle", file+".sigstore.json", "--insecure-ignore-tlog=true", file)
		if _, _, err := cosign.run(nil, "verify-blob", "--key", strangerPub, "--bundle", file+".sigstore.json", "--insecure-ignore-tlog=true", file); err == nil {
			t.Fatal("cosign verify-blob with an unrelated key succeeded")
		}

		// cosign sign-blob → 平台的 VerifyBlob。
		cosign.mustRun([]string{"COSIGN_PASSWORD=" + string(oursPass)}, "sign-blob", "--key", oursKey, "--signing-config", sc,
			"--bundle", file+".cosign.sigstore.json", "--yes", file)
		cb, err := os.ReadFile(file + ".cosign.sigstore.json")
		if err != nil {
			t.Fatal(err)
		}
		br, err := sigverify.VerifyBlob(cb, data, sigverify.KeyMaterial(ours.Public()))
		if err != nil || !br.Verified {
			t.Fatalf("sigverify.VerifyBlob on cosign sign-blob output: %v\n%s", err, dump(br))
		}
		if _, err := sigverify.VerifyBlob(cb, append([]byte("x"), data...), sigverify.KeyMaterial(ours.Public())); err == nil {
			t.Fatal("cosign blob bundle verified against different content")
		}

		// 原始 DER 签名给 openssl 用（实现规格 §3.4）：openssl dgst -sha256 -verify <公钥> -signature SHA256SUMS.sig SHA256SUMS。
		openssl, err := exec.LookPath("openssl")
		if err != nil {
			t.Log("openssl not found; skipping the raw DER signature check")
			return
		}
		out, err := exec.Command(openssl, "dgst", "-sha256", "-verify", oursPub, "-signature", file+".sig", file).CombinedOutput()
		if err != nil || !strings.Contains(string(out), "Verified OK") {
			t.Fatalf("openssl dgst -verify: %v\n%s", err, out)
		}
	})
}

// checkCosignVerifyOutput 核对 cosign verify 的输出（JSON 数组，每个验过的签名一项）：至少一项，每一项都指向这个
// digest，类型是 cosign/sign/v1——说明 cosign 读的是平台写的 v3 bundle（DSSE 里的 in-toto 声明），不是别的签名形状。
func checkCosignVerifyOutput(t testing.TB, s subject, out string) {
	t.Helper()
	var items []struct {
		Critical struct {
			Image struct {
				Digest string `json:"docker-manifest-digest"`
			} `json:"image"`
			Type string `json:"type"`
		} `json:"critical"`
	}
	if err := json.Unmarshal([]byte(out), &items); err != nil || len(items) == 0 {
		t.Fatalf("%s: cosign verify output is not a non-empty JSON array (%v):\n%s", s.name, err, out)
	}
	for _, it := range items {
		if it.Critical.Image.Digest != s.desc.Digest.String() || it.Critical.Type != oci.CosignSignPredicateType {
			t.Fatalf("%s: cosign verify reported %s (%s), want %s (%s):\n%s", s.name, it.Critical.Image.Digest, it.Critical.Type,
				s.desc.Digest, oci.CosignSignPredicateType, out)
		}
	}
}
