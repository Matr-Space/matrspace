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

package controllers_test

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"

	tenantv1alpha1 "matrspace.com/matrspace/api/tenant/v1alpha1"
	"matrspace.com/matrspace/internal/controllers"
	_ "matrspace.com/matrspace/internal/controllers/all"
	"matrspace.com/matrspace/internal/envtestutil"
)

// lockedBuffer 收集 Manager 的日志，测试失败时再打印。Manager 的协程可能在测试结束后还在写，
// 所以不直接写 t.Output()。
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// TestManagerStartsOnEnvtest 在 envtest（真实的 kube-apiserver 与 etcd）上启动 Manager：只安装
// 内核的 CRD（config/crd/bases；集群生命周期系统扩展的 CRD 不装，内核不依赖它们），注册各组控制器，
// 等缓存同步与 /readyz 通过，再创建一个 Workspace 并读回。
//
// envtest 资产只从本地取（envtestutil）：找不到时跳过，设了 MATR_REQUIRE_ENVTEST=1 时失败。
func TestManagerStartsOnEnvtest(t *testing.T) {
	if testing.Short() {
		t.Skip("-short：跳过 envtest 启动测试")
	}
	assets := envtestutil.Assets(t)

	logs := &lockedBuffer{}
	logf.SetLogger(zap.New(zap.UseDevMode(true), zap.WriteTo(logs)))
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("Manager 日志：\n%s", logs.String())
		}
	})

	env := &envtest.Environment{
		CRDDirectoryPaths:     []string{envtestutil.KernelCRDDir(t)},
		ErrorIfCRDPathMissing: true,
		BinaryAssetsDirectory: assets,
	}
	cfg, err := env.Start()
	if err != nil {
		t.Fatalf("启动 envtest 失败：%v", err)
	}
	t.Cleanup(func() {
		if err := env.Stop(); err != nil {
			t.Logf("停止 envtest 失败：%v", err)
		}
	})

	probeAddr := freeAddr(t)
	opts := controllers.DefaultOptions()
	opts.MetricsBindAddress = "0"
	opts.HealthProbeBindAddress = probeAddr
	mgr, err := controllers.NewManager(cfg, opts)
	if err != nil {
		t.Fatalf("NewManager 失败：%v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- mgr.Start(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("Manager 退出时返回错误：%v", err)
			}
		case <-time.After(30 * time.Second):
			t.Error("Manager 在 30 秒内没有退出")
		}
	})

	syncCtx, syncCancel := context.WithTimeout(ctx, time.Minute)
	defer syncCancel()
	if !mgr.GetCache().WaitForCacheSync(syncCtx) {
		t.Fatal("缓存没有在 1 分钟内同步")
	}

	waitReady(t, ctx, "http://"+probeAddr+"/readyz")

	ws := &tenantv1alpha1.Workspace{ObjectMeta: metav1.ObjectMeta{Name: "envtest-demo"}}
	if err := mgr.GetClient().Create(ctx, ws); err != nil {
		t.Fatalf("创建 Workspace 失败：%v", err)
	}
	var got tenantv1alpha1.Workspace
	deadline := time.Now().Add(10 * time.Second)
	for {
		err := mgr.GetClient().Get(ctx, types.NamespacedName{Name: ws.Name}, &got)
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("经 Manager 的缓存读不到刚创建的 Workspace：%v", err)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func waitReady(t *testing.T, ctx context.Context, url string) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return
			}
			err = fmt.Errorf("status %d", resp.StatusCode)
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s 没有在 30 秒内就绪：%v", url, err)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

func TestOptionsBindFlags(t *testing.T) {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	opts := controllers.DefaultOptions()
	opts.BindFlags(fs)
	if err := fs.Parse([]string{"--leader-elect", "--metrics-bind-address=0"}); err != nil {
		t.Fatal(err)
	}
	if !opts.LeaderElection || opts.MetricsBindAddress != "0" {
		t.Fatalf("参数没有生效：%+v", opts)
	}
	if opts.HealthProbeBindAddress != ":8081" || opts.LeaderElectionID != controllers.DefaultLeaderElectionID {
		t.Fatalf("默认值不对：%+v", opts)
	}
	if controllers.DefaultOptions().MetricsBindAddress != controllers.DefaultMetricsBindAddress {
		t.Fatalf("指标默认地址应为 %s", controllers.DefaultMetricsBindAddress)
	}
}
