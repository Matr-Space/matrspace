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

package component

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	"matrspace.com/matrspace/internal/delivery/helmx"
)

// loadValues 读 hub 上的 values Secret 并核对（实现规格 X3 §7.3 第 6 步）：
//   - 内容的 SHA-256 等于 spec.helm.valuesDigest，否则 ValuesDigestMismatch；
//   - 是 JSON 对象，平台块（matrspace 与 global.matrspace）完整且一致，matrspace.bundle 是本 Bundle；
//   - matrspace.imageRegistry 等于本集群仓库端点加 /images：hub 按 Cluster.spec.registry.endpoint（或 hub
//     仓库）注入，agent 按本地的 matr-registry 核对，两者不一致时 hub 一侧已经冻结该集群（决定 X3-D10）。
//     这里再核一次，hub 写错或被改时 PostRenderer 也不会放行指向别的仓库的镜像。
//
// 数字按 float64 解码，与 helm install -f values.json 相同（Helm 的 ReadValues 经 sigs.k8s.io/yaml 解码），
// chart 模板里的比较与运算因此与命令行安装时一致。
func (e *Engine) loadValues(ctx context.Context, req Request, bundle, endpoint string) (map[string]any, helmx.Platform, error) {
	data, err := e.o.Values(ctx, req.ValuesSecret)
	if err != nil {
		return nil, helmx.Platform{}, failDefault(ReasonValuesUnavailable, fmt.Errorf("read values secret %s: %w", req.ValuesSecret, err))
	}
	if len(data) > maxValuesSecretBytes {
		return nil, helmx.Platform{}, Fail(ReasonValuesInvalid, fmt.Errorf("values are %d bytes, more than %d", len(data), maxValuesSecretBytes))
	}
	sum := sha256.Sum256(data)
	if got := "sha256:" + hex.EncodeToString(sum[:]); got != req.ValuesDigest {
		return nil, helmx.Platform{}, Fail(ReasonValuesDigestMismatch, fmt.Errorf("values secret %s has digest %s, the bundle deployment expects %s", req.ValuesSecret, got, req.ValuesDigest))
	}
	vals, err := decodeValuesJSON(data)
	if err != nil {
		return nil, helmx.Platform{}, Fail(ReasonValuesInvalid, err)
	}
	p, err := helmx.ParsePlatform(vals)
	if err != nil {
		return nil, helmx.Platform{}, Fail(ReasonValuesInvalid, err)
	}
	if p.Bundle != bundle {
		return nil, helmx.Platform{}, Fail(ReasonValuesInvalid, fmt.Errorf("values %s.bundle is %q, not %q", helmx.ValuesKey, p.Bundle, bundle))
	}
	if want := helmx.ImageRegistry(endpoint); p.ImageRegistry != want {
		return nil, helmx.Platform{}, Fail(ReasonValuesInvalid, fmt.Errorf("values %s.imageRegistry is %q, but this cluster pulls from %q", helmx.ValuesKey, p.ImageRegistry, want))
	}
	return vals, p, nil
}

// decodeValuesJSON 把 values.json 解码成对象。
func decodeValuesJSON(data []byte) (map[string]any, error) {
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		return nil, fmt.Errorf("values are not valid JSON: %w", err)
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New("values are not a JSON object")
	}
	return m, nil
}
