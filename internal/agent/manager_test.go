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

package agent

import (
	"context"
	"errors"
	"flag"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-logr/logr"

	"matrspace.com/matrspace/internal/agent/endpoint"
	"matrspace.com/matrspace/internal/health"
	"matrspace.com/matrspace/internal/tunnel/local"
)

type failingModule struct{ err error }

func (failingModule) Name() string                  { return "failing" }
func (f failingModule) Start(context.Context) error { return f.err }

func disabledOptions() Options {
	o := DefaultOptions()
	o.HealthAddr, o.MetricsAddr = health.Disabled, health.Disabled
	return o
}

// TestBindFlagsAcceptsChartArgs 确认 charts/matr-agent 的 Deployment 传入的参数都能解析：
// 二进制拒绝未知参数，参数对不上时 Pod 启动即退出。
func TestBindFlagsAcceptsChartArgs(t *testing.T) {
	o := DefaultOptions()
	fs := flag.NewFlagSet("matr-agent", flag.ContinueOnError)
	o.BindFlags(fs)
	args := []string{
		"--health-probe-bind-address=:8081",
		"--metrics-bind-address=:8080",
		"--leader-elect=true",
		"--privilege-profile=Restricted",
		"--hub-address=https://hub.example.internal:30443",
		"--enrollment-token-file=/etc/matrspace/enrollment/token",
		"--hub-ca-file=/etc/matrspace/hub-ca/ca.crt",
	}
	if err := fs.Parse(args); err != nil {
		t.Fatalf("chart 传入的参数应能解析：%v", err)
	}
	if !o.LeaderElection || o.PrivilegeProfile != PrivilegeProfileRestricted ||
		o.HubAddress != "https://hub.example.internal:30443" || o.EnrollmentTokenFile != "/etc/matrspace/enrollment/token" ||
		o.HubCAFile != "/etc/matrspace/hub-ca/ca.crt" {
		t.Fatalf("参数没有写进 Options：%+v", o)
	}
	if err := o.Validate(); err != nil {
		t.Fatalf("合法的参数不应报错：%v", err)
	}
}

func TestValidate(t *testing.T) {
	cases := []struct {
		name    string
		mutate  func(*Options)
		wantErr bool
	}{
		{name: "默认值", mutate: func(*Options) {}},
		{name: "受限档", mutate: func(o *Options) { o.PrivilegeProfile = PrivilegeProfileRestricted }},
		{name: "未知档位", mutate: func(o *Options) { o.PrivilegeProfile = "Admin" }, wantErr: true},
		{name: "空档位", mutate: func(o *Options) { o.PrivilegeProfile = "" }, wantErr: true},
		{name: "https 地址", mutate: func(o *Options) { o.HubAddress = "https://10.0.0.1:30443" }},
		{name: "明文地址", mutate: func(o *Options) { o.HubAddress = "http://hub.example.internal" }, wantErr: true},
		{name: "没有主机", mutate: func(o *Options) { o.HubAddress = "https://" }, wantErr: true},
		{name: "只有 CA 没有地址", mutate: func(o *Options) { o.HubCAFile = "ca.crt" }, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			o := disabledOptions()
			tc.mutate(&o)
			err := o.Validate()
			if (err != nil) != tc.wantErr {
				t.Fatalf("Validate() = %v，期望出错：%v", err, tc.wantErr)
			}
			if _, mErr := NewManager(o, logr.Discard(), Dependencies{}); (mErr != nil) != tc.wantErr {
				t.Fatalf("NewManager 应与 Validate 一致，得到 %v", mErr)
			}
		})
	}
}

func TestHubCAFile(t *testing.T) {
	o := disabledOptions()
	o.HubAddress = "https://127.0.0.1:30443"
	o.HubCAFile = filepath.Join(t.TempDir(), "missing.crt")
	if _, err := NewManager(o, logr.Discard(), Dependencies{}); err == nil {
		t.Fatal("CA 文件不存在时应当报错")
	}
	bad := filepath.Join(t.TempDir(), "bad.crt")
	if err := os.WriteFile(bad, []byte("not pem"), 0o600); err != nil {
		t.Fatal(err)
	}
	o.HubCAFile = bad
	if _, err := NewManager(o, logr.Discard(), Dependencies{}); err == nil {
		t.Fatal("CA 文件里没有证书时应当报错")
	}
}

func TestManagerRunsDefaultModulesUntilCancel(t *testing.T) {
	m, err := NewManager(disabledOptions(), logr.Discard(), Dependencies{})
	if err != nil {
		t.Fatal(err)
	}
	if got := len(m.modules); got != 4 {
		t.Fatalf("默认应有 4 个子模块，得到 %d", got)
	}

	ready := func() int {
		rec := httptest.NewRecorder()
		m.Health().HealthHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, health.ReadyzPath, nil))
		return rec.Code
	}
	if code := ready(); code == http.StatusOK {
		t.Fatal("启动前 /readyz 不应通过")
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- m.Start(ctx) }()

	deadline := time.Now().Add(5 * time.Second)
	for ready() != http.StatusOK {
		if time.Now().After(deadline) {
			t.Fatal("启动后 /readyz 没有在 5 秒内通过")
		}
		time.Sleep(10 * time.Millisecond)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Start 返回错误：%v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ctx 取消后 Start 没有返回")
	}
}

func TestManagerStopsOnModuleError(t *testing.T) {
	boom := errors.New("boom")
	m, err := NewManager(disabledOptions(), logr.Discard(), Dependencies{Modules: []Module{failingModule{err: boom}, DefaultModules()[0]}})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-startAsync(m):
		if !errors.Is(err, boom) {
			t.Fatalf("子模块出错时 Start 应返回该错误，得到 %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("子模块出错后 Start 没有返回")
	}
}

func TestDuplicateModules(t *testing.T) {
	mods := DefaultModules()
	if _, err := NewManager(disabledOptions(), logr.Discard(), Dependencies{Modules: []Module{mods[0], mods[0]}}); err == nil {
		t.Fatal("重名的子模块应当报错")
	}
}

// TestEndpointReachableThroughLocalTunnel 在一个进程里跑通网关到 agent 的路径：Manager 把 agent 端点
// 交给本地隧道（单集群模式的实现，RFC 0002 §13.1），网关一侧按集群 ID 拨号后访问 /healthz 与 /k8s。
func TestEndpointReachableThroughLocalTunnel(t *testing.T) {
	tun := local.New("c-hub")
	m, err := NewManager(disabledOptions(), logr.Discard(), Dependencies{Connector: tun})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- m.Start(ctx) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Start 返回错误：%v", err)
		}
	}()

	deadline := time.Now().Add(5 * time.Second)
	for !tun.Connected("c-hub") {
		if time.Now().After(deadline) {
			t.Fatal("隧道会话没有在 5 秒内建立")
		}
		time.Sleep(10 * time.Millisecond)
	}
	c := &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) { return tun.Dial(ctx, "c-hub") },
	}}
	for path, want := range map[string]int{endpoint.HealthzPath: http.StatusOK, "/k8s/api/v1/pods": http.StatusNotImplemented} {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://agent"+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := c.Do(req)
		if err != nil {
			t.Fatalf("%s：%v", path, err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != want {
			t.Fatalf("%s = %d，期望 %d", path, resp.StatusCode, want)
		}
	}
}

func startAsync(m *Manager) <-chan error {
	ch := make(chan error, 1)
	go func() { ch <- m.Start(context.Background()) }()
	return ch
}
