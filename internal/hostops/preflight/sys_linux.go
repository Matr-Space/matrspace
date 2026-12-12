//go:build linux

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
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// OSSystem 是 System 的本机实现。
type OSSystem struct{}

var _ System = OSSystem{}

// Statfs 实现 System。
func (OSSystem) Statfs(path string) (Space, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return Space{}, err
	}
	bs := uint64(st.Bsize)
	return Space{Available: st.Bavail * bs, Total: st.Blocks * bs}, nil
}

// OverlayProbe 实现 System：在 dir 下建临时目录，lower、upper、work 三层都在同一个文件系统上（与
// containerd 的 overlayfs snapshotter 相同），挂上后读下层的文件、写一个新文件，再卸载、删除。
func (OSSystem) OverlayProbe(ctx context.Context, dir string) error {
	tmp, err := os.MkdirTemp(dir, ".matr-overlay-probe-")
	if err != nil {
		return fmt.Errorf("%w: %w", ErrProbeSetup, err)
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	if strings.ContainsAny(tmp, ",:=") {
		return fmt.Errorf("%w: %s cannot be named in overlay mount options", ErrProbeSetup, tmp)
	}
	lower, upper, work, merged := filepath.Join(tmp, "l"), filepath.Join(tmp, "u"), filepath.Join(tmp, "w"), filepath.Join(tmp, "m")
	for _, d := range []string{lower, upper, work, merged} {
		if err := os.Mkdir(d, 0o700); err != nil {
			return fmt.Errorf("%w: %w", ErrProbeSetup, err)
		}
	}
	if err := os.WriteFile(filepath.Join(lower, "probe"), []byte("lower"), 0o600); err != nil {
		return fmt.Errorf("%w: %w", ErrProbeSetup, err)
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("%w: %w", ErrProbeSetup, err)
	}
	opts := fmt.Sprintf("lowerdir=%s,upperdir=%s,workdir=%s", lower, upper, work)
	if err := unix.Mount("overlay", merged, "overlay", unix.MS_NODEV|unix.MS_NOSUID, opts); err != nil {
		if errors.Is(err, unix.EPERM) {
			return fmt.Errorf("%w: mount overlay: %w (run as root)", ErrProbeSetup, err)
		}
		return fmt.Errorf("mount overlay: %w", err)
	}
	probeErr := func() error {
		b, err := os.ReadFile(filepath.Join(merged, "probe"))
		if err != nil {
			return fmt.Errorf("read through overlay: %w", err)
		}
		if string(b) != "lower" {
			return fmt.Errorf("read through overlay: got %q", b)
		}
		if err := os.WriteFile(filepath.Join(merged, "new"), []byte("upper"), 0o600); err != nil {
			return fmt.Errorf("write through overlay: %w", err)
		}
		return nil
	}()
	if err := unix.Unmount(merged, 0); err != nil {
		_ = unix.Unmount(merged, unix.MNT_DETACH)
	}
	return probeErr
}

// FsyncProbe 实现 System。
func (OSSystem) FsyncProbe(ctx context.Context, dir string, n, size int) ([]time.Duration, error) {
	f, err := os.CreateTemp(dir, ".matr-fsync-probe-")
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrProbeSetup, err)
	}
	defer func() {
		_ = f.Close()
		_ = os.Remove(f.Name())
	}()
	buf := make([]byte, size)
	out := make([]time.Duration, 0, n)
	for range n {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		start := time.Now()
		if _, err := f.Write(buf); err != nil {
			return nil, err
		}
		if err := unix.Fdatasync(int(f.Fd())); err != nil {
			return nil, err
		}
		out = append(out, time.Since(start))
	}
	return out, nil
}

// packetConn 是 AF_PACKET（SOCK_DGRAM，ETH_P_ARP）套接字：内核加以太网头，收到的是 ARP 报文本身。
type packetConn struct {
	fd      int
	ifindex int
}

func htons(v uint16) uint16 { return v<<8 | v>>8 }

func openARP(iface *net.Interface) (*packetConn, error) {
	fd, err := unix.Socket(unix.AF_PACKET, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, int(htons(unix.ETH_P_ARP)))
	if err != nil {
		return nil, fmt.Errorf("open packet socket: %w", err)
	}
	if err := unix.Bind(fd, &unix.SockaddrLinklayer{Protocol: htons(unix.ETH_P_ARP), Ifindex: iface.Index}); err != nil {
		_ = unix.Close(fd)
		return nil, fmt.Errorf("bind packet socket to %s: %w", iface.Name, err)
	}
	return &packetConn{fd: fd, ifindex: iface.Index}, nil
}

func (c *packetConn) Send(payload []byte) error {
	to := &unix.SockaddrLinklayer{Protocol: htons(unix.ETH_P_ARP), Ifindex: c.ifindex, Halen: 6}
	copy(to.Addr[:], []byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff})
	return unix.Sendto(c.fd, payload, 0, to)
}

func (c *packetConn) Recv(buf []byte, deadline time.Time) (int, error) {
	for {
		wait := time.Until(deadline)
		if wait <= 0 {
			return 0, os.ErrDeadlineExceeded
		}
		fds := []unix.PollFd{{Fd: int32(c.fd), Events: unix.POLLIN}}
		n, err := unix.Poll(fds, int(wait.Milliseconds())+1)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return 0, err
		}
		if n == 0 {
			return 0, os.ErrDeadlineExceeded
		}
		m, _, err := unix.Recvfrom(c.fd, buf, unix.MSG_DONTWAIT)
		if errors.Is(err, unix.EAGAIN) || errors.Is(err, unix.EINTR) {
			continue
		}
		return m, err
	}
}

func (c *packetConn) Close() error { return unix.Close(c.fd) }

func osARPProbe(ctx context.Context, ifname string, src, target netip.Addr, tries int, wait time.Duration) (net.HardwareAddr, bool, error) {
	iface, err := net.InterfaceByName(ifname)
	if err != nil {
		return nil, false, err
	}
	if len(iface.HardwareAddr) != 6 {
		return nil, false, fmt.Errorf("%s has no Ethernet address", ifname)
	}
	c, err := openARP(iface)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = c.Close() }()
	return arpProbe(ctx, c, iface.HardwareAddr, src, target, tries, wait, time.Now)
}
