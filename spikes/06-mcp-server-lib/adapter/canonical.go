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

package adapter

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	segjson "github.com/segmentio/encoding/json"
)

// 接法 A 里 Shim 与 SDK 各解析一次请求体。两边看到的工具名、参数、方法必须相同，否则确认绑定的
// 与实际执行的可能是两个调用（复核 r06-02）。这里的做法：
//
//  1. strictDecode 严格解析：任何对象里有重复键即拒绝；协议定义的对象（信封、params、_meta、
//     参数的顶层等）里有只差大小写的键、或与已知字段只差大小写的键，也拒绝；不接受批量与尾随数据。
//  2. 把解析结果重新编码成规范的 JSON，交给 SDK 的就是这份字节，原请求体不再往下传。
//  3. Shim 解析规范字节时用与 SDK 相同的解码器与选项（segmentio，字段名大小写敏感）。
//
// 于是 SDK 能看到的只有 Shim 已经看到的东西。

// ErrNonCanonical 表示请求体不是可以无歧义解析的单条 JSON-RPC 消息。
var ErrNonCanonical = errors.New("matr-mcp: request body is not canonical JSON")

const (
	maxDepth        = 64
	maxFoldKeys     = 256
	argumentsPrefix = "params/arguments"
)

// knownKeys 是协议定义的字段名，按对象所在路径给出。与它们只差大小写的键会被 encoding/json 一类
// 大小写不敏感的解码器当成同一个字段，所以拒绝。
var knownKeys = map[string][]string{
	"":             {"jsonrpc", "id", "method", "params", "result", "error"},
	"params":       {"name", "arguments", "_meta", "inputResponses", "requestState", "cursor"},
	"params/_meta": {"io.modelcontextprotocol/protocolVersion", "io.modelcontextprotocol/clientCapabilities", "progressToken"},
}

// foldChecked 决定一个对象是否要做“只差大小写的键”检查。参数顶层（工具的参数名）要查；参数里更深的
// 对象（例如标签）与确认结果的 content 里，大小写不同的键可以是合法的不同键，只查完全重复。
func foldChecked(path []string) bool {
	if len(path) >= 3 && path[0] == "params" && path[1] == "arguments" {
		return false
	}
	if len(path) >= 4 && path[0] == "params" && path[1] == "inputResponses" && path[3] == "content" {
		return false
	}
	return true
}

// strictDecode 解析一个完整的 JSON 值。base 是这个值在消息里的路径（解析整条消息时为空）。
func strictDecode(data []byte, base []string) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	v, err := strictValue(dec, base, 0)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNonCanonical, err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, fmt.Errorf("%w: trailing data after the JSON value", ErrNonCanonical)
	}
	return v, nil
}

func strictValue(dec *json.Decoder, path []string, depth int) (any, error) {
	if depth > maxDepth {
		return nil, fmt.Errorf("nesting deeper than %d", maxDepth)
	}
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	d, ok := tok.(json.Delim)
	if !ok {
		return tok, nil // string、json.Number、bool、nil
	}
	switch d {
	case '{':
		obj := map[string]any{}
		fold := foldChecked(path)
		known := knownKeys[strings.Join(path, "/")]
		var keys []string
		for dec.More() {
			kt, err := dec.Token()
			if err != nil {
				return nil, err
			}
			k := kt.(string)
			where := "/" + strings.Join(append(slices.Clone(path), k), "/")
			if _, dup := obj[k]; dup {
				return nil, fmt.Errorf("duplicate key %s", where)
			}
			if fold {
				if len(keys) >= maxFoldKeys {
					return nil, fmt.Errorf("too many keys in %s", where)
				}
				for _, o := range keys {
					if strings.EqualFold(o, k) {
						return nil, fmt.Errorf("keys %q and %q differ only in case at %s", o, k, where)
					}
				}
				keys = append(keys, k)
			}
			for _, kn := range known {
				if k != kn && strings.EqualFold(k, kn) {
					return nil, fmt.Errorf("key %q differs from protocol field %q only in case", k, kn)
				}
			}
			v, err := strictValue(dec, append(slices.Clone(path), k), depth+1)
			if err != nil {
				return nil, err
			}
			obj[k] = v
		}
		if _, err := dec.Token(); err != nil { // '}'
			return nil, err
		}
		return obj, nil
	case '[':
		arr := []any{}
		for dec.More() {
			v, err := strictValue(dec, append(slices.Clone(path), "[]"), depth+1)
			if err != nil {
				return nil, err
			}
			arr = append(arr, v)
		}
		if _, err := dec.Token(); err != nil { // ']'
			return nil, err
		}
		return arr, nil
	}
	return nil, fmt.Errorf("unexpected delimiter %v", d)
}

// encodeCanonical 重新编码：对象的键按字典序，数字保留原样的字面量，不做 HTML 转义。
func encodeCanonical(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// canonicalMessage 严格解析一条 JSON-RPC 消息并返回它的规范字节。只接受单个对象。
func canonicalMessage(body []byte) ([]byte, error) {
	v, err := strictDecode(body, nil)
	if err != nil {
		return nil, err
	}
	if _, ok := v.(map[string]any); !ok {
		return nil, fmt.Errorf("%w: only a single JSON-RPC object per request is accepted (no batches)", ErrNonCanonical)
	}
	return encodeCanonical(v)
}

// canonicalArguments 返回工具参数的规范字节；空参数为 null。确认的摘要与提示都用它，所以用户看到的、
// 签进 requestState 的、交给上游的是同一份内容。
func canonicalArguments(raw json.RawMessage) ([]byte, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return []byte("null"), nil
	}
	v, err := strictDecode(raw, strings.Split(argumentsPrefix, "/"))
	if err != nil {
		return nil, err
	}
	return encodeCanonical(v)
}

// sdkUnmarshal 用与官方 Go SDK v1.8.0（internal/json）相同的解码器与选项解析。
func sdkUnmarshal(data []byte, v any) error {
	dec := segjson.NewDecoder(bytes.NewReader(data))
	dec.DontMatchCaseInsensitiveStructFields()
	return dec.Decode(v)
}
