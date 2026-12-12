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

package preflight

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"net"
	"net/netip"
	"os"
	"time"
)

// N-09 的 ARP 探测（RFC 0004 §9.1）：在节点网卡上广播 “谁有 VIP”，有回应即 VIP 已被占用。报文的编解码与
// 探测循环在这里，与套接字无关，测试用假的 arpConn；Linux 上的 AF_PACKET 套接字在 arp_linux.go。
//
// 发送方地址用节点自己的 IP 而不用 0.0.0.0（RFC 5227 的探测写法）：节点 IP 是本机的合法地址，不会污染
// 别人的缓存，而有的设备不回应发送方为 0 的请求。

// arpPayloadLen 是以太网上 IPv4 ARP 报文的长度（不含以太网头）。
const arpPayloadLen = 28

// ARP 操作码。
const (
	arpRequest = 1
	arpReply   = 2
)

// arpConn 是收发 ARP 报文（不含以太网头）的连接，发送一律是广播。
type arpConn interface {
	// Send 广播一个 ARP 报文。
	Send(payload []byte) error
	// Recv 收一个 ARP 报文，deadline 到了返回 os.ErrDeadlineExceeded。
	Recv(buf []byte, deadline time.Time) (int, error)
}

// encodeARPRequest 组一个 ARP 请求：发送方 srcMAC/src，询问 target。
func encodeARPRequest(srcMAC net.HardwareAddr, src, target netip.Addr) []byte {
	b := make([]byte, arpPayloadLen)
	binary.BigEndian.PutUint16(b[0:], 1)      // 硬件类型：以太网
	binary.BigEndian.PutUint16(b[2:], 0x0800) // 协议类型：IPv4
	b[4], b[5] = 6, 4
	binary.BigEndian.PutUint16(b[6:], arpRequest)
	copy(b[8:14], srcMAC)
	s4, t4 := src.As4(), target.As4()
	copy(b[14:18], s4[:])
	// 目标硬件地址留 0。
	copy(b[24:28], t4[:])
	return b
}

// parseARPFrom 解析一个 ARP 报文：发送方 IP 是 target 时返回发送方的硬件地址。回应与请求都算（持有 VIP 的
// kube-vip 会发免费 ARP）；自己发出的（发送方硬件地址是 self）不算。
func parseARPFrom(b []byte, target netip.Addr, self net.HardwareAddr) (net.HardwareAddr, bool) {
	if len(b) < arpPayloadLen {
		return nil, false
	}
	if binary.BigEndian.Uint16(b[0:]) != 1 || binary.BigEndian.Uint16(b[2:]) != 0x0800 || b[4] != 6 || b[5] != 4 {
		return nil, false
	}
	op := binary.BigEndian.Uint16(b[6:])
	if op != arpRequest && op != arpReply {
		return nil, false
	}
	sha := net.HardwareAddr(bytes.Clone(b[8:14]))
	spa := netip.AddrFrom4([4]byte(b[14:18]))
	if spa != target || bytes.Equal(sha, self) {
		return nil, false
	}
	return sha, true
}

// arpProbe 广播至多 tries 次 ARP 请求，每次等 wait；收到 target 的回应即返回。
func arpProbe(ctx context.Context, c arpConn, srcMAC net.HardwareAddr, src, target netip.Addr, tries int, wait time.Duration, now func() time.Time) (net.HardwareAddr, bool, error) {
	req := encodeARPRequest(srcMAC, src, target)
	buf := make([]byte, 1500)
	for range tries {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		if err := c.Send(req); err != nil {
			return nil, false, err
		}
		deadline := now().Add(wait)
		for {
			n, err := c.Recv(buf, deadline)
			if errors.Is(err, os.ErrDeadlineExceeded) {
				break
			}
			if err != nil {
				return nil, false, err
			}
			if mac, ok := parseARPFrom(buf[:n], target, srcMAC); ok {
				return mac, true, nil
			}
			if !now().Before(deadline) {
				break
			}
		}
	}
	return nil, false, nil
}
