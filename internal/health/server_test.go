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

package health

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

func get(t *testing.T, h http.Handler, path string) int {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec.Code
}

func TestHealthAndReadyChecks(t *testing.T) {
	s := New(Options{HealthAddr: Disabled, MetricsAddr: Disabled})
	h := s.HealthHandler()

	if code := get(t, h, HealthzPath); code != http.StatusOK {
		t.Fatalf("/healthz = %d，期望 200", code)
	}
	if code := get(t, h, HealthzPath+"/ping"); code != http.StatusOK {
		t.Fatalf("/healthz/ping = %d，期望 200", code)
	}

	ready := false
	if err := s.AddReadyzCheck("started", func(*http.Request) error {
		if !ready {
			return errors.New("not started")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if code := get(t, h, ReadyzPath); code != http.StatusInternalServerError {
		t.Fatalf("未就绪时 /readyz = %d，期望 500", code)
	}
	ready = true
	if code := get(t, h, ReadyzPath+"/started"); code != http.StatusOK {
		t.Fatalf("就绪后 /readyz/started = %d，期望 200", code)
	}
	if code := get(t, h, ReadyzPath+"/missing"); code != http.StatusNotFound {
		t.Fatalf("/readyz/missing = %d，期望 404", code)
	}
}

func TestAddCheckRejectsDuplicates(t *testing.T) {
	s := New(Options{})
	if err := s.AddHealthzCheck("ping", Ping); err == nil {
		t.Fatal("重复的检查名应当报错")
	}
	if err := s.AddReadyzCheck("", Ping); err == nil {
		t.Fatal("空的检查名应当报错")
	}
}

func TestMetricsHandler(t *testing.T) {
	reg := prometheus.NewRegistry()
	c := prometheus.NewCounter(prometheus.CounterOpts{Name: "matr_test_total", Help: "test"})
	reg.MustRegister(c)
	c.Inc()

	s := New(Options{Gatherer: reg})
	rec := httptest.NewRecorder()
	s.MetricsHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, MetricsPath, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("/metrics = %d，期望 200", rec.Code)
	}
	if body := rec.Body.String(); !strings.Contains(body, "matr_test_total 1") {
		t.Fatalf("/metrics 缺少测试指标：%s", body)
	}
}

func TestStartServesAndStops(t *testing.T) {
	addr := freeAddr(t)
	s := New(Options{HealthAddr: addr, MetricsAddr: addr})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Start(ctx) }()

	url := "http://" + addr + HealthzPath
	deadline := time.Now().Add(5 * time.Second)
	for {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		resp, err := http.DefaultClient.Do(req)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("服务器没有在 5 秒内就绪：%v", err)
		}
		time.Sleep(20 * time.Millisecond)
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

func TestStartBothDisabled(t *testing.T) {
	s := New(Options{HealthAddr: Disabled, MetricsAddr: Disabled})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Start(ctx); err != nil {
		t.Fatalf("两个地址都关闭时 Start 应在 ctx 取消后返回 nil，得到 %v", err)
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
