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

import "encoding/binary"

// WebSocket 帧头（RFC 6455 §5.2）：
//
//	第 1 字节  FIN(1) RSV1-3(3) opcode(4)
//	第 2 字节  MASK(1) 载荷长度(7)：0–125 即长度；126 后跟 16 位长度；127 后跟 64 位长度（最高位必须为 0）
//	之后       扩展长度（0、2 或 8 字节）、掩码键（MASK 为 1 时 4 字节）、载荷
//
// opcode：0x0 续帧、0x1 文本、0x2 二进制（数据帧）；0x8 关闭、0x9 ping、0xA pong（控制帧）；
// 0x3–0x7、0xB–0xF 保留。控制帧必须 FIN 为 1、载荷不超过 125 字节（§5.5）。
const (
	opContinuation = 0x0
	opText         = 0x1
	opBinary       = 0x2
	opClose        = 0x8
	opPing         = 0x9
	opPong         = 0xA

	maxFrameHeader     = 14 // 2 + 8（64 位长度）+ 4（掩码键）
	maxControlPayload  = 125
	finBit             = 0x80
	maskBit            = 0x80
	opcodeMask         = 0x0f
	payloadLenMask     = 0x7f
	payloadLen16       = 126
	payloadLen64       = 127
	payloadLen64MSBBit = 1 << 63
)

// frameScanner 被动地跟踪一个方向上的 WebSocket 帧边界：只读字节，从不修改，也不缓存载荷。用途有两个：
// 客户端方向数出数据帧的载荷字节（空闲判定只算数据帧，ping、pong、关闭帧不算，决定 K-84）；服务端方向
// 判断是否停在帧边界、后端是否已发过关闭帧（只有这时才能补一个关闭帧，否则会把关闭帧插进别的帧中间，
// 或在关闭帧之后再发帧，RFC 6455 §5.5.1）。
//
// 遇到不合 RFC 6455 的帧头（保留 opcode、分片或过长的控制帧、64 位长度最高位为 1）就置 broken，之后不再
// 解析：调用方退化为按字节计活动、不注入关闭帧。所以扫描器的缺陷最多让空闲判定变宽，不会伤到会话。
// 不检查 RSV 位与掩码位的方向：它们不影响帧长的计算，检查它们只会多出误判（例如协商了扩展的连接）。
//
// 零值可用。不是并发安全的：每个方向一个扫描器，由该方向唯一的读或写协程驱动（调用方持锁）。
type frameScanner struct {
	hdr       [maxFrameHeader]byte
	hdrLen    int    // 已收到的帧头字节数；0 且 !inPayload 表示停在帧边界
	need      int    // 这个帧头的总长度；收到前两个字节之前为 2
	remaining uint64 // 当前帧还没收到的载荷字节数
	opcode    byte
	inPayload bool
	broken    bool
	closeSeen bool
}

// Feed 喂入这个方向上紧接着的字节，返回其中属于数据帧（续帧、文本、二进制）载荷的字节数。
// 扫描器损坏之后返回 0。
func (s *frameScanner) Feed(p []byte) (dataPayload int) {
	for len(p) > 0 && !s.broken {
		if s.inPayload {
			n := len(p)
			if uint64(n) > s.remaining {
				n = int(s.remaining)
			}
			if isDataOpcode(s.opcode) {
				dataPayload += n
			}
			s.remaining -= uint64(n)
			p = p[n:]
			if s.remaining == 0 {
				s.endFrame()
			}
			continue
		}
		if s.need == 0 {
			s.need = 2
		}
		n := copy(s.hdr[s.hdrLen:s.need], p)
		s.hdrLen += n
		p = p[n:]
		if s.hdrLen < s.need {
			continue
		}
		if s.hdrLen == 2 {
			// 前两个字节到齐：先检查帧头的合法性，再算出完整帧头的长度。
			if !s.checkFirstTwo() {
				s.broken = true
				break
			}
			s.need = headerLen(s.hdr[1])
			if s.hdrLen < s.need {
				continue
			}
		}
		if !s.startPayload() {
			s.broken = true
			break
		}
	}
	return dataPayload
}

// AtBoundary 报告扫描器是否停在帧边界上（没有收了一半的帧头或载荷）且没有损坏。
func (s *frameScanner) AtBoundary() bool {
	return !s.broken && s.hdrLen == 0 && !s.inPayload
}

// Broken 报告扫描器是否因不合 RFC 6455 的帧头而停止解析。
func (s *frameScanner) Broken() bool { return s.broken }

// CloseSeen 报告这个方向上是否已有一个完整的关闭帧。
func (s *frameScanner) CloseSeen() bool { return s.closeSeen }

// checkFirstTwo 检查帧头前两个字节：opcode 不能是保留值；控制帧不能分片，载荷不超过 125 字节。
func (s *frameScanner) checkFirstTwo() bool {
	op := s.hdr[0] & opcodeMask
	switch op {
	case opContinuation, opText, opBinary:
		return true
	case opClose, opPing, opPong:
		return s.hdr[0]&finBit != 0 && int(s.hdr[1]&payloadLenMask) <= maxControlPayload
	}
	return false
}

// headerLen 由第 2 个字节算出整个帧头的长度。
func headerLen(b1 byte) int {
	n := 2
	switch b1 & payloadLenMask {
	case payloadLen16:
		n += 2
	case payloadLen64:
		n += 8
	}
	if b1&maskBit != 0 {
		n += 4
	}
	return n
}

// startPayload 在帧头收齐之后取出载荷长度，进入载荷（长度为 0 时直接结束这一帧）。64 位长度的最高位
// 为 1 时返回 false。
func (s *frameScanner) startPayload() bool {
	s.opcode = s.hdr[0] & opcodeMask
	var length uint64
	switch l := s.hdr[1] & payloadLenMask; l {
	case payloadLen16:
		length = uint64(binary.BigEndian.Uint16(s.hdr[2:4]))
	case payloadLen64:
		length = binary.BigEndian.Uint64(s.hdr[2:10])
		if length&payloadLen64MSBBit != 0 {
			return false
		}
	default:
		length = uint64(l)
	}
	s.hdrLen, s.need = 0, 0
	if length == 0 {
		s.endFrame()
		return true
	}
	s.remaining = length
	s.inPayload = true
	return true
}

func (s *frameScanner) endFrame() {
	if s.opcode == opClose {
		s.closeSeen = true
	}
	s.inPayload = false
	s.remaining = 0
	s.hdrLen, s.need = 0, 0
}

func isDataOpcode(op byte) bool {
	return op == opContinuation || op == opText || op == opBinary
}
