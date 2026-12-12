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
	"encoding/binary"
	"math/rand/v2"
	"testing"
)

// 长度编码的写法：最短编码，或强制 16 位、64 位（RFC 6455 要求最短编码，扫描器是被动的，照样解析）。
const (
	lenMinimal = iota
	len16
	len64
)

// wsFrame 构造一个 WebSocket 帧。masked 时用固定的掩码键并对载荷做掩码（扫描器不解掩码，只为字节真实）。
func wsFrame(fin bool, op byte, masked bool, payload []byte, enc int) []byte {
	var b bytes.Buffer
	b0 := op & 0x0f
	if fin {
		b0 |= 0x80
	}
	b.WriteByte(b0)
	var mask byte
	if masked {
		mask = 0x80
	}
	n := len(payload)
	switch {
	case enc == len64 || (enc == lenMinimal && n > 0xffff):
		b.WriteByte(mask | 127)
		var ext [8]byte
		binary.BigEndian.PutUint64(ext[:], uint64(n))
		b.Write(ext[:])
	case enc == len16 || (enc == lenMinimal && n > 125):
		b.WriteByte(mask | 126)
		var ext [2]byte
		binary.BigEndian.PutUint16(ext[:], uint16(n))
		b.Write(ext[:])
	default:
		b.WriteByte(mask | byte(n))
	}
	if masked {
		key := [4]byte{0x12, 0x34, 0x56, 0x78}
		b.Write(key[:])
		for i, c := range payload {
			b.WriteByte(c ^ key[i%4])
		}
	} else {
		b.Write(payload)
	}
	return b.Bytes()
}

func concat(parts ...[]byte) []byte { return bytes.Join(parts, nil) }

// feedSplit 按 sizes 循环切块喂给扫描器（size 为 0 表示一次喂完），返回数据帧载荷字节的总数。
func feedSplit(s *frameScanner, data []byte, sizes []int) int {
	total := 0
	for i := 0; len(data) > 0; i++ {
		n := len(data)
		if len(sizes) > 0 && sizes[i%len(sizes)] > 0 {
			n = min(sizes[i%len(sizes)], len(data))
		}
		total += s.Feed(data[:n])
		data = data[n:]
	}
	return total
}

func TestFrameScanner(t *testing.T) {
	big := bytes.Repeat([]byte("x"), 70000)
	mid := bytes.Repeat([]byte("y"), 300)
	cases := []struct {
		name       string
		data       []byte
		wantData   int
		wantBound  bool
		wantBroken bool
		wantClose  bool
	}{
		{"空输入", nil, 0, true, false, false},
		{"不掩码的文本帧", wsFrame(true, opText, false, []byte("hello"), lenMinimal), 5, true, false, false},
		{"掩码的二进制帧", wsFrame(true, opBinary, true, []byte{0, 'l', 's', '\n'}, lenMinimal), 4, true, false, false},
		{"16 位长度", wsFrame(true, opBinary, true, mid, lenMinimal), 300, true, false, false},
		{"64 位长度", wsFrame(true, opBinary, false, big, lenMinimal), 70000, true, false, false},
		{"短载荷用 16 位编码", wsFrame(true, opText, true, []byte("abc"), len16), 3, true, false, false},
		{"短载荷用 64 位编码", wsFrame(true, opText, false, []byte("abcd"), len64), 4, true, false, false},
		{"空的数据帧", wsFrame(true, opBinary, true, nil, lenMinimal), 0, true, false, false},
		{"分片：文本加续帧", concat(
			wsFrame(false, opText, true, []byte("he"), lenMinimal),
			wsFrame(true, opContinuation, true, []byte("llo"), lenMinimal)), 5, true, false, false},
		{"控制帧穿插在分片之间不计", concat(
			wsFrame(false, opBinary, true, []byte("ab"), lenMinimal),
			wsFrame(true, opPing, true, []byte("ping!"), lenMinimal),
			wsFrame(true, opPong, true, nil, lenMinimal),
			wsFrame(true, opContinuation, true, []byte("cd"), lenMinimal)), 4, true, false, false},
		{"只有 ping 与 pong", concat(
			wsFrame(true, opPing, true, []byte("1"), lenMinimal),
			wsFrame(true, opPong, false, []byte("2"), lenMinimal)), 0, true, false, false},
		{"关闭帧", concat(
			wsFrame(true, opText, false, []byte("bye"), lenMinimal),
			wsFrame(true, opClose, false, []byte{0x03, 0xe8}, lenMinimal)), 3, true, false, true},
		{"空载荷的关闭帧", wsFrame(true, opClose, true, nil, lenMinimal), 0, true, false, true},
		{"RSV 位不影响解析", func() []byte {
			f := wsFrame(true, opText, false, []byte("zz"), lenMinimal)
			f[0] |= 0x70
			return f
		}(), 2, true, false, false},
		{"帧头只到一半", wsFrame(true, opBinary, true, mid, lenMinimal)[:3], 0, false, false, false},
		{"载荷只到一半", wsFrame(true, opBinary, false, []byte("abcdef"), lenMinimal)[:5], 3, false, false, false},
		{"关闭帧只到一半不算", wsFrame(true, opClose, false, []byte{0x03, 0xe8, 'x'}, lenMinimal)[:4], 0, false, false, false},
		{"保留的数据 opcode", concat(
			wsFrame(true, opText, false, []byte("ok"), lenMinimal),
			wsFrame(true, 0x3, false, []byte("no"), lenMinimal),
			wsFrame(true, opText, false, []byte("lost"), lenMinimal)), 2, false, true, false},
		{"保留的控制 opcode", wsFrame(true, 0xB, false, nil, lenMinimal), 0, false, true, false},
		{"控制帧载荷超过 125", wsFrame(true, opPing, false, mid[:126], lenMinimal), 0, false, true, false},
		{"控制帧分片", wsFrame(false, opPing, false, []byte("p"), lenMinimal), 0, false, true, false},
		{"64 位长度的最高位为 1", func() []byte {
			f := wsFrame(true, opBinary, false, []byte("q"), len64)
			f[2] |= 0x80
			return f
		}(), 0, false, true, false},
		{"损坏之后不再解析", concat(
			[]byte{0x80 | 0x7, 0x00},
			wsFrame(true, opText, false, []byte("ignored"), lenMinimal)), 0, false, true, false},
	}
	splits := map[string][]int{
		"一次喂完":   nil,
		"逐字节":    {1},
		"2-3-5": {2, 3, 5},
		"帧头边界":   {1, 1, 2, 4, 8, 13},
	}
	rng := rand.New(rand.NewPCG(1, 2))
	for _, tc := range cases {
		local := map[string][]int{}
		for k, v := range splits {
			local[k] = v
		}
		for i := range 3 {
			sizes := make([]int, 8)
			for j := range sizes {
				sizes[j] = 1 + rng.IntN(len(tc.data)+1)
			}
			local["随机"+string(rune('A'+i))] = sizes
		}
		for sname, sizes := range local {
			t.Run(tc.name+"/"+sname, func(t *testing.T) {
				var s frameScanner
				got := feedSplit(&s, tc.data, sizes)
				if got != tc.wantData || s.AtBoundary() != tc.wantBound || s.Broken() != tc.wantBroken || s.CloseSeen() != tc.wantClose {
					t.Fatalf("data=%d boundary=%v broken=%v close=%v，期望 data=%d boundary=%v broken=%v close=%v",
						got, s.AtBoundary(), s.Broken(), s.CloseSeen(), tc.wantData, tc.wantBound, tc.wantBroken, tc.wantClose)
				}
				ref := refScan(tc.data)
				if ref.data != got || ref.boundary != s.AtBoundary() || ref.broken != s.Broken() || ref.closeSeen != s.CloseSeen() {
					t.Fatalf("参考解析器不一致：%+v", ref)
				}
			})
		}
	}
}

// 损坏之后 Feed 一律返回 0，扫描器不会“恢复”到错误的边界上。
func TestFrameScannerStaysBroken(t *testing.T) {
	var s frameScanner
	s.Feed([]byte{0x83, 0x00})
	if !s.Broken() {
		t.Fatal("保留 opcode 应使扫描器损坏")
	}
	for range 3 {
		if n := s.Feed(wsFrame(true, opText, false, []byte("data"), lenMinimal)); n != 0 {
			t.Fatalf("损坏之后 Feed 返回 %d，期望 0", n)
		}
	}
	if s.AtBoundary() {
		t.Fatal("损坏的扫描器不应报告停在帧边界")
	}
}

// refResult 是参考解析器的结论。
type refResult struct {
	data      int
	boundary  bool
	broken    bool
	closeSeen bool
}

// refScan 是一次看到全部字节的参考解析器，写法与 frameScanner 无关（按下标顺序解析整段字节），
// 用来对照增量解析的结果。
func refScan(b []byte) refResult {
	var r refResult
	i := 0
	for {
		if i == len(b) {
			r.boundary = true
			return r
		}
		if len(b)-i < 2 {
			return r
		}
		b0, b1 := b[i], b[i+1]
		op := b0 & 0x0f
		fin := b0&0x80 != 0
		l7 := int(b1 & 0x7f)
		switch {
		case op >= 0x3 && op <= 0x7, op >= 0xB:
			r.broken = true
			return r
		case op >= 0x8 && (!fin || l7 > 125):
			r.broken = true
			return r
		}
		hl := 2
		if l7 == 126 {
			hl += 2
		} else if l7 == 127 {
			hl += 8
		}
		if b1&0x80 != 0 {
			hl += 4
		}
		if len(b)-i < hl {
			return r
		}
		var n uint64
		switch l7 {
		case 126:
			n = uint64(b[i+2])<<8 | uint64(b[i+3])
		case 127:
			for k := range 8 {
				n = n<<8 | uint64(b[i+2+k])
			}
			if n>>63 != 0 {
				r.broken = true
				return r
			}
		default:
			n = uint64(l7)
		}
		i += hl
		avail := uint64(len(b) - i)
		take := min(n, avail)
		if op <= 0x2 {
			r.data += int(take)
		}
		i += int(take)
		if take < n {
			return r
		}
		if op == 0x8 {
			r.closeSeen = true
		}
	}
}
