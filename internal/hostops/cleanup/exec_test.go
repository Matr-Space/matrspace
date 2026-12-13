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

package cleanup

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestOSExecutor(t *testing.T) {
	ctx := context.Background()
	out, err := OSExecutor{}.Run(ctx, Command{Name: "sh", Args: []string{"-c", "echo out; echo err >&2"}})
	if err != nil || string(out.Stdout) != "out\n" || string(out.Stderr) != "err\n" {
		t.Errorf("Run = %q, %q, %v; stdout and stderr must stay apart", out.Stdout, out.Stderr, err)
	}
	out, err = OSExecutor{}.Run(ctx, Command{Name: "cat", Stdin: []byte("*filter\nCOMMIT\n")})
	if err != nil || string(out.Stdout) != "*filter\nCOMMIT\n" {
		t.Errorf("stdin: %q, %v", out.Stdout, err)
	}
	// 程序不存在（按名字在 hostPath 里找不到，或者绝对路径不存在）时，可选的工具按此跳过。
	for _, name := range []string{"matr-no-such-tool", "/nonexistent/matr-no-such-tool"} {
		if _, err := (OSExecutor{}).Run(ctx, Command{Name: name}); !notFound(err) {
			t.Errorf("Run(%s) = %v; want not found", name, err)
		}
	}
	c := Command{Name: "sh", Args: []string{"-c", "echo 'RTNETLINK answers: File exists' >&2; exit 2"}}
	out, err = OSExecutor{}.Run(ctx, c)
	if err == nil || notFound(err) {
		t.Fatalf("a failing command: %v", err)
	}
	if msg := commandError(c, out, err).Error(); !strings.Contains(msg, "RTNETLINK answers: File exists") || !strings.HasPrefix(msg, "sh -c") {
		t.Errorf("commandError = %q", msg)
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := (OSExecutor{}).Run(cctx, Command{Name: "sleep", Args: []string{"5"}}); err == nil || errors.Is(err, errOutputTooLarge) {
		t.Errorf("a canceled context: %v", err)
	}
}

func TestOutputBuffers(t *testing.T) {
	b := &limitBuffer{max: 4}
	_, _ = b.Write([]byte("abc"))
	_, _ = b.Write([]byte("def"))
	if b.buf.String() != "abcd" || !b.over {
		t.Errorf("limitBuffer = %q, over %v", b.buf.String(), b.over)
	}
	tb := &tailBuffer{max: 4}
	_, _ = tb.Write([]byte("abc"))
	_, _ = tb.Write([]byte("def"))
	if string(tb.buf) != "cdef" {
		t.Errorf("tailBuffer = %q", tb.buf)
	}
}
