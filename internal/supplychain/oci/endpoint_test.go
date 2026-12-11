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

package oci_test

import (
	"context"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oras.land/oras-go/v2/errdef"
	"oras.land/oras-go/v2/registry/remote/auth"

	"matrspace.com/matrspace/internal/supplychain/oci"
	"matrspace.com/matrspace/internal/supplychain/oci/ocitest"
)

func TestParseEndpoint(t *testing.T) {
	layoutDir := t.TempDir()
	if _, err := oci.NewLayout(layoutDir, true); err != nil {
		t.Fatal(err)
	}
	pkgDir := t.TempDir()
	if _, err := oci.NewLayout(filepath.Join(pkgDir, "oci"), true); err != nil {
		t.Fatal(err)
	}
	plainDir := t.TempDir()
	missing := filepath.Join(t.TempDir(), "nope")
	pw := filepath.Join(t.TempDir(), "pw")
	if err := os.WriteFile(pw, []byte("s3cret\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name       string
		in         string
		opts       oci.EndpointOptions
		wantErr    string
		wantLayout string
		wantReg    string
		wantPrefix string
	}{
		{name: "layout", in: oci.LayoutScheme + layoutDir, wantLayout: layoutDir},
		{name: "layout missing", in: oci.LayoutScheme + missing, wantErr: "not an OCI layout"},
		{name: "layout created", in: oci.LayoutScheme + missing, opts: oci.EndpointOptions{CreateLayout: true}, wantLayout: missing},
		{name: "package dir", in: pkgDir, wantLayout: filepath.Join(pkgDir, "oci")},
		{name: "dir without oci", in: plainDir, wantErr: "not a package"},
		{name: "registry with prefix", in: "registry.example.test:5000/matrspace", wantReg: "registry.example.test:5000", wantPrefix: "matrspace"},
		{name: "registry nested prefix", in: "localhost:5001/team/mirror/", wantReg: "localhost:5001", wantPrefix: "team/mirror"},
		{name: "registry without prefix", in: "registry.example.test", wantReg: "registry.example.test"},
		{name: "uppercase prefix", in: "registry.example.test/MatrSpace", wantErr: "invalid repository prefix"},
		{name: "bad host", in: "bad host/x", wantErr: "neither a package directory"},
		{name: "empty", in: "", wantErr: "empty endpoint"},
		{name: "user without password", in: "r.example.test/p", opts: oci.EndpointOptions{Username: "u"}, wantErr: "without a password file"},
		{name: "password without user", in: "r.example.test/p", opts: oci.EndpointOptions{PasswordFile: pw}, wantErr: "without a username"},
		{name: "user and docker config", in: "r.example.test/p", opts: oci.EndpointOptions{Username: "u", PasswordFile: pw, DockerConfig: pw}, wantErr: "mutually exclusive"},
		{name: "user and password", in: "r.example.test/p", opts: oci.EndpointOptions{Username: "u", PasswordFile: pw}, wantReg: "r.example.test", wantPrefix: "p"},
		{name: "bad CA file", in: "r.example.test/p", opts: oci.EndpointOptions{CAFile: pw}, wantErr: "no certificate"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ep, err := oci.ParseEndpoint(tc.in, tc.opts)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("ParseEndpoint(%q) error = %v, want %q", tc.in, err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseEndpoint(%q): %v", tc.in, err)
			}
			if ep.Layout != tc.wantLayout || ep.Registry != tc.wantReg || ep.Prefix != tc.wantPrefix {
				t.Fatalf("ParseEndpoint(%q) = layout %q registry %q prefix %q", tc.in, ep.Layout, ep.Registry, ep.Prefix)
			}
			if ep.IsLayout() != (tc.wantLayout != "") {
				t.Fatalf("IsLayout() = %v", ep.IsLayout())
			}
			// String 的结果可以再解析回同一个端点。
			again, err := oci.ParseEndpoint(ep.String(), tc.opts)
			if err != nil || again.String() != ep.String() {
				t.Fatalf("round trip of %q: %v %q", ep.String(), err, again.String())
			}
		})
	}
}

func TestRepoPath(t *testing.T) {
	reg := ocitest.NewRegistry(t, true)
	ep := reg.Endpoint(t, "matrspace")
	if got := ep.RepoPath("images/registry.k8s.io/pause"); got != "matrspace/images/registry.k8s.io/pause" {
		t.Fatalf("RepoPath = %q", got)
	}
	if got := ep.RepoRef("release/manifest"); got != reg.Host+"/matrspace/release/manifest" {
		t.Fatalf("RepoRef = %q", got)
	}
	lay := ocitest.NewLayout(t)
	if got := lay.RepoPath("release/manifest"); got != "release/manifest" {
		t.Fatalf("layout RepoPath = %q", got)
	}
}

func TestUninitializedEndpoint(t *testing.T) {
	var ep oci.Endpoint
	if _, err := ep.Repo("x"); !errors.Is(err, oci.ErrEndpointNotInitialized) {
		t.Fatalf("Repo on zero Endpoint: %v", err)
	}
	if _, err := ep.Discover(context.Background(), "x", ocitestManifestDesc()); !errors.Is(err, oci.ErrEndpointNotInitialized) {
		t.Fatalf("Discover on zero Endpoint: %v", err)
	}
}

// 一个 layout 里的各个 repo 共用内容、标签互不可见。
func TestLayoutRepoIsolation(t *testing.T) {
	ctx := context.Background()
	ep := ocitest.NewLayout(t)
	a, err := ep.Repo("ext/a")
	if err != nil {
		t.Fatal(err)
	}
	b, err := ep.Repo("ext/a/b")
	if err != nil {
		t.Fatal(err)
	}
	da, err := ocitest.BuildExtension(ctx, a, ocitest.ExtensionOptions{Name: "a", Version: "1.0.0"})
	if err != nil {
		t.Fatal(err)
	}
	db, err := ocitest.BuildExtension(ctx, b, ocitest.ExtensionOptions{Name: "b", Version: "2.0.0"})
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Tag(ctx, da, "shared"); err != nil {
		t.Fatal(err)
	}

	tagsA, err := oci.Tags(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	tagsB, err := oci.Tags(ctx, b)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(tagsA, ",") != "1.0.0" || strings.Join(tagsB, ",") != "2.0.0,shared" {
		t.Fatalf("tags: a=%v b=%v", tagsA, tagsB)
	}
	if _, err := a.Resolve(ctx, "2.0.0"); !errors.Is(err, errdef.ErrNotFound) {
		t.Fatalf("tag of another repo resolved in a: %v", err)
	}
	// 按 digest 解析不分 repo：内容是共用的。
	if got, err := a.Resolve(ctx, db.Digest.String()); err != nil || got.Digest != db.Digest {
		t.Fatalf("resolve digest across repos: %v %v", got.Digest, err)
	}
	if err := a.Tag(ctx, da, "a:b"); !errors.Is(err, errdef.ErrInvalidReference) {
		t.Fatalf("tag with colon: %v", err)
	}
	if _, err := ep.Repo("bad:name"); err == nil {
		t.Fatal("repo name with colon accepted")
	}

	// 重新打开同一个目录：标签与 referrer 都还在（index.json 里）。
	again, err := oci.NewLayout(ep.Layout, false)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := again.Resolve(ctx, "ext/a/b", "shared"); err != nil || got.Digest != da.Digest {
		t.Fatalf("after reopen: %v %v", got.Digest, err)
	}
}

func TestTagsFiltersFallbackTags(t *testing.T) {
	ctx := context.Background()
	ep := ocitest.NewLayout(t)
	r, err := ep.Repo("ext/widgets")
	if err != nil {
		t.Fatal(err)
	}
	d, err := ocitest.BuildExtension(ctx, r, ocitest.ExtensionOptions{Name: "widgets", Version: "0.6.0"})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Tag(ctx, d, oci.FallbackTagFor(d.Digest)); err != nil {
		t.Fatal(err)
	}
	tags, err := oci.Tags(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(tags, ",") != "0.6.0" {
		t.Fatalf("Tags = %v, want only 0.6.0", tags)
	}
	for tag, want := range map[string]bool{
		oci.FallbackTagFor(d.Digest):        true,
		"sha256-abc":                        false,
		"0.6.0":                             false,
		"sha512-" + strings.Repeat("0", 64): false,
	} {
		if got := oci.FallbackTagRE.MatchString(tag); got != want {
			t.Errorf("FallbackTagRE(%q) = %v", tag, got)
		}
	}
}

// 带 TLS 与 basic 认证的仓库：CA 用文件或程序内的池给出，凭据用口令文件、docker config 或函数给出；
// 缺 CA、口令错时报错而不是退回明文或匿名。User-Agent 默认带版本。
func TestRegistryTLSAndCredentials(t *testing.T) {
	ctx := context.Background()
	reg := ocitest.NewRegistryWithOptions(t, ocitest.RegistryOptions{ReferrersAPI: true, TLS: true, Username: "matr-import", Password: "s3cret"})
	dir := t.TempDir()
	pw := filepath.Join(dir, "pw")
	if err := os.WriteFile(pw, []byte("s3cret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	badPW := filepath.Join(dir, "bad")
	if err := os.WriteFile(badPW, []byte("nope"), 0o600); err != nil {
		t.Fatal(err)
	}
	dockerConfig := filepath.Join(dir, "config.json")
	authB64 := base64.StdEncoding.EncodeToString([]byte("matr-import:s3cret"))
	if err := os.WriteFile(dockerConfig, []byte(`{"auths":{"`+reg.Host+`":{"auth":"`+authB64+`"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	caPEM, err := os.ReadFile(reg.CAFile)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(caPEM)
	cred := func(_ context.Context, host string) (auth.Credential, error) {
		if host != reg.Host {
			return auth.EmptyCredential, nil
		}
		return auth.Credential{Username: "matr-import", Password: "s3cret"}, nil
	}

	cases := []struct {
		name    string
		opts    oci.EndpointOptions
		wantErr string
	}{
		{name: "CA file and password file", opts: oci.EndpointOptions{CAFile: reg.CAFile, Username: "matr-import", PasswordFile: pw}},
		{name: "CA pool and docker config", opts: oci.EndpointOptions{RootCAs: pool, DockerConfig: dockerConfig}},
		{name: "credential function", opts: oci.EndpointOptions{CAFile: reg.CAFile, Credential: cred}},
		{name: "no CA", opts: oci.EndpointOptions{Username: "matr-import", PasswordFile: pw}, wantErr: "certificate"},
		{name: "wrong password", opts: oci.EndpointOptions{CAFile: reg.CAFile, Username: "matr-import", PasswordFile: badPW}, wantErr: "401"},
		{name: "anonymous", opts: oci.EndpointOptions{CAFile: reg.CAFile}, wantErr: "credential not found"},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ep, err := oci.NewRegistry(reg.Host, "matrspace", tc.opts)
			if err != nil {
				t.Fatal(err)
			}
			r, err := ep.Repo("docs")
			if err != nil {
				t.Fatal(err)
			}
			d, err := oci.PushArtifact(ctx, r, oci.ArtifactTypeDocs,
				[]oci.Layer{{MediaType: oci.MediaTypeDocsLayer, Data: []byte(tc.name)}}, nil, nil)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("push: %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("push: %v", err)
			}
			tag := fmt.Sprintf("v%d", i)
			if err := r.Tag(ctx, d, tag); err != nil {
				t.Fatal(err)
			}
			if got, err := ep.Resolve(ctx, "docs", tag); err != nil || got.Digest != d.Digest {
				t.Fatalf("resolve: %v %v", got.Digest, err)
			}
		})
	}
	for _, ua := range reg.UserAgents() {
		if !strings.HasPrefix(ua, "matrspace/") {
			t.Fatalf("User-Agent %q does not start with matrspace/", ua)
		}
	}

	for name, o := range map[string]oci.EndpointOptions{
		"CA file and pool":         {CAFile: reg.CAFile, RootCAs: pool},
		"function and docker file": {Credential: cred, DockerConfig: dockerConfig},
		"function and username":    {Credential: cred, Username: "u", PasswordFile: pw},
		"password file, function":  {Credential: cred, PasswordFile: pw},
	} {
		if _, err := oci.NewRegistry(reg.Host, "p", o); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
