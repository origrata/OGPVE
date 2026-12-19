package hypervisor

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"time"
)

// validateIP menolak alamat non-publik: privat, loopback, link-local,
// multicast, unspecified — termasuk bentuk IPv4-mapped IPv6.
func validateIP(ip netip.Addr) error {
	ip = ip.Unmap()
	if ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalMulticast() || ip.IsLinkLocalUnicast() || ip.IsMulticast() || ip.IsUnspecified() {
		return fmt.Errorf("alamat %s bukan alamat publik", ip.String())
	}
	return nil
}

// ssrfDialContext me-resolve host lalu hanya men-dial IP yang lolos validateIP
// (kecuali allowPrivate untuk test lokal). Validasi dan dial terjadi dalam
// panggilan yang sama, sehingga DNS rebinding tidak punya celah TOCTOU.
func ssrfDialContext(dialer *net.Dialer, allowPrivate bool) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		if ip, perr := netip.ParseAddr(host); perr == nil {
			if !allowPrivate {
				if err := validateIP(ip); err != nil {
					return nil, fmt.Errorf("host %s: %w", host, err)
				}
			}
			return dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		}
		addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
		if err != nil {
			return nil, err
		}
		var lastErr error
		for _, a := range addrs {
			ip, ok := netip.AddrFromSlice(a.IP)
			if !ok {
				continue
			}
			if !allowPrivate {
				if err := validateIP(ip); err != nil {
					lastErr = err
					continue
				}
			}
			conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			if err == nil {
				return conn, nil
			}
			lastErr = err
		}
		if lastErr != nil {
			return nil, fmt.Errorf("host %s: %w", host, lastErr)
		}
		return nil, fmt.Errorf("host %s tidak ter-resolve", host)
	}
}

// newGuardedClient membuat klien HTTP untuk unduhan import: dialer penjaga
// SSRF, tanpa proxy lingkungan, redirect maks 5 dan wajib https.
// Verifikasi sertifikat default tetap aktif.
func newGuardedClient(allowPrivate bool) *http.Client {
	dialer := &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}
	return &http.Client{
		Transport: &http.Transport{
			Proxy:               nil,
			DialContext:         ssrfDialContext(dialer, allowPrivate),
			TLSHandshakeTimeout: 15 * time.Second,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("redirect melebihi 5 kali")
			}
			if req.URL.Scheme != "https" {
				return errors.New("redirect ke skema non-https ditolak")
			}
			return nil
		},
	}
}

// validateImportURL memastikan URL layak untuk diunduh server: skema https,
// host ada, tanpa userinfo.
func validateImportURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("URL tidak valid: %w", err)
	}
	if u.Scheme != "https" {
		return nil, errors.New("hanya URL https yang diizinkan")
	}
	if u.User != nil {
		return nil, errors.New("URL dengan userinfo ditolak")
	}
	if u.Hostname() == "" {
		return nil, errors.New("URL tanpa host")
	}
	return u, nil
}

// importFilenameFromURL menurunkan nama berkas dari basename path URL;
// kosong bila path tidak punya basename berkas.
func importFilenameFromURL(u *url.URL) string {
	base := path.Base(u.Path)
	if base == "." || base == "/" {
		return ""
	}
	return base
}
