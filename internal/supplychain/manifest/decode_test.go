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

package manifest_test

import (
	"bytes"
	"errors"
	"reflect"
	"strings"
	"testing"

	"matrspace.com/matrspace/internal/supplychain/manifest"
	"matrspace.com/matrspace/internal/supplychain/manifest/manifesttest"
)

func TestDecodeStrict(t *testing.T) {
	base := validManifest(t)
	good, err := manifest.Encode(base)
	if err != nil {
		t.Fatal(err)
	}
	m, err := manifest.Decode(good)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(m, base) {
		t.Fatal("round trip changed the manifest")
	}
	s := string(good)
	cases := []struct {
		name string
		body string
		want string
	}{
		{"unknown field", strings.Replace(s, `"channel":`, `"mirror":"x","channel":`, 1), "unknown field"},
		{"unknown nested field", strings.Replace(s, `"category":"base"`, `"category":"base","size":1`, 1), "unknown field"},
		{"duplicate key", strings.Replace(s, `"channel":"community"`, `"channel":"community","channel":"community"`, 1), "duplicate key"},
		{"duplicate nested key", strings.Replace(s, `"category":"base"`, `"category":"base","category":"base"`, 1), "duplicate key"},
		{"case variant", strings.Replace(s, `"channel":`, `"Channel":`, 1), `spelled "channel"`},
		{"nested case variant", strings.Replace(s, `"category":"base"`, `"Category":"base"`, 1), `spelled "category"`},
		{"trailing object", s + "{}", "trailing"},
		{"trailing garbage", s + "x", "trailing"},
		{"invalid UTF-8", strings.Replace(s, `"community"`, "\"comm\xffunity\"", 1), "UTF-8"},
		{"not an object", "[]", "cannot unmarshal"},
		{"wrong type", strings.Replace(s, `"required":true`, `"required":"yes"`, 1), "cannot unmarshal"},
		{"too large", `{"x":"` + strings.Repeat("a", manifest.MaxLayerBytes) + `"}`, "limit"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if c.body == s {
				t.Fatal("mutation did not apply")
			}
			_, err := manifest.Decode([]byte(c.body))
			if !errors.Is(err, manifest.ErrInvalid) || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want ErrInvalid mentioning %q", err, c.want)
			}
		})
	}
	// 空白与缩进不影响。
	var buf bytes.Buffer
	buf.WriteString("\n  ")
	buf.Write(good)
	buf.WriteString("\n")
	if _, err := manifest.Decode(buf.Bytes()); err != nil {
		t.Fatalf("surrounding whitespace: %v", err)
	}
}

// FuzzDecode：任意输入都不能让解码与校验 panic；能解出来的清单重新编码后再解码，得到的是同一份。
func FuzzDecode(f *testing.F) {
	r := manifesttest.Build(f, f.TempDir(), manifesttest.Options{})
	good, err := manifest.Encode(r.Manifest)
	if err != nil {
		f.Fatal(err)
	}
	f.Add(good)
	f.Add([]byte(`{"apiVersion":"release.matrspace.com/v1alpha1","kind":"ReleaseManifest"}`))
	f.Add([]byte(`{"a":{"b":[{"c":1},{"c":1,"c":2}]}}`))
	f.Add([]byte(`{"tuple":{"k":"v","K":"v"}}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		m, err := manifest.Decode(data)
		if err != nil {
			if !errors.Is(err, manifest.ErrInvalid) {
				t.Fatalf("error is not ErrInvalid: %v", err)
			}
			return
		}
		again, err := manifest.Encode(m)
		if err != nil {
			t.Fatal(err)
		}
		m2, err := manifest.Decode(again)
		if err != nil {
			t.Fatalf("re-encoded manifest does not decode: %v", err)
		}
		if !reflect.DeepEqual(m, m2) {
			t.Fatal("round trip changed the manifest")
		}
	})
}
