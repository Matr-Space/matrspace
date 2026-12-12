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

package config_test

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"matrspace.com/matrspace/internal/hostagent/config"
	"matrspace.com/matrspace/internal/hostagent/inventory"
	"matrspace.com/matrspace/internal/supplychain/trust"
)

func valid() *config.Config {
	return &config.Config{
		Hub: config.Hub{
			URL:                "https://hub.example.com:9443",
			DialAddress:        "192.0.2.10:9443",
			IngressFingerprint: "sha256:" + strings.Repeat("ab", 32),
		},
		ExpectedManifestDigest: "sha256:" + strings.Repeat("c", 64),
		HostsEntries: []config.HostsEntry{
			{IP: "192.0.2.10", Names: []string{"hub.example.com", "registry.example.com"}},
			{IP: "fd00::20", Names: []string{"api.prod-1.example.com"}},
		},
	}
}

func TestSaveLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	want := valid()
	if err := config.Save(path, want); err != nil {
		t.Fatal(err)
	}
	got, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("读回的配置不同：%+v", got)
	}
	if st, err := os.Stat(path); err != nil || st.Mode().Perm() != config.FileMode {
		t.Fatalf("配置文件权限 %v, %v", st, err)
	}
	u, err := got.HubURL()
	if err != nil || u.Hostname() != "hub.example.com" || u.Port() != "9443" {
		t.Fatalf("HubURL = %v, %v", u, err)
	}
	// 最小配置：没有拨号地址与 hosts 条目。
	minimal := &config.Config{Hub: config.Hub{URL: "https://[fd00::1]", IngressFingerprint: want.Hub.IngressFingerprint},
		ExpectedManifestDigest: want.ExpectedManifestDigest}
	if err := config.Save(path, minimal); err != nil {
		t.Fatal(err)
	}
}

func TestValidate(t *testing.T) {
	restore := config.SetDevRootsAllowed(false)
	defer restore()
	for _, tc := range []struct {
		name   string
		mutate func(*config.Config)
	}{
		{"http", func(c *config.Config) { c.Hub.URL = "http://hub.example.com" }},
		{"带路径", func(c *config.Config) { c.Hub.URL = "https://hub.example.com/host/v1" }},
		{"带查询", func(c *config.Config) { c.Hub.URL = "https://hub.example.com/?x=1" }},
		{"带空查询", func(c *config.Config) { c.Hub.URL = "https://hub.example.com/?" }},
		{"带片段", func(c *config.Config) { c.Hub.URL = "https://hub.example.com/#a" }},
		{"带用户信息", func(c *config.Config) { c.Hub.URL = "https://u:p@hub.example.com" }},
		{"主机名大写", func(c *config.Config) { c.Hub.URL = "https://Hub.example.com" }},
		{"没有主机", func(c *config.Config) { c.Hub.URL = "https://" }},
		{"空端口", func(c *config.Config) { c.Hub.URL = "https://hub.example.com:" }},
		{"端口 0", func(c *config.Config) { c.Hub.URL = "https://hub.example.com:0" }},
		{"端口越界", func(c *config.Config) { c.Hub.URL = "https://hub.example.com:70000" }},
		{"端口有前导零", func(c *config.Config) { c.Hub.URL = "https://hub.example.com:0443" }},
		{"未指定地址", func(c *config.Config) { c.Hub.URL = "https://0.0.0.0" }},
		{"拨号地址是主机名", func(c *config.Config) { c.Hub.DialAddress = "hub.example.com:9443" }},
		{"拨号地址没有端口", func(c *config.Config) { c.Hub.DialAddress = "192.0.2.10" }},
		{"拨号端口 0", func(c *config.Config) { c.Hub.DialAddress = "192.0.2.10:0" }},
		{"拨号地址未指定", func(c *config.Config) { c.Hub.DialAddress = "0.0.0.0:9443" }},
		{"拨号地址不规范", func(c *config.Config) { c.Hub.DialAddress = "[fd00:0::1]:9443" }},
		{"指纹大写", func(c *config.Config) { c.Hub.IngressFingerprint = "sha256:" + strings.Repeat("AB", 32) }},
		{"指纹没有前缀", func(c *config.Config) { c.Hub.IngressFingerprint = strings.Repeat("ab", 32) }},
		{"指纹为空", func(c *config.Config) { c.Hub.IngressFingerprint = "" }},
		{"清单 digest 为空", func(c *config.Config) { c.ExpectedManifestDigest = "" }},
		{"清单 digest 不是 sha256", func(c *config.Config) { c.ExpectedManifestDigest = "sha512:" + strings.Repeat("c", 128) }},
		{"hosts 的 IP 无效", func(c *config.Config) { c.HostsEntries[0].IP = "192.0.2.300" }},
		{"hosts 的 IP 不规范", func(c *config.Config) { c.HostsEntries[1].IP = "fd00:0::20" }},
		{"hosts 名字大写", func(c *config.Config) { c.HostsEntries[0].Names[0] = "Hub.example.com" }},
		{"hosts 名字是 localhost", func(c *config.Config) { c.HostsEntries[0].Names[0] = "localhost" }},
		{"hosts 名字重复", func(c *config.Config) { c.HostsEntries[1].Names[0] = "hub.example.com" }},
		{"hosts 条目没有名字", func(c *config.Config) { c.HostsEntries[0].Names = nil }},
		{"hosts 条目过多", func(c *config.Config) {
			c.HostsEntries = nil
			for i := range 33 {
				c.HostsEntries = append(c.HostsEntries, config.HostsEntry{IP: "192.0.2.1", Names: []string{"h" + strings.Repeat("x", i) + ".example"}})
			}
		}},
		{"发布构建带开发根", func(c *config.Config) { c.DevTrustRoots = []string{"/etc/matr-hostagent/dev-root.pub"} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := valid()
			tc.mutate(c)
			if err := c.Validate(); !errors.Is(err, config.ErrInvalid) {
				t.Fatalf("应当无效：%v", err)
			}
			if _, err := config.Encode(c); err == nil {
				t.Fatal("无效的配置不应能编码")
			}
		})
	}
}

func TestDevTrustRoots(t *testing.T) {
	c := valid()
	c.DevTrustRoots = []string{"/etc/matr-hostagent/dev-root.pub"}
	restore := config.SetDevRootsAllowed(false)
	err := c.Validate()
	restore()
	if !errors.Is(err, trust.ErrDevRootsNotAllowed) {
		t.Fatalf("发布构建应以 ErrDevRootsNotAllowed 拒绝开发根：%v", err)
	}
	defer config.SetDevRootsAllowed(true)()
	if err := c.Validate(); err != nil {
		t.Fatalf("开发构建应接受开发根：%v", err)
	}
	c.DevTrustRoots = []string{"dev-root.pub"}
	if err := c.Validate(); !errors.Is(err, config.ErrInvalid) {
		t.Fatalf("相对路径应被拒绝：%v", err)
	}
}

func TestLoadRejects(t *testing.T) {
	dir := t.TempDir()
	good, err := config.Encode(valid())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := config.Load(filepath.Join(dir, "missing.json")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("缺失时应满足 fs.ErrNotExist：%v", err)
	}
	for _, tc := range []struct {
		name string
		data []byte
		mode fs.FileMode
	}{
		{"未知字段", bytes.Replace(good, []byte(`"hub": {`), []byte(`"hub": {"insecure": true,`), 1), 0o600},
		{"尾随内容", append(append([]byte{}, good...), "{}"...), 0o600},
		{"组可写", good, 0o660},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "config.json")
			if err := os.WriteFile(p, tc.data, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(p, tc.mode); err != nil {
				t.Fatal(err)
			}
			if _, err := config.Load(p); err == nil {
				t.Fatal("应被拒绝")
			}
		})
	}
}

// TestUpdate：N-04 修复追加 hosts 条目；改坏的结果不写回。
func TestUpdate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if _, err := config.Update(path, func(*config.Config) error { return nil }); err == nil {
		t.Fatal("配置不存在时 Update 应失败")
	}
	if err := config.Save(path, valid()); err != nil {
		t.Fatal(err)
	}
	got, err := config.Update(path, func(c *config.Config) error {
		c.HostsEntries = append(c.HostsEntries, config.HostsEntry{IP: "192.0.2.30", Names: []string{"registry.local.example"}})
		return nil
	})
	if err != nil || len(got.HostsEntries) != 3 {
		t.Fatalf("Update = %+v, %v", got, err)
	}
	before, _ := os.ReadFile(path)
	if _, err := config.Update(path, func(c *config.Config) error { c.Hub.URL = "http://x"; return nil }); !errors.Is(err, config.ErrInvalid) {
		t.Fatalf("改坏的配置应被拒绝：%v", err)
	}
	if after, _ := os.ReadFile(path); !bytes.Equal(before, after) {
		t.Fatal("失败的 Update 改写了配置")
	}
}

func TestLayout(t *testing.T) {
	l := config.DefaultLayout()
	for got, want := range map[string]string{
		l.ConfigFile:     "/etc/matr-hostagent/config.json",
		l.StateFile():    "/var/lib/matr-hostagent/state.json",
		l.ManifestFile(): "/var/lib/matr-hostagent/manifest.json",
		l.JournalDir():   "/var/lib/matr-hostagent/journal",
		l.IdentityDir():  "/var/lib/matr-hostagent/id",
		l.ArtifactsDir(): "/var/lib/matr-hostagent/artifacts",
		l.BinDir():       "/var/lib/matr-hostagent/bin",
	} {
		if got != want {
			t.Errorf("路径 %s，应为 %s（实现规格 lifecycle §9.1）", got, want)
		}
	}

	root := t.TempDir()
	u := l.Under(root)
	if u.StateFile() != filepath.Join(root, "/var/lib/matr-hostagent/state.json") {
		t.Fatalf("Under 之后 %s", u.StateFile())
	}
	if err := u.Ensure(); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{filepath.Dir(u.ConfigFile), u.DataDir, u.IdentityDir(), u.ArtifactsDir(), u.BinDir()} {
		st, err := os.Stat(d)
		if err != nil || !st.IsDir() || st.Mode().Perm() != 0o700 {
			t.Fatalf("%s：%v, %v", d, st, err)
		}
	}
	// 事先建好的 0755 的身份目录收紧到 0700（lifecycle §9.1），不照收。
	if err := os.Chmod(u.IdentityDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := u.Ensure(); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(u.IdentityDir()); err != nil || st.Mode().Perm() != 0o700 {
		t.Fatalf("身份目录 %v, %v，应收紧到 0700", st.Mode().Perm(), err)
	}
	if err := os.Chmod(u.IdentityDir(), 0o777); err != nil {
		t.Fatal(err)
	}
	if err := u.Ensure(); err == nil {
		t.Fatal("其他用户可写的身份目录应被拒绝")
	}
}

// TestLayoutMatchesInventory：安装清单对 agent 自己目录的保护用的是同一组路径——身份、状态与审计
// 不能登记成清理时要删的东西，也不能登记成 Agent（Retire 要保留审计与状态，lifecycle §9.7.7）；
// 二进制、单元与配置可以登记成 Agent，制品目录下可以登记已落盘的制品。
func TestLayoutMatchesInventory(t *testing.T) {
	l := config.DefaultLayout()
	for _, it := range []inventory.Item{
		{Kind: inventory.KindFile, Path: l.StateFile(), Category: inventory.NodeConfig, Op: "Reset#1"},
		{Kind: inventory.KindDir, Path: l.IdentityDir(), Category: inventory.StagedArtifact, Op: "Reset#1"},
		{Kind: inventory.KindDir, Path: l.JournalDir(), Category: inventory.KubeletData, Op: "Reset#1"},
		{Kind: inventory.KindFile, Path: l.ConfigFile, Category: inventory.PreflightFix, Op: "Remediate#1"},
		{Kind: inventory.KindDir, Path: config.PlatformConfigDir, Category: inventory.NodeConfig, Op: "ApplyNodeConfig#1"},
		{Kind: inventory.KindDir, Path: l.DataDir, Category: inventory.Agent, Op: "Install#0"},
		{Kind: inventory.KindDir, Path: l.JournalDir(), Category: inventory.Agent, Op: "Install#0"},
		{Kind: inventory.KindFile, Path: l.StateFile(), Category: inventory.Agent, Op: "Install#0"},
		{Kind: inventory.KindFile, Path: l.ManifestFile(), Category: inventory.Agent, Op: "Install#0"},
		{Kind: inventory.KindDir, Path: l.IdentityDir(), Category: inventory.Agent, Op: "Install#0"},
		{Kind: inventory.KindDir, Path: l.ArtifactsDir(), Category: inventory.Agent, Op: "Install#0"},
	} {
		if err := it.Validate(); !errors.Is(err, inventory.ErrInvalidItem) {
			t.Errorf("%s 不应能登记为 %s：%v", it.Path, it.Category, err)
		}
	}
	for _, it := range []inventory.Item{
		{Kind: inventory.KindDir, Path: l.BinDir(), Category: inventory.Agent, Op: "Install#0"},
		{Kind: inventory.KindFile, Path: filepath.Join(l.BinDir(), "matr-hostagent"), Category: inventory.Agent, Op: "Install#0"},
		{Kind: inventory.KindDir, Path: filepath.Dir(l.ConfigFile), Category: inventory.Agent, Op: "Install#0"},
		{Kind: inventory.KindFile, Path: l.ConfigFile, Category: inventory.Agent, Op: "Install#0"},
		{Kind: inventory.KindFile, Path: config.BinaryLink, Category: inventory.Agent, Op: "Install#0"},
		{Kind: inventory.KindFile, Path: config.UnitFile, Category: inventory.Agent, Op: "Install#0"},
		{Kind: inventory.KindSystemdUnit, Path: config.UnitName, Category: inventory.Agent, Op: "Install#0"},
		{Kind: inventory.KindDir, Path: filepath.Join(l.ArtifactsDir(), "sha256-abc"), Category: inventory.StagedArtifact, Op: "StageArtifacts#2"},
	} {
		if err := it.Validate(); err != nil {
			t.Errorf("%s 应能登记为 %s：%v", it.Path, it.Category, err)
		}
	}
}

// FuzzDecode：任意输入不 panic；解得出的配置满足规则，编码再解码不变。
func FuzzDecode(f *testing.F) {
	good, err := config.Encode(valid())
	if err != nil {
		f.Fatal(err)
	}
	f.Add(good)
	f.Add([]byte(`{"hub":{"url":"https://h","ingressFingerprint":""},"expectedManifestDigest":""}`))
	f.Add([]byte(`{"hub":{"url":"https://h:1/"}}`))
	f.Add([]byte(`null`))
	f.Fuzz(func(t *testing.T, data []byte) {
		c, err := config.Decode(data)
		if err != nil {
			return
		}
		u, err := c.HubURL()
		if err != nil || u.Scheme != "https" {
			t.Fatalf("解出的配置 hub 地址不对：%v, %v", u, err)
		}
		enc, err := config.Encode(c)
		if err != nil {
			t.Fatal(err)
		}
		again, err := config.Decode(enc)
		if err != nil || !reflect.DeepEqual(c, again) {
			t.Fatalf("编码再解码不一致：%v", err)
		}
	})
}
