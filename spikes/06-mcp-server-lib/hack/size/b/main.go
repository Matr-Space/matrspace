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

// 接法 B（只取工具实现）：只链接 adapter（上游 core 工具集），供 hack/deps.sh 比较。不运行。
package main

import (
	"context"
	"os"

	"matrspace.com/matrspace/spikes/06-mcp-server-lib/adapter"
)

func main() {
	if len(os.Args) < 2 {
		return
	}
	ctx := context.Background()
	cfg, _ := adapter.SpikeConfig(ctx, "")
	p, _ := adapter.NewProvider(cfg)
	_, _, _ = adapter.NewOwnHandler(ctx, cfg, p, nil, &adapter.Confirmer{})
}
