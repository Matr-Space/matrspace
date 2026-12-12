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
	"bytes"
	"testing"
)

// FuzzFrameScanner：任意字节、任意切分下，增量的 frameScanner 不崩溃、不越界，数据载荷字节数与
// 边界、损坏、关闭帧三个结论都与一次看到全部字节的参考解析器 refScan 一致；数据载荷字节数不超过输入
// 长度；损坏之后再喂字节不改变任何结论。cuts 的每个字节决定一块的长度（1–32），循环使用。
func FuzzFrameScanner(f *testing.F) {
	seeds := [][]byte{
		nil,
		wsFrame(true, opText, false, []byte("hello"), lenMinimal),
		wsFrame(true, opBinary, true, bytes.Repeat([]byte("a"), 200), lenMinimal),
		wsFrame(true, opBinary, false, bytes.Repeat([]byte("b"), 70000), lenMinimal),
		concat(
			wsFrame(false, opText, true, []byte("he"), lenMinimal),
			wsFrame(true, opPing, true, []byte("x"), lenMinimal),
			wsFrame(true, opContinuation, true, []byte("llo"), len64),
			wsFrame(true, opClose, true, []byte{0x0f, 0xa1}, lenMinimal)),
		wsFrame(true, opPing, false, bytes.Repeat([]byte("p"), 126), lenMinimal),
		{0x82, 0xff, 0x80, 0, 0, 0, 0, 0, 0, 1, 1, 2, 3, 4},
		{0x81, 0xfe},
		// kubectl 的 v5.channel.k8s.io：二进制消息，首字节是通道号。
		concat(
			wsFrame(true, opBinary, true, []byte{0, 'l', 's', '\n'}, lenMinimal),
			wsFrame(true, opBinary, true, []byte{4, '{', '}'}, lenMinimal),
			wsFrame(true, opBinary, true, []byte{255, 0}, lenMinimal)),
	}
	for i, s := range seeds {
		f.Add(s, []byte{byte(i), 1, 7, 31})
	}
	f.Fuzz(func(t *testing.T, data, cuts []byte) {
		sizes := make([]int, len(cuts))
		for i, c := range cuts {
			sizes[i] = int(c)%32 + 1
		}
		var s frameScanner
		got := feedSplit(&s, data, sizes)
		ref := refScan(data)
		if got != ref.data || s.AtBoundary() != ref.boundary || s.Broken() != ref.broken || s.CloseSeen() != ref.closeSeen {
			t.Fatalf("增量 data=%d boundary=%v broken=%v close=%v，参考 %+v",
				got, s.AtBoundary(), s.Broken(), s.CloseSeen(), ref)
		}
		if got < 0 || got > len(data) {
			t.Fatalf("数据载荷字节数 %d 超出输入长度 %d", got, len(data))
		}
		if s.Broken() {
			if n := s.Feed(data); n != 0 || !s.Broken() || s.AtBoundary() {
				t.Fatalf("损坏之后再喂字节：返回 %d，broken=%v boundary=%v", n, s.Broken(), s.AtBoundary())
			}
		}
	})
}
