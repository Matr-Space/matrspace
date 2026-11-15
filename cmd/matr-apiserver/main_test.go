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

package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestVersionFlag(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), []string{"--version"}, &stdout, &stderr); code != 0 {
		t.Fatalf("--version 的退出码是 %d，stderr：%s", code, stderr.String())
	}
	if out := stdout.String(); !strings.HasPrefix(out, binaryName+" ") {
		t.Fatalf("版本输出应以二进制名开头，得到 %q", out)
	}
}

func TestInvalidTLSFlags(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), []string{"--tls-cert-file=cert.pem"}, &stdout, &stderr); code == 0 {
		t.Fatal("只给证书不给私钥应返回非 0 退出码")
	}
}

// 没有证书、也没有显式的 --insecure-serve-plaintext 时拒绝启动。
func TestRefusesPlaintextByDefault(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), []string{"--health-probe-bind-address=0"}, &stdout, &stderr); code != 2 {
		t.Fatalf("默认取值应以 2 退出，得到 %d（stderr：%s）", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "--insecure-serve-plaintext") {
		t.Fatalf("错误信息应提示 --insecure-serve-plaintext，得到 %q", stderr.String())
	}
}
