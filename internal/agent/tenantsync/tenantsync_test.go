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

package tenantsync

import (
	"context"
	"testing"
)

func TestNoop(t *testing.T) {
	var s Syncer = Noop{}
	if s.Name() != Name {
		t.Fatalf("Name() = %q，期望 %q", s.Name(), Name)
	}
	if ns := s.NamespacesForGroups([]string{"matr:workspace:demo:admin"}); len(ns) != 0 {
		t.Fatalf("空实现不应给出候选命名空间，得到 %v", ns)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Start(ctx); err != nil {
		t.Fatalf("Start 返回错误：%v", err)
	}
}
