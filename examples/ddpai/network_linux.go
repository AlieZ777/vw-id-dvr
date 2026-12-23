//go:build linux

package ddpai

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"syscall"
	"time"
)

func bind(iface string, udp bool) func(string, string, syscall.RawConn) error {
	return func(_, _ string, r syscall.RawConn) error {
		var e error
		if err := r.Control(func(fd uintptr) {
			e = syscall.BindToDevice(int(fd), iface)
			if e == nil && udp {
				e = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_BROADCAST, 1)
			}
		}); err != nil {
			return err
		}
		return e
	}
}

func boundHTTP(ap AP, target netip.Addr) (*http.Client, error) {
	d := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.IP(ap.Local.Addr().AsSlice())}, Control: bind(ap.Interface, false), Timeout: 4 * time.Second}
	expected := net.JoinHostPort(target.String(), "80")
	transport := &http.Transport{DisableKeepAlives: true, ResponseHeaderTimeout: 8 * time.Second,
		DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
			if addr != expected {
				return nil, ErrLink
			}
			return d.DialContext(ctx, "tcp4", expected)
		}}
	return &http.Client{Transport: transport, Timeout: 10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, nil
}

func discoveryReply(ap AP, reply []byte, from netip.Addr) netip.Addr {
	const marker = "hello|vyou:"
	s := strings.TrimSpace(string(reply))
	if !strings.HasPrefix(s, marker) {
		return netip.Addr{}
	}
	ip, e := netip.ParseAddr(strings.TrimPrefix(s, marker))
	if e != nil || ip != from || !ap.allows(ip) {
		return netip.Addr{}
	}
	return ip
}

func discover(ctx context.Context, ap AP) (netip.Addr, error) {
	if ap.Local.Bits() != 24 {
		return netip.Addr{}, errors.New("IOV 发现需要当前 AP 使用 /24 网络")
	}
	b := ap.Local.Addr().As4()
	b[3] = 255
	dst := netip.AddrPortFrom(netip.AddrFrom4(b), 3702)
	listener := net.ListenConfig{Control: bind(ap.Interface, true)}
	raw, err := listener.ListenPacket(ctx, "udp4", "0.0.0.0:3702")
	if err != nil {
		return netip.Addr{}, errors.New("无法在记录仪 Wi-Fi 上打开 UDP 3702")
	}
	c := raw.(*net.UDPConn)
	defer c.Close()
	// The APK sends to subnet broadcast but also joins its IOV receive group.
	rawFD, err := c.SyscallConn()
	if err != nil {
		return netip.Addr{}, err
	}
	var joinErr error
	if err := rawFD.Control(func(fd uintptr) {
		req := &syscall.IPMreq{Multiaddr: [4]byte{238, 238, 238, 238}, Interface: ap.Local.Addr().As4()}
		joinErr = syscall.SetsockoptIPMreq(int(fd), syscall.IPPROTO_IP, syscall.IP_ADD_MEMBERSHIP, req)
	}); err != nil || joinErr != nil {
		return netip.Addr{}, errors.New("无法在记录仪 Wi-Fi 上加入 IOV 接收组")
	}
	done := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer done()
	buf := make([]byte, 513)
	for i := 0; i < 8; i++ {
		if err = ctx.Err(); err != nil {
			return netip.Addr{}, err
		}
		if _, err = c.WriteToUDPAddrPort([]byte("hello|vyou"), dst); err != nil {
			break
		}
		if err = c.SetReadDeadline(time.Now().Add(4 * time.Second)); err != nil {
			break
		}
		for {
			n, from, e := c.ReadFromUDPAddrPort(buf)
			if e != nil {
				break
			}
			if n == len(buf) {
				continue
			}
			if ip := discoveryReply(ap, buf[:n], from.Addr()); ip.IsValid() {
				return ip, nil
			}
			if ctx.Err() != nil {
				return netip.Addr{}, ctx.Err()
			}
		}
	}
	if ctx.Err() != nil {
		return netip.Addr{}, ctx.Err()
	}
	return netip.Addr{}, errors.New("IOV UDP 未收到有效设备地址")
}

func boundPreview(ctx context.Context, ap AP, target netip.Addr, port uint16) (net.Conn, error) {
	if !ap.allows(target) || (port != 6200 && port != 6202) {
		return nil, ErrLink
	}
	d := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.IP(ap.Local.Addr().AsSlice())}, Control: bind(ap.Interface, false), Timeout: 4 * time.Second}
	return d.DialContext(ctx, "tcp4", netip.AddrPortFrom(target, port).String())
}
