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

package controllers

import (
	"bytes"
	"context"
	"sync"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"

	"matrspace.com/matrspace/internal/envtestutil"
	infrav1alpha1 "matrspace.com/matrspace/providers/host/api/v1alpha1"
)

// TestManagerStartsOnEnvtest 在 envtest 上启动 provider 的 Manager。provider 要读写内核的 ops 与
// cluster 两组（RFC 0004 §17.7 例外第 4、6 项），所以内核 CRD 与 provider 自己的 CRD 两处都装
// （开发期的安装顺序同 RFC 0004 §17.2 第 7 步：先内核，再 cluster-lifecycle）。
func TestManagerStartsOnEnvtest(t *testing.T) {
	if testing.Short() {
		t.Skip("-short：跳过 envtest 启动测试")
	}
	assets := envtestutil.Assets(t)
	// Manager 的协程可能在测试结束后还在写日志，所以写进带锁的缓冲，失败时再打印。
	logs := &lockedBuffer{}
	logf.SetLogger(zap.New(zap.UseDevMode(true), zap.WriteTo(logs)))
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("Manager 日志：\n%s", logs.String())
		}
	})

	env := &envtest.Environment{
		CRDDirectoryPaths:     []string{envtestutil.KernelCRDDir(t), envtestutil.ProviderCRDDir(t)},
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

	opts := DefaultOptions()
	opts.MetricsBindAddress = "0"
	opts.HealthProbeBindAddress = "0"
	mgr, err := NewManager(cfg, opts)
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

	host := &infrav1alpha1.Host{
		ObjectMeta: metav1.ObjectMeta{Name: "envtest-host"},
		Spec: infrav1alpha1.HostSpec{
			Hostname:  "envtest-host",
			Pool:      "envtest",
			Bootstrap: infrav1alpha1.HostBootstrap{Method: infrav1alpha1.BootstrapScript},
		},
	}
	if err := mgr.GetClient().Create(ctx, host); err != nil {
		t.Fatalf("创建 Host 失败：%v", err)
	}
	var got infrav1alpha1.Host
	deadline := time.Now().Add(10 * time.Second)
	for {
		err := mgr.GetClient().Get(ctx, types.NamespacedName{Name: host.Name}, &got)
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("经 Manager 的缓存读不到刚创建的 Host：%v", err)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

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
