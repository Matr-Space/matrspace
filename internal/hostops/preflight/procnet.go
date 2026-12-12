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
	"errors"
	"fmt"
	"io/fs"
	"strconv"
	"strings"

	"matrspace.com/matrspace/internal/hostops"
)

// Socket 是 /proc/net/{tcp,tcp6,udp,udp6} 里一个在监听（TCP LISTEN）或已绑定（UDP）的套接字。
type Socket struct {
	// Protocol 是 tcp 或 udp（IPv6 的也写 tcp、udp）。
	Protocol string
	// Port 是本地端口。
	Port int
	// Inode 是套接字的 inode，用来找占用它的进程。
	Inode uint64
}

// /proc/net/tcp 的连接状态：0A 是 LISTEN；/proc/net/udp 里 07 是 TCP_CLOSE，即未连接、已绑定的 UDP 套接字。
const (
	tcpListen = "0A"
	udpBound  = "07"
)

// ParseProcNet 解析 /proc/net/tcp 一类文件的内容，返回状态为 want 的套接字。第一行是表头。
func ParseProcNet(data []byte, proto, want string) ([]Socket, error) {
	var out []Socket
	for i, line := range strings.Split(string(data), "\n") {
		f := strings.Fields(line)
		if i == 0 || len(f) == 0 {
			continue
		}
		if len(f) < 10 {
			return nil, fmt.Errorf("/proc/net/%s line %d: malformed", proto, i+1)
		}
		if f[3] != want {
			continue
		}
		_, portHex, ok := strings.Cut(f[1], ":")
		if !ok {
			return nil, fmt.Errorf("/proc/net/%s line %d: malformed local address", proto, i+1)
		}
		port, err := strconv.ParseUint(portHex, 16, 16)
		if err != nil {
			return nil, fmt.Errorf("/proc/net/%s line %d: malformed port", proto, i+1)
		}
		inode, err := strconv.ParseUint(f[9], 10, 64)
		if err != nil {
			return nil, fmt.Errorf("/proc/net/%s line %d: malformed inode", proto, i+1)
		}
		out = append(out, Socket{Protocol: strings.TrimSuffix(proto, "6"), Port: int(port), Inode: inode})
	}
	return out, nil
}

// listeningSockets 返回本机全部监听的 TCP 与已绑定的 UDP 套接字。没有 IPv6 时 tcp6、udp6 不存在，不算错。
func (e *Env) listeningSockets() ([]Socket, error) {
	return memoize(e, "sockets", func() ([]Socket, error) {
		var out []Socket
		for _, f := range []struct{ name, state string }{{"tcp", tcpListen}, {"tcp6", tcpListen}, {"udp", udpBound}, {"udp6", udpBound}} {
			data, err := hostops.ReadFileLimit(e.fsys(), "proc/net/"+f.name, 64<<20)
			if errors.Is(err, fs.ErrNotExist) && strings.HasSuffix(f.name, "6") {
				continue
			}
			if err != nil {
				return nil, fmt.Errorf("read /proc/net/%s: %w", f.name, err)
			}
			s, err := ParseProcNet(data, f.name, f.state)
			if err != nil {
				return nil, err
			}
			out = append(out, s...)
		}
		return out, nil
	})
}

// socketOwners 把套接字 inode 对应到进程名（/proc/<pid>/fd/* 是指向 socket:[inode] 的符号链接）。只找 want
// 里的 inode；找不到的不在结果里（进程属于别的 PID 命名空间、或已退出）。
func (e *Env) socketOwners(want map[uint64]bool) map[uint64]string {
	out := map[uint64]string{}
	if len(want) == 0 {
		return out
	}
	procs, err := fs.ReadDir(e.fsys(), "proc")
	if err != nil {
		return out
	}
	for _, p := range procs {
		pid := p.Name()
		if _, err := strconv.Atoi(pid); err != nil {
			continue
		}
		fds, err := fs.ReadDir(e.fsys(), "proc/"+pid+"/fd")
		if err != nil {
			continue
		}
		for _, fd := range fds {
			target, err := fs.ReadLink(e.fsys(), "proc/"+pid+"/fd/"+fd.Name())
			if err != nil {
				continue
			}
			inodeStr, ok := strings.CutPrefix(target, "socket:[")
			if !ok {
				continue
			}
			inode, err := strconv.ParseUint(strings.TrimSuffix(inodeStr, "]"), 10, 64)
			if err != nil || !want[inode] {
				continue
			}
			name := "pid " + pid
			if comm, err := hostops.ReadFileLimit(e.fsys(), "proc/"+pid+"/comm", 256); err == nil {
				name = strings.TrimSpace(string(comm)) + " (pid " + pid + ")"
			}
			out[inode] = name
			if len(out) == len(want) {
				return out
			}
		}
	}
	return out
}

// portsInUse 返回 ports 里有进程在用的端口，写成 “10250/tcp by kubelet (pid 812)”。
func (e *Env) portsInUse(ports []Port) ([]string, error) {
	socks, err := e.listeningSockets()
	if err != nil {
		return nil, err
	}
	type hit struct {
		port  Port
		inode uint64
	}
	byKey := map[string]uint64{}
	for _, s := range socks {
		k := fmt.Sprintf("%d/%s", s.Port, s.Protocol)
		if _, ok := byKey[k]; !ok {
			byKey[k] = s.Inode
		}
	}
	var hits []hit
	seen := map[string]bool{}
	for _, p := range ports {
		k := fmt.Sprintf("%d/%s", p.Number, p.Protocol)
		if inode, ok := byKey[k]; ok && !seen[k] {
			seen[k] = true
			hits = append(hits, hit{p, inode})
		}
	}
	want := map[uint64]bool{}
	for _, h := range hits {
		want[h.inode] = true
	}
	owners := e.socketOwners(want)
	var out []string
	for _, h := range hits {
		s := fmt.Sprintf("%d/%s", h.port.Number, h.port.Protocol)
		if o, ok := owners[h.inode]; ok {
			s += " by " + o
		}
		out = append(out, s)
	}
	return out, nil
}

// portRange 把一段端口展开成 Port（30000–32767 的 NodePort 段）。
func portRange(lo, hi int, proto string) []Port {
	out := make([]Port, 0, hi-lo+1)
	for p := lo; p <= hi; p++ {
		out = append(out, Port{Number: p, Protocol: proto})
	}
	return out
}
