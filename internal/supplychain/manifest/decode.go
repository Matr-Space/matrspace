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

package manifest

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
	"time"
	"unicode/utf8"
)

// ErrInvalid 表示清单的内容不合规：解码失败或 Validate 不通过。
var ErrInvalid = errors.New("manifest: invalid release manifest")

// Decode 严格解码版本清单的 JSON，再做 Validate。除了 DisallowUnknownFields（实现规格 supplychain §5.2），
// 还拒绝 encoding/json 默认放过的几种写法，因为同一份签过名的清单也会被别的程序读（install.sh 里的 jq、
// 发布说明的元组表）：
//   - 重复的键（encoding/json 取最后一个，别的解析器可能取第一个）；
//   - 大小写不同的键（encoding/json 按不区分大小写匹配字段，"Version" 也会填进 version）；
//   - 非 UTF-8 的字节（encoding/json 悄悄替换成 U+FFFD）；
//   - JSON 值之后还有内容。
//
// 这样两个读者看到的永远是同一份内容，签名覆盖的字节与被使用的字段一一对应。
func Decode(b []byte) (*Manifest, error) {
	m, err := decodeStrict(b)
	if err != nil {
		return nil, err
	}
	if err := m.Validate(); err != nil {
		return nil, err
	}
	return m, nil
}

// decodeStrict 只做严格解码，不做 Validate（模糊测试与 Validate 的测试分别覆盖两步）。
func decodeStrict(b []byte) (*Manifest, error) {
	if len(b) > MaxLayerBytes {
		return nil, fmt.Errorf("%w: %d bytes, over the %d-byte limit", ErrInvalid, len(b), MaxLayerBytes)
	}
	if !utf8.Valid(b) {
		return nil, fmt.Errorf("%w: not valid UTF-8", ErrInvalid)
	}
	if err := checkDuplicateKeys(b); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	var generic any
	if err := json.Unmarshal(b, &generic); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	if err := checkExactKeys(generic, reflect.TypeFor[Manifest](), "$"); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var m Manifest
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%w: trailing data after the JSON object", ErrInvalid)
	}
	return &m, nil
}

// Encode 把清单编码成 JSON（发布工具写清单、测试构造夹具用）。map 的键由 encoding/json 排序，所以同样的
// 清单得到同样的字节。
func Encode(m *Manifest) ([]byte, error) {
	return json.Marshal(m)
}

// checkDuplicateKeys 逐个读 JSON 记号，拒绝同一个对象里重复的键。
func checkDuplicateKeys(b []byte) error {
	type frame struct {
		object  bool
		wantKey bool
		keys    map[string]bool
		path    string
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var stack []*frame
	var lastKey string
	started := false
	for {
		if started && len(stack) == 0 {
			// 顶层的值已经读完，后面只能是空白。
			if _, err := dec.Token(); !errors.Is(err, io.EOF) {
				return errors.New("trailing data after the JSON object")
			}
			return nil
		}
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		started = true
		var top *frame
		if len(stack) > 0 {
			top = stack[len(stack)-1]
		}
		if d, ok := tok.(json.Delim); ok && (d == '}' || d == ']') {
			stack = stack[:len(stack)-1]
			if len(stack) > 0 && stack[len(stack)-1].object {
				stack[len(stack)-1].wantKey = true
			}
			continue
		}
		if top != nil && top.object && top.wantKey {
			k, _ := tok.(string)
			if top.keys[k] {
				return fmt.Errorf("duplicate key %q in %s", k, top.path)
			}
			top.keys[k] = true
			top.wantKey = false
			lastKey = k
			continue
		}
		// 这是一个值。
		path := "$"
		if top != nil {
			if top.object {
				path = top.path + "." + lastKey
			} else {
				path = top.path + "[]"
			}
		}
		switch tok {
		case json.Delim('{'):
			stack = append(stack, &frame{object: true, wantKey: true, keys: map[string]bool{}, path: path})
		case json.Delim('['):
			stack = append(stack, &frame{path: path})
		default:
			if top != nil && top.object {
				top.wantKey = true
			}
		}
	}
}

var (
	timeType = reflect.TypeFor[time.Time]()
	rawType  = reflect.TypeFor[json.RawMessage]()
)

// checkExactKeys 按目标类型核对 JSON 对象的键与字段的 json 名逐字相同（区分大小写）。v 是 json.Unmarshal
// 到 any 的结果。键不认识的情况留给 DisallowUnknownFields 报，这里只报“只差大小写”的键，也就是
// encoding/json 会悄悄接受的那些。
func checkExactKeys(v any, t reflect.Type, path string) error {
	if v == nil {
		return nil
	}
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t == timeType || t == rawType {
		return nil
	}
	switch t.Kind() {
	case reflect.Struct:
		obj, ok := v.(map[string]any)
		if !ok {
			return nil // 类型不对由 Decode 报
		}
		fields := map[string]reflect.Type{}
		for i := range t.NumField() {
			f := t.Field(i)
			if !f.IsExported() {
				continue
			}
			name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
			if name == "-" {
				continue
			}
			if name == "" {
				name = f.Name
			}
			fields[name] = f.Type
		}
		for k, sub := range obj {
			ft, ok := fields[k]
			if !ok {
				for name := range fields {
					if strings.EqualFold(name, k) {
						return fmt.Errorf("key %q in %s must be spelled %q", k, path, name)
					}
				}
				continue
			}
			if err := checkExactKeys(sub, ft, path+"."+k); err != nil {
				return err
			}
		}
	case reflect.Map:
		obj, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		for k, sub := range obj {
			if err := checkExactKeys(sub, t.Elem(), path+"."+k); err != nil {
				return err
			}
		}
	case reflect.Slice, reflect.Array:
		arr, ok := v.([]any)
		if !ok {
			return nil
		}
		for i, sub := range arr {
			if err := checkExactKeys(sub, t.Elem(), fmt.Sprintf("%s[%d]", path, i)); err != nil {
				return err
			}
		}
	}
	return nil
}
