//go:build !linux

package ddpai

import (
	"context"
	"net"
	"net/http"
	"net/netip"
)

func boundHTTP(AP, netip.Addr) (*http.Client, error)   { return nil, ErrLink }
func discover(context.Context, AP) (netip.Addr, error) { return netip.Addr{}, ErrLink }

func boundPreview(context.Context, AP, netip.Addr, uint16) (net.Conn, error) { return nil, ErrLink }
