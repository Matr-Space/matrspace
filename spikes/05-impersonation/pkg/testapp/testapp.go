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

// Package testapp 是 kubectl 工作流用例的目标工作负载：serve 在 8080 端口提供 HTTP 并每秒写一行日志；
// 其余参数原样回显，供 kubectl exec 调用。镜像 FROM scratch，不需要拉取任何基础镜像。
package testapp

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"
)

// Main 是 testapp 子命令。
func Main(ctx context.Context, args []string) error {
	if len(args) > 0 && args[0] == "serve" {
		go func() {
			for i := 0; ctx.Err() == nil; i++ {
				fmt.Printf("testapp tick %d\n", i)
				time.Sleep(time.Second)
			}
		}()
		http.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("testapp ok\n")) })
		srv := &http.Server{Addr: ":8080", ReadHeaderTimeout: 5 * time.Second}
		go func() { <-ctx.Done(); _ = srv.Close() }()
		return srv.ListenAndServe()
	}
	host, _ := os.Hostname()
	fmt.Printf("exec on %s: %s\n", host, strings.Join(args, " "))
	return nil
}
