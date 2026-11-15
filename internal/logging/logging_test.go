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

package logging

import (
	"bytes"
	"flag"
	"strings"
	"testing"
)

func TestBindFlagsAndNew(t *testing.T) {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	opts := NewOptions()
	opts.BindFlags(fs)
	if err := fs.Parse([]string{"--zap-devel=false", "--zap-log-level=debug"}); err != nil {
		t.Fatalf("解析日志参数失败：%v", err)
	}

	var buf bytes.Buffer
	opts.DestWriter = &buf
	log := New(opts)
	log.V(1).Info("debug message", "key", "value")

	out := buf.String()
	if !strings.Contains(out, "debug message") || !strings.Contains(out, `"key":"value"`) {
		t.Fatalf("debug 级别的日志没有按 JSON 输出：%q", out)
	}
}

func TestNewWithNilOptions(t *testing.T) {
	if log := New(nil); log.GetSink() == nil {
		t.Fatal("New(nil) 应返回可用的 logger")
	}
}
