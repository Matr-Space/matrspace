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
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"matrspace.com/matrspace/internal/pki"
)

// readyFixture 是一个假仓库加 WaitReady 的输入：htpasswd 里只有 matr-reader。
func readyFixture(t *testing.T) (*fakeRegistry, ReadyOptions, testCA) {
	t.Helper()
	ca := newTestCA(t)
	names, err := pki.ParseNames("registry.test", "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := pki.IssueLeaf(ca.server, pki.RegistryTemplate(names), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	htpasswd, err := Htpasswd([]Credential{{ReaderUser, pwReader}})
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "htpasswd"), htpasswd)
	writeFile(t, filepath.Join(dir, "ca.crt"), ca.rootPEM())
	writeFile(t, filepath.Join(dir, "reader.password"), []byte(pwReader+"\n"))
	reg := newFakeRegistry(t, leaf, filepath.Join(dir, "htpasswd"))
	port := strconv.Itoa(reg.port)
	return reg, ReadyOptions{
		Address:      "registry.test:" + port,
		DialAddress:  "127.0.0.1:" + port,
		CAFile:       filepath.Join(dir, "ca.crt"),
		Username:     ReaderUser,
		PasswordFile: filepath.Join(dir, "reader.password"),
		Attempts:     3,
		Interval:     5 * time.Millisecond,
	}, ca
}

// TestWaitReady：不带凭据 401、带凭据 200 才算就绪；证书按 Address 的主机核对、连接 DialAddress；不走代理。
func TestWaitReady(t *testing.T) {
	reg, o, _ := readyFixture(t)
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	if err := WaitReady(context.Background(), o); err != nil {
		t.Fatalf("WaitReady: %v", err)
	}
	if n := reg.requests.Load(); n != 2 {
		t.Errorf("requests = %d, want 2 (without and with credentials)", n)
	}
}

// TestWaitReadyRetries：前几次 503（还在启动）之后就绪。
func TestWaitReadyRetries(t *testing.T) {
	reg, o, _ := readyFixture(t)
	reg.unavailable.Store(2)
	o.Attempts = 5
	if err := WaitReady(context.Background(), o); err != nil {
		t.Fatalf("WaitReady: %v", err)
	}
}

func TestWaitReadyFailures(t *testing.T) {
	t.Run("wrong password", func(t *testing.T) {
		_, o, _ := readyFixture(t)
		writeFile(t, o.PasswordFile, []byte("not-the-reader-password-0123\n"))
		err := WaitReady(context.Background(), o)
		if err == nil || !strings.Contains(err.Error(), "status 401, want 200") || !strings.Contains(err.Error(), "after 3 attempts") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("open registry", func(t *testing.T) {
		reg, o, _ := readyFixture(t)
		reg.open.Store(true)
		err := WaitReady(context.Background(), o)
		if err == nil || !strings.Contains(err.Error(), "without credentials") || reg.requests.Load() != 1 {
			t.Fatalf("err = %v after %d requests", err, reg.requests.Load())
		}
	})
	t.Run("untrusted certificate", func(t *testing.T) {
		_, o, _ := readyFixture(t)
		other := newTestCA(t)
		writeFile(t, o.CAFile, other.rootPEM())
		if err := WaitReady(context.Background(), o); err == nil || !strings.Contains(err.Error(), "certificate") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("certificate does not cover the address", func(t *testing.T) {
		_, o, _ := readyFixture(t)
		o.Address = strings.Replace(o.Address, "registry.test", "other.test", 1)
		if err := WaitReady(context.Background(), o); err == nil || !strings.Contains(err.Error(), "other.test") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("nothing listening", func(t *testing.T) {
		reg, o, _ := readyFixture(t)
		reg.srv.Close()
		if err := WaitReady(context.Background(), o); err == nil || !strings.Contains(err.Error(), "not ready") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("canceled", func(t *testing.T) {
		reg, o, _ := readyFixture(t)
		reg.srv.Close()
		o.Attempts = 1000
		o.Interval = time.Hour
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		if err := WaitReady(ctx, o); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("bad inputs", func(t *testing.T) {
		_, o, _ := readyFixture(t)
		for name, mutate := range map[string]func(*ReadyOptions){
			"address":       func(o *ReadyOptions) { o.Address = "registry.test" },
			"dial address":  func(o *ReadyOptions) { o.DialAddress = "nope" },
			"missing CA":    func(o *ReadyOptions) { o.CAFile = filepath.Join(t.TempDir(), "none") },
			"missing pw":    func(o *ReadyOptions) { o.PasswordFile = filepath.Join(t.TempDir(), "none") },
			"CA not a cert": func(o *ReadyOptions) { o.CAFile = o.PasswordFile },
		} {
			bad := o
			mutate(&bad)
			if err := WaitReady(context.Background(), bad); err == nil {
				t.Errorf("%s: WaitReady accepted bad input", name)
			}
		}
	})
}

func TestMain(m *testing.M) {
	// 就绪检查不能走代理；测试里把代理变量清掉，免得开发机上的设置影响其他用例。
	for _, k := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy"} {
		_ = os.Unsetenv(k)
	}
	os.Exit(m.Run())
}
