package media

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type lookupFunc func(context.Context, string, string) ([]netip.Addr, error)

func (f lookupFunc) LookupNetIP(ctx context.Context, n, h string) ([]netip.Addr, error) {
	return f(ctx, n, h)
}

func TestFetcherUsesCheckedAddressAndIgnoresMime(t *testing.T) {
	body := pngImage(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/private" {
			http.Redirect(w, r, "http://127.0.0.1/image", 302)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		if _, err := w.Write(body); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	f := NewFetcher()
	transport := f.client.Transport.(*http.Transport)
	defer transport.CloseIdleConnections()
	lookup := lookupFunc(func(_ context.Context, _ string, host string) ([]netip.Addr, error) {
		if ip, err := netip.ParseAddr(host); err == nil {
			return []netip.Addr{ip}, nil
		}
		return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
	})
	transport.DialContext = safeDial(lookup, func(ctx context.Context, network, address string) (net.Conn, error) {
		if address != "93.184.216.34:80" {
			t.Errorf("dialed unchecked address %q", address)
		}
		return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
	})
	got, err := f.Fetch(t.Context(), "http://image.example.test/not-an-image.html")
	if err != nil || !bytes.Equal(got, body) {
		t.Fatalf("fetch bytes: got length=%d err=%v", len(got), err)
	}
	if mime, _, _, _, err := imageInfo(got); err != nil || mime != "image/png" {
		t.Fatalf("detected MIME: got %q err=%v", mime, err)
	}
	if _, err := f.Fetch(t.Context(), "http://image.example.test/private"); err == nil {
		t.Fatal("redirect to loopback was accepted")
	}
}

func TestPublicIP(t *testing.T) {
	for _, raw := range []string{"127.0.0.1", "127.255.255.1", "::1", "10.0.0.1", "172.16.0.1", "192.168.1.1", "fc00::1", "169.254.169.254", "fe80::1", "100.64.0.1", "100.127.255.254", "224.0.0.1", "ff02::1", "0.0.0.0", "::", "::ffff:127.0.0.1", "::ffff:192.168.1.1", "::ffff:100.64.0.1"} {
		if publicIP(netip.MustParseAddr(raw)) {
			t.Errorf("forbidden IP accepted: %s", raw)
		}
	}
	for _, raw := range []string{"93.184.216.34", "2606:4700:4700::1111", "::ffff:8.8.8.8"} {
		if !publicIP(netip.MustParseAddr(raw)) {
			t.Errorf("public IP rejected: %s", raw)
		}
	}
}

func TestSafeDialPinsCheckedIP(t *testing.T) {
	for _, mixed := range []bool{false, true} {
		t.Run(map[bool]string{false: "public", true: "mixed DNS rejected"}[mixed], func(t *testing.T) {
			lookups := 0
			dialed := ""
			lookup := lookupFunc(func(context.Context, string, string) ([]netip.Addr, error) {
				lookups++
				ips := []netip.Addr{netip.MustParseAddr("93.184.216.34")}
				if mixed {
					ips = append(ips, netip.MustParseAddr("127.0.0.1"))
				}
				return ips, nil
			})
			_, err := safeDial(lookup, func(_ context.Context, _ string, address string) (net.Conn, error) {
				dialed = address
				return nil, errors.New("stop")
			})(t.Context(), "tcp", "example.test:443")
			if err == nil || lookups != 1 || (!mixed && dialed != "93.184.216.34:443") || (mixed && dialed != "") {
				t.Fatalf("dial: got address=%q lookups=%d err=%v", dialed, lookups, err)
			}
		})
	}
}

func TestFetcherRejectsLocalAndRedirects(t *testing.T) {
	var called atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called.Store(true)
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("image"))
	}))
	defer server.Close()
	if _, err := NewFetcher().Fetch(t.Context(), server.URL); err == nil || called.Load() {
		t.Fatal("production fetcher reached a loopback server")
	}
	for _, source := range []string{"file:///tmp/image.png", "https://user:pass@example.test/image", "https://example.test/#fragment"} {
		if _, err := NewFetcher().Fetch(t.Context(), source); err == nil {
			t.Errorf("invalid source accepted: %s", source)
		}
	}
	var redirects atomic.Int32
	redirectServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirects.Add(1)
		http.Redirect(w, r, "/again", http.StatusFound)
	}))
	defer redirectServer.Close()
	f := NewFetcher()
	f.client.Transport = http.DefaultTransport
	if _, err := f.Fetch(t.Context(), redirectServer.URL); err == nil || redirects.Load() != 6 {
		t.Fatalf("redirect limit: got calls=%d err=%v, want error after 6 requests", redirects.Load(), err)
	}
	for _, tt := range []struct {
		name   string
		target string
		secret string
	}{
		{"redirect to ftp scheme", "ftp://example.test/image.png", ""},
		{"redirect to file scheme", "file:///etc/passwd", ""},
		{"redirect with credentials", "https://user:pass@elsewhere.test/image.png", "user:pass"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			badRedirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, tt.target, http.StatusFound)
			}))
			defer badRedirect.Close()
			fetcher := NewFetcher()
			fetcher.client.Transport = http.DefaultTransport
			_, err := fetcher.Fetch(t.Context(), badRedirect.URL)
			if err == nil {
				t.Fatalf("redirect to %q: got err=nil, want error", tt.target)
			}
			if tt.secret != "" && strings.Contains(err.Error(), tt.secret) {
				t.Fatalf("redirect error leaked secret %q: %v", tt.secret, err)
			}
		})
	}
}

func TestSafeDialErrorsAndFallback(t *testing.T) {
	for _, tt := range []struct {
		name    string
		address string
		lookup  lookupFunc
		wantErr bool
	}{
		{
			name:    "invalid host port",
			address: "missing-port",
			lookup:  func(context.Context, string, string) ([]netip.Addr, error) { return nil, nil },
			wantErr: true,
		},
		{
			name:    "lookup error",
			address: "example.test:443",
			lookup:  func(context.Context, string, string) ([]netip.Addr, error) { return nil, errors.New("dns down") },
			wantErr: true,
		},
		{
			name:    "no addresses",
			address: "example.test:443",
			lookup:  func(context.Context, string, string) ([]netip.Addr, error) { return nil, nil },
			wantErr: true,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := safeDial(tt.lookup, func(context.Context, string, string) (net.Conn, error) {
				t.Fatal("dial should not be called")
				return nil, nil
			})(t.Context(), "tcp", tt.address)
			if (err != nil) != tt.wantErr {
				t.Fatalf("safeDial(%q): got err=%v, wantErr=%t", tt.address, err, tt.wantErr)
			}
		})
	}
}

func TestFetcherResponseLimitsAndStatus(t *testing.T) {
	for _, tt := range []struct {
		name    string
		handler http.HandlerFunc
		wantErr error
	}{
		{
			name:    "non-200 status",
			handler: func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) },
		},
		{
			name: "oversized Content-Length",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Length", strconv.Itoa(MaxImageBytes+1))
				w.WriteHeader(http.StatusOK)
			},
			wantErr: ErrInvalidImage,
		},
		{
			name: "oversized chunked body",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusOK)
				chunk := bytes.Repeat([]byte("a"), 1<<20)
				for range 16 {
					if _, err := w.Write(chunk); err != nil {
						return
					}
				}
			},
			wantErr: ErrInvalidImage,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(tt.handler)
			defer server.Close()
			f := NewFetcher()
			f.client.Transport = http.DefaultTransport
			_, err := f.Fetch(t.Context(), server.URL)
			if err == nil {
				t.Fatal("Fetch: got err=nil, want error")
			}
			if tt.wantErr != nil && !errors.Is(err, tt.wantErr) {
				t.Fatalf("Fetch error: got %v, want %v", err, tt.wantErr)
			}
		})
	}
}

func TestFetcherTimeoutVsCallerContext(t *testing.T) {
	for _, tt := range []struct {
		name          string
		flushHeaders  bool
		clientTimeout time.Duration
		callerCancel  bool
		callerTimeout time.Duration
		wantCtxErr    error
	}{
		{name: "per-image header timeout", flushHeaders: false, clientTimeout: 40 * time.Millisecond},
		{name: "per-image body timeout", flushHeaders: true, clientTimeout: 40 * time.Millisecond},
		{name: "caller canceled", flushHeaders: false, clientTimeout: 5 * time.Second, callerCancel: true, wantCtxErr: context.Canceled},
		{name: "caller deadline exceeded", flushHeaders: true, clientTimeout: 5 * time.Second, callerTimeout: 40 * time.Millisecond, wantCtxErr: context.DeadlineExceeded},
	} {
		t.Run(tt.name, func(t *testing.T) {
			release := make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tt.flushHeaders {
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write([]byte("partial"))
					if flusher, ok := w.(http.Flusher); ok {
						flusher.Flush()
					}
				}
				select {
				case <-release:
				case <-r.Context().Done():
				}
			}))
			defer func() {
				close(release)
				server.Close()
			}()

			f := NewFetcher()
			f.client.Transport = http.DefaultTransport
			f.client.Timeout = tt.clientTimeout

			ctx := t.Context()
			var cancel context.CancelFunc
			switch {
			case tt.callerCancel:
				ctx, cancel = context.WithCancel(ctx)
				time.AfterFunc(30*time.Millisecond, cancel)
				defer cancel()
			case tt.callerTimeout > 0:
				ctx, cancel = context.WithTimeout(ctx, tt.callerTimeout)
				defer cancel()
			}

			_, err := f.Fetch(ctx, server.URL)
			if err == nil {
				t.Fatal("Fetch: got err=nil, want timeout/cancellation error")
			}
			if tt.wantCtxErr != nil {
				if !errors.Is(err, tt.wantCtxErr) {
					t.Fatalf("caller context error: got %v, want %v", err, tt.wantCtxErr)
				}
				return
			}
			if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
				t.Fatalf("per-image timeout must not wrap context error: got %v", err)
			}
		})
	}
}
