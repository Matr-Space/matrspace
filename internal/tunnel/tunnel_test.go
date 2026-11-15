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

package tunnel

import (
	"context"
	"errors"
	"fmt"
	"net"
	"testing"
)

func TestErrorsAreDistinct(t *testing.T) {
	errs := []error{ErrNoSession, ErrDialFailed, ErrSessionLost}
	for i, a := range errs {
		for j, b := range errs {
			if i != j && errors.Is(a, b) {
				t.Fatalf("%v 与 %v 不应相互匹配", a, b)
			}
		}
	}
	// 实现包装错误时，调用方仍能按类别判断。
	if wrapped := fmt.Errorf("cluster c-1: %w", ErrNoSession); !errors.Is(wrapped, ErrNoSession) {
		t.Fatal("包装后的 ErrNoSession 应能被 errors.Is 识别")
	}
}

func TestDialFunc(t *testing.T) {
	var got ClusterID
	var d Dialer = DialFunc(func(_ context.Context, id ClusterID) (net.Conn, error) {
		got = id
		return nil, ErrNoSession
	})
	if _, err := d.Dial(context.Background(), "c-1"); !errors.Is(err, ErrNoSession) {
		t.Fatalf("期望 ErrNoSession，得到 %v", err)
	}
	if got != "c-1" {
		t.Fatalf("DialFunc 没有收到集群 ID，得到 %q", got)
	}
}
