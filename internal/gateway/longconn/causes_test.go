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

package longconn

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"unicode/utf8"
)

// 关闭码与原因文本是线格式（长连接规格 §5）：控制台按关闭码提示用户，改了要同步。
func TestCauses(t *testing.T) {
	cases := []struct {
		err   error
		code  uint16
		text  string
		label string
	}{
		{ErrMaxConnectionAge, 4001, "max connection age reached", "max_age"},
		{ErrIdleTimeout, 4002, "idle timeout", "idle"},
		{ErrSessionRevoked, 4003, "session revoked", "session_revoked"},
		{ErrUserDisabled, 4003, "user disabled", "user_disabled"},
		{ErrGroupsChanged, 4003, "group membership changed", "groups_changed"},
		{ErrTunnelLost, 4004, "cluster disconnected", "tunnel_lost"},
		{ErrShutdown, 1001, "server shutting down", "shutdown"},
	}
	labels := map[string]bool{}
	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			code, text, ok := CloseCodeOf(fmt.Errorf("wrapped: %w", tc.err))
			if !ok || code != tc.code || text != tc.text {
				t.Fatalf("CloseCodeOf = %d %q %v，期望 %d %q", code, text, ok, tc.code, tc.text)
			}
			// RFC 6455 §5.5：控制帧载荷不超过 125 字节，关闭码占 2 字节；原因文本必须是 UTF-8。
			if len(text) > 123 || !utf8.ValidString(text) {
				t.Fatalf("原因文本 %q 不合 RFC 6455", text)
			}
			ctx, cancel := context.WithCancelCause(context.Background())
			cancel(tc.err)
			if got := reasonOf(ctx); got != tc.label {
				t.Fatalf("reasonOf = %q，期望 %q", got, tc.label)
			}
			f := closeFrame(code, text)
			want := append([]byte{0x88, byte(2 + len(text)), byte(code >> 8), byte(code & 0xff)}, text...)
			if string(f) != string(want) {
				t.Fatalf("关闭帧 %x，期望 %x", f, want)
			}
			// 自己编出的关闭帧扫描器认得：完整、停在边界、是关闭帧。
			var s frameScanner
			if n := s.Feed(f); n != 0 || !s.AtBoundary() || !s.CloseSeen() {
				t.Fatalf("扫描关闭帧：data=%d boundary=%v close=%v", n, s.AtBoundary(), s.CloseSeen())
			}
		})
		if labels[tc.label] {
			t.Fatalf("指标标签 %q 重复", tc.label)
		}
		labels[tc.label] = true
	}
}

func TestCloseCodeOfOtherErrors(t *testing.T) {
	for _, err := range []error{nil, context.Canceled, context.DeadlineExceeded, ErrTooManyConnections, errors.New("x")} {
		if _, _, ok := CloseCodeOf(err); ok {
			t.Errorf("CloseCodeOf(%v) 不应认作本包的原因", err)
		}
	}
}

func TestReasonOf(t *testing.T) {
	if got := reasonOf(context.Background()); got != reasonCompleted {
		t.Fatalf("未结束的上下文：%q", got)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := reasonOf(ctx); got != reasonCanceled {
		t.Fatalf("上层取消：%q", got)
	}
}
