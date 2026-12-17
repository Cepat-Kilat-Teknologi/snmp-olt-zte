package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/config"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/driver"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/handler"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/reqctx"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/utils"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/pkg/logger"
	"github.com/gosnmp/gosnmp"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

type stubResolver struct {
	fn    func(ctx context.Context, network, host string) ([]netip.Addr, error)
	calls int
}

func (r *stubResolver) LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error) {
	r.calls++
	return r.fn(ctx, network, host)
}

func newCapturedZapLogger(buf *bytes.Buffer) *zap.Logger {
	enc := zapcore.NewJSONEncoder(zap.NewProductionEncoderConfig())
	core := zapcore.NewCore(enc, zapcore.AddSync(buf), zapcore.DebugLevel)
	return zap.New(core)
}

func TestSNMPTester_Authorization(t *testing.T) {
	t.Run("non-admin principal receives 403 standard error envelope", func(t *testing.T) {
		probeCalled := false
		resolver := &stubResolver{
			fn: func(_ context.Context, _, _ string) ([]netip.Addr, error) {
				t.Error("resolver must not be called for unauthorized principal")
				return nil, nil
			},
		}
		tester := &snmpTester{
			resolver: resolver,
			probe: func(_ context.Context, _ string, _ uint16, _ string) (string, error) {
				probeCalled = true
				return "12345", nil
			},
		}

		req := httptest.NewRequest(http.MethodPost, "/api/v1/test",
			strings.NewReader(`{"host":"192.0.2.10","community":"public"}`))
		ctx := reqctx.WithRequestID(req.Context(), "req-403-test")
		ctx = reqctx.WithPrincipal(ctx, reqctx.Principal{UserID: 7, Admin: false})
		req = req.WithContext(ctx)

		rr := httptest.NewRecorder()
		tester.ServeHTTP(rr, req)

		if rr.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403 (body=%s)", rr.Code, rr.Body.String())
		}
		if probeCalled {
			t.Error("probe must not be called for non-admin principal")
		}
		var resp utils.ErrorResponse
		if err := json.NewDecoder(rr.Body).Decode(&resp); err != nil {
			t.Fatalf("decode error envelope: %v", err)
		}
		if resp.Code != http.StatusForbidden || resp.Status != "Forbidden" || resp.ErrorCode != "FORBIDDEN" {
			t.Errorf("unexpected error envelope: %+v", resp)
		}
		if resp.RequestID != "req-403-test" {
			t.Errorf("request_id = %q, want req-403-test", resp.RequestID)
		}
	})

	t.Run("admin principal is allowed", func(t *testing.T) {
		tester := &snmpTester{
			resolver: &stubResolver{},
			probe: func(_ context.Context, ip string, port uint16, _ string) (string, error) {
				if ip != "192.0.2.10" || port != 161 {
					t.Errorf("probe got (%q, %d), want (192.0.2.10, 161)", ip, port)
				}
				return "999", nil
			},
		}

		req := httptest.NewRequest(http.MethodPost, "/api/v1/test",
			strings.NewReader(`{"host":"192.0.2.10","community":"public"}`))
		req = req.WithContext(reqctx.WithPrincipal(req.Context(), reqctx.Principal{UserID: 0, Admin: true}))
		rr := httptest.NewRecorder()
		tester.ServeHTTP(rr, req)

		if rr.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body=%s)", rr.Code, rr.Body.String())
		}
	})

	t.Run("no principal preserves legacy and open mode behavior", func(t *testing.T) {
		tester := &snmpTester{
			resolver: &stubResolver{},
			probe: func(_ context.Context, _ string, _ uint16, _ string) (string, error) {
				return "42", nil
			},
		}

		req := httptest.NewRequest(http.MethodPost, "/api/v1/test",
			strings.NewReader(`{"host":"192.0.2.10","community":"public"}`))
		rr := httptest.NewRecorder()
		tester.ServeHTTP(rr, req)

		if rr.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body=%s)", rr.Code, rr.Body.String())
		}
	})
}

func TestSNMPTester_RouterAuthIntegration(t *testing.T) {
	users := map[string]reqctx.Principal{
		"userKey":  {UserID: 1, Admin: false},
		"adminKey": {UserID: 0, Admin: true},
	}

	h := handler.NewOnuHandler(&mockOnuUsecase{})
	multiRouter := loadRoutesMulti(
		[]oltRoute{{id: "c320", userID: 1, handler: h, boardPons: map[int]int{1: 16}}},
		"c320", nil, users, "",
	)

	reg := NewOLTRegistry(&config.Config{}, nil, "")
	regRouter := loadRoutesWithRegistry(reg, nil, users, "")

	legacyRouter := loadRoutesMulti(
		[]oltRoute{{id: "c320", handler: h, boardPons: map[int]int{1: 16}}},
		"c320", nil, nil, "legacy-secret",
	)

	openRouter := loadRoutesMulti(
		[]oltRoute{{id: "c320", handler: h, boardPons: map[int]int{1: 16}}},
		"c320", nil, nil, "",
	)

	cases := []struct {
		name   string
		router http.Handler
		apiKey string
		body   string
		want   int
	}{
		{"multi non-admin -> 403", multiRouter, "userKey", `{"host":"127.0.0.1","community":"public"}`, http.StatusForbidden},
		{"multi bad key -> 401", multiRouter, "wrong", `{"host":"127.0.0.1","community":"public"}`, http.StatusUnauthorized},
		{"multi admin blocked IP -> 400", multiRouter, "adminKey", `{"host":"127.0.0.1","community":"public"}`, http.StatusBadRequest},
		{"registry non-admin -> 403", regRouter, "userKey", `{"host":"127.0.0.1","community":"public"}`, http.StatusForbidden},
		{"registry admin blocked IP -> 400", regRouter, "adminKey", `{"host":"127.0.0.1","community":"public"}`, http.StatusBadRequest},
		{"legacy valid key blocked IP -> 400", legacyRouter, "legacy-secret", `{"host":"127.0.0.1","community":"public"}`, http.StatusBadRequest},
		{"legacy wrong key -> 401", legacyRouter, "bad", `{"host":"127.0.0.1","community":"public"}`, http.StatusUnauthorized},
		{"open mode blocked IP -> 400", openRouter, "", `{"host":"127.0.0.1","community":"public"}`, http.StatusBadRequest},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/v1/test", strings.NewReader(tc.body))
			if tc.apiKey != "" {
				req.Header.Set("X-API-Key", tc.apiKey)
			}
			rr := httptest.NewRecorder()
			tc.router.ServeHTTP(rr, req)
			if rr.Code != tc.want {
				t.Fatalf("status = %d, want %d (body=%s)", rr.Code, tc.want, rr.Body.String())
			}
		})
	}
}

func TestSNMPTester_InputAndPortValidation(t *testing.T) {
	cases := []struct {
		name     string
		body     string
		wantCode int
		wantPort uint16
	}{
		{"invalid json", "not json", http.StatusBadRequest, 0},
		{"missing host and community", `{"host":"","community":""}`, http.StatusBadRequest, 0},
		{"whitespace host", `{"host":"   ","community":"public"}`, http.StatusBadRequest, 0},
		{"missing community", `{"host":"192.0.2.10","community":""}`, http.StatusBadRequest, 0},
		{"port zero rejected", `{"host":"192.0.2.10","port":0,"community":"public"}`, http.StatusBadRequest, 0},
		{"negative port rejected", `{"host":"192.0.2.10","port":-1,"community":"public"}`, http.StatusBadRequest, 0},
		{"port above 65535 rejected", `{"host":"192.0.2.10","port":65536,"community":"public"}`, http.StatusBadRequest, 0},
		{"omitted port defaults to 161", `{"host":"192.0.2.10","community":"public"}`, http.StatusOK, 161},
		{"null port defaults to 161", `{"host":"192.0.2.10","port":null,"community":"public"}`, http.StatusOK, 161},
		{"min valid port 1", `{"host":"192.0.2.10","port":1,"community":"public"}`, http.StatusOK, 1},
		{"max valid port 65535", `{"host":"192.0.2.10","port":65535,"community":"public"}`, http.StatusOK, 65535},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotPort uint16
			tester := &snmpTester{
				resolver: &stubResolver{},
				probe: func(_ context.Context, _ string, port uint16, _ string) (string, error) {
					gotPort = port
					return "100", nil
				},
			}

			req := httptest.NewRequest(http.MethodPost, "/api/v1/test", strings.NewReader(tc.body))
			rr := httptest.NewRecorder()
			tester.ServeHTTP(rr, req)

			if rr.Code != tc.wantCode {
				t.Fatalf("status = %d, want %d (body=%s)", rr.Code, tc.wantCode, rr.Body.String())
			}
			if tc.wantCode == http.StatusOK && gotPort != tc.wantPort {
				t.Errorf("probe port = %d, want %d", gotPort, tc.wantPort)
			}
		})
	}
}

func TestSNMPTester_BlockedAddresses(t *testing.T) {
	blocked := []struct {
		name string
		host string
	}{
		{"ipv4 loopback", "127.0.0.1"},
		{"ipv4 loopback high", "127.255.255.254"},
		{"ipv6 loopback", "::1"},
		{"ipv4-mapped loopback", "::ffff:127.0.0.1"},
		{"ipv4 unspecified", "0.0.0.0"},
		{"ipv4 this-network", "0.1.2.3"},
		{"ipv6 unspecified", "::"},
		{"ipv4-mapped unspecified", "::ffff:0.0.0.0"},
		{"ipv4 link-local metadata", "169.254.169.254"},
		{"ipv4 link-local other", "169.254.1.2"},
		{"ipv6 link-local unicast", "fe80::1"},
		{"ipv4-mapped metadata", "::ffff:169.254.169.254"},
		{"ipv4 link-local multicast", "224.0.0.1"},
		{"ipv6 link-local multicast", "ff02::1"},
		{"ipv4-mapped link-local multicast", "::ffff:224.0.0.1"},
		{"ipv6 interface-local multicast", "ff01::1"},
		{"ipv4 multicast", "239.0.0.1"},
		{"ipv6 multicast", "ff0e::1"},
		{"ipv4-mapped multicast", "::ffff:239.0.0.1"},
		{"ipv4 broadcast", "255.255.255.255"},
		{"ipv4-mapped broadcast", "::ffff:255.255.255.255"},
		{"aws ipv6 metadata", "fd00:ec2::254"},
		{"cgnat", "100.64.1.1"},
		{"ietf protocol assignments", "192.0.0.8"},
		{"nat64 embedded ipv4", "64:ff9b::a00:1"},
		{"6to4 embedded ipv4", "2002:a00:1::1"},
		{"teredo", "2001:0:4136:e378::1"},
		{"scoped ipv6 address", "fd00::1%eth0"},
		{"scoped link-local ipv6", "fe80::1%eth0"},
	}

	for _, tc := range blocked {
		t.Run("literal/"+tc.name, func(t *testing.T) {
			probeCalled := false
			tester := &snmpTester{
				resolver: &stubResolver{
					fn: func(_ context.Context, _, _ string) ([]netip.Addr, error) {
						t.Errorf("resolver must not be called for literal IP %q", tc.host)
						return nil, nil
					},
				},
				probe: func(_ context.Context, _ string, _ uint16, _ string) (string, error) {
					probeCalled = true
					return "", nil
				},
			}

			body, _ := json.Marshal(map[string]any{"host": tc.host, "community": "public"})
			req := httptest.NewRequest(http.MethodPost, "/api/v1/test", bytes.NewReader(body))
			rr := httptest.NewRecorder()
			tester.ServeHTTP(rr, req)

			if rr.Code != http.StatusBadRequest {
				t.Fatalf("host %q: status = %d, want 400 (body=%s)", tc.host, rr.Code, rr.Body.String())
			}
			if probeCalled {
				t.Fatalf("host %q: probe was called for blocked address", tc.host)
			}
		})
	}

	t.Run("invalid zero addr from resolver rejected", func(t *testing.T) {
		tester := &snmpTester{
			resolver: &stubResolver{
				fn: func(_ context.Context, _, _ string) ([]netip.Addr, error) {
					return []netip.Addr{{}}, nil
				},
			},
			probe: func(_ context.Context, _ string, _ uint16, _ string) (string, error) {
				t.Fatal("probe must not be called")
				return "", nil
			},
		}

		req := httptest.NewRequest(http.MethodPost, "/api/v1/test",
			strings.NewReader(`{"host":"olt.example.test","community":"public"}`))
		rr := httptest.NewRecorder()
		tester.ServeHTTP(rr, req)

		if rr.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", rr.Code)
		}
	})
}

func TestSNMPTester_AllowedPrivateAndUnicastAddresses(t *testing.T) {
	allowed := []struct {
		name       string
		host       string
		wantDialIP string
	}{
		{"rfc1918 10/8", "10.0.0.1", "10.0.0.1"},
		{"rfc1918 172.16/12", "172.16.10.5", "172.16.10.5"},
		{"rfc1918 192.168/16", "192.168.1.1", "192.168.1.1"},
		{"ipv4-mapped rfc1918 unmaps", "::ffff:10.0.0.1", "10.0.0.1"},
		{"ipv6 ULA fc00", "fc00::1", "fc00::1"},
		{"ipv6 ULA fd00", "fd00::1", "fd00::1"},
		{"ipv6 ULA non-metadata ec2", "fd00:ec2::1", "fd00:ec2::1"},
		{"documentation ipv4", "192.0.2.10", "192.0.2.10"},
		{"documentation ipv6", "2001:db8::10", "2001:db8::10"},
	}

	for _, tc := range allowed {
		t.Run(tc.name, func(t *testing.T) {
			var dialedIP string
			tester := &snmpTester{
				resolver: &stubResolver{
					fn: func(_ context.Context, _, _ string) ([]netip.Addr, error) {
						t.Errorf("resolver must not be called for literal IP %q", tc.host)
						return nil, nil
					},
				},
				probe: func(_ context.Context, ip string, _ uint16, _ string) (string, error) {
					dialedIP = ip
					return "123456", nil
				},
			}

			body, _ := json.Marshal(map[string]any{"host": tc.host, "community": "public"})
			req := httptest.NewRequest(http.MethodPost, "/api/v1/test", bytes.NewReader(body))
			rr := httptest.NewRecorder()
			tester.ServeHTTP(rr, req)

			if rr.Code != http.StatusOK {
				t.Fatalf("host %q: status = %d, want 200 (body=%s)", tc.host, rr.Code, rr.Body.String())
			}
			if dialedIP != tc.wantDialIP {
				t.Errorf("dialedIP = %q, want %q", dialedIP, tc.wantDialIP)
			}
		})
	}
}

func TestSNMPTester_DNSResolutionAndRebindingDefense(t *testing.T) {
	t.Run("resolves hostname once and dials validated IP", func(t *testing.T) {
		resolver := &stubResolver{
			fn: func(_ context.Context, network, host string) ([]netip.Addr, error) {
				if network != "ip" || host != "olt.example.test" {
					t.Errorf("LookupNetIP got (%q, %q)", network, host)
				}
				return []netip.Addr{
					netip.MustParseAddr("192.0.2.10"),
					netip.MustParseAddr("192.0.2.11"),
				}, nil
			},
		}
		var dialedIP string
		tester := &snmpTester{
			resolver: resolver,
			probe: func(_ context.Context, ip string, port uint16, _ string) (string, error) {
				dialedIP = ip
				if port != 1161 {
					t.Errorf("port = %d, want 1161", port)
				}
				return "5555", nil
			},
		}

		req := httptest.NewRequest(http.MethodPost, "/api/v1/test",
			strings.NewReader(`{"host":"olt.example.test","port":1161,"community":"public"}`))
		rr := httptest.NewRecorder()
		tester.ServeHTTP(rr, req)

		if rr.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body=%s)", rr.Code, rr.Body.String())
		}
		if resolver.calls != 1 {
			t.Errorf("resolver.calls = %d, want 1", resolver.calls)
		}
		if dialedIP != "192.0.2.10" {
			t.Errorf("dialedIP = %q, want validated IP 192.0.2.10 (not hostname)", dialedIP)
		}
	})

	t.Run("rejects multi-record response when any address is blocked", func(t *testing.T) {
		mixedCases := []struct {
			name  string
			addrs []netip.Addr
		}{
			{"good plus loopback", []netip.Addr{netip.MustParseAddr("192.0.2.10"), netip.MustParseAddr("127.0.0.1")}},
			{"good plus metadata", []netip.Addr{netip.MustParseAddr("192.0.2.10"), netip.MustParseAddr("169.254.169.254")}},
			{"good plus ipv6 metadata", []netip.Addr{netip.MustParseAddr("192.0.2.10"), netip.MustParseAddr("fd00:ec2::254")}},
			{"good plus mapped loopback", []netip.Addr{netip.MustParseAddr("192.0.2.10"), netip.MustParseAddr("::ffff:127.0.0.1")}},
		}

		for _, tc := range mixedCases {
			t.Run(tc.name, func(t *testing.T) {
				probeCalled := false
				tester := &snmpTester{
					resolver: &stubResolver{
						fn: func(_ context.Context, _, _ string) ([]netip.Addr, error) {
							return tc.addrs, nil
						},
					},
					probe: func(_ context.Context, _ string, _ uint16, _ string) (string, error) {
						probeCalled = true
						return "", nil
					},
				}

				req := httptest.NewRequest(http.MethodPost, "/api/v1/test",
					strings.NewReader(`{"host":"rebind.example.test","community":"public"}`))
				rr := httptest.NewRecorder()
				tester.ServeHTTP(rr, req)

				if rr.Code != http.StatusBadRequest {
					t.Fatalf("status = %d, want 400 (body=%s)", rr.Code, rr.Body.String())
				}
				if probeCalled {
					t.Fatal("probe must not be called when any resolved address is blocked")
				}
			})
		}
	})

	t.Run("DNS lookup error returns generic 502 and logs real error", func(t *testing.T) {
		var logBuf bytes.Buffer
		restore := logger.SetForTest(newCapturedZapLogger(&logBuf))
		defer restore()

		tester := &snmpTester{
			resolver: &stubResolver{
				fn: func(_ context.Context, _, _ string) ([]netip.Addr, error) {
					return nil, errors.New("lookup internal.corp on 198.51.100.53:53: no such host")
				},
			},
			probe: func(_ context.Context, _ string, _ uint16, _ string) (string, error) {
				t.Fatal("probe must not be called on DNS error")
				return "", nil
			},
		}

		const secretCommunity = "top-secret-comm-dns"
		req := httptest.NewRequest(http.MethodPost, "/api/v1/test",
			strings.NewReader(`{"host":"missing.example.test","community":"`+secretCommunity+`"}`))
		rr := httptest.NewRecorder()
		tester.ServeHTTP(rr, req)

		if rr.Code != http.StatusBadGateway {
			t.Fatalf("status = %d, want 502 (body=%s)", rr.Code, rr.Body.String())
		}
		var resp map[string]string
		if err := json.NewDecoder(rr.Body).Decode(&resp); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if resp["message"] != snmpTestGenericFailureMsg {
			t.Errorf("message = %q, want %q", resp["message"], snmpTestGenericFailureMsg)
		}
		if strings.Contains(rr.Body.String(), "198.51.100.53") || strings.Contains(rr.Body.String(), secretCommunity) {
			t.Errorf("response leaked internal error or community: %s", rr.Body.String())
		}
		logs := logBuf.String()
		if !strings.Contains(logs, "no such host") {
			t.Errorf("expected real DNS error in logs, got: %s", logs)
		}
		if strings.Contains(logs, secretCommunity) {
			t.Errorf("community string leaked in logs: %s", logs)
		}
	})

	t.Run("empty DNS result returns generic 502", func(t *testing.T) {
		tester := &snmpTester{
			resolver: &stubResolver{
				fn: func(_ context.Context, _, _ string) ([]netip.Addr, error) {
					return nil, nil
				},
			},
			probe: func(_ context.Context, _ string, _ uint16, _ string) (string, error) {
				t.Fatal("probe must not be called on empty DNS result")
				return "", nil
			},
		}

		req := httptest.NewRequest(http.MethodPost, "/api/v1/test",
			strings.NewReader(`{"host":"empty.example.test","community":"public"}`))
		rr := httptest.NewRecorder()
		tester.ServeHTTP(rr, req)

		if rr.Code != http.StatusBadGateway {
			t.Fatalf("status = %d, want 502 (body=%s)", rr.Code, rr.Body.String())
		}
	})
}

func TestSNMPTester_AllowedCIDRs(t *testing.T) {
	allowed := []netip.Prefix{
		netip.MustParsePrefix("192.0.2.0/24"),
		netip.MustParsePrefix("2001:db8::/32"),
	}

	cases := []struct {
		name     string
		host     string
		resolved []netip.Addr
		wantCode int
	}{
		{"ipv4 inside cidr", "192.0.2.50", nil, http.StatusOK},
		{"ipv4-mapped inside cidr", "::ffff:192.0.2.50", nil, http.StatusOK},
		{"ipv6 inside cidr", "2001:db8::9", nil, http.StatusOK},
		{"ipv4 outside cidr", "198.51.100.10", nil, http.StatusBadRequest},
		{"rfc1918 outside cidr", "10.0.0.1", nil, http.StatusBadRequest},
		{"hostname all inside cidr", "olt.example.test", []netip.Addr{netip.MustParseAddr("192.0.2.1"), netip.MustParseAddr("2001:db8::1")}, http.StatusOK},
		{"hostname one outside cidr", "olt.example.test", []netip.Addr{netip.MustParseAddr("192.0.2.1"), netip.MustParseAddr("198.51.100.1")}, http.StatusBadRequest},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tester := newSNMPTester(allowed)
			tester.resolver = &stubResolver{
				fn: func(_ context.Context, _, _ string) ([]netip.Addr, error) {
					return tc.resolved, nil
				},
			}
			tester.probe = func(_ context.Context, _ string, _ uint16, _ string) (string, error) {
				return "777", nil
			}

			body, _ := json.Marshal(map[string]any{"host": tc.host, "community": "public"})
			req := httptest.NewRequest(http.MethodPost, "/api/v1/test", bytes.NewReader(body))
			rr := httptest.NewRecorder()
			tester.ServeHTTP(rr, req)

			if rr.Code != tc.wantCode {
				t.Fatalf("status = %d, want %d (body=%s)", rr.Code, tc.wantCode, rr.Body.String())
			}
		})
	}

	t.Run("built-in blocklist still blocks loopback even if CIDR allows all", func(t *testing.T) {
		tester := newSNMPTester([]netip.Prefix{netip.MustParsePrefix("0.0.0.0/0")})
		tester.probe = func(_ context.Context, _ string, _ uint16, _ string) (string, error) {
			t.Fatal("probe must not be called for blocked address")
			return "", nil
		}

		for _, blocked := range []string{"127.0.0.1", "169.254.169.254"} {
			body, _ := json.Marshal(map[string]any{"host": blocked, "community": "public"})
			req := httptest.NewRequest(http.MethodPost, "/api/v1/test", bytes.NewReader(body))
			rr := httptest.NewRecorder()
			tester.ServeHTTP(rr, req)
			if rr.Code != http.StatusBadRequest {
				t.Fatalf("host %q: status = %d, want 400", blocked, rr.Code)
			}
		}
	})
}

func TestSNMPTester_ProbeFailureGenericMessageAndSafeLogging(t *testing.T) {
	var logBuf bytes.Buffer
	restore := logger.SetForTest(newCapturedZapLogger(&logBuf))
	defer restore()

	const secretCommunity = "super-secret-community-xyz"
	tester := &snmpTester{
		resolver: &stubResolver{},
		probe: func(_ context.Context, _ string, _ uint16, _ string) (string, error) {
			return "", errors.New("read udp 192.0.2.1:50000->192.0.2.10:161: i/o timeout")
		},
	}

	body, _ := json.Marshal(map[string]any{"host": "192.0.2.10", "community": secretCommunity})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/test", bytes.NewReader(body))
	req = req.WithContext(reqctx.WithRequestID(req.Context(), "req-probe-fail"))
	rr := httptest.NewRecorder()
	tester.ServeHTTP(rr, req)

	if rr.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502 (body=%s)", rr.Code, rr.Body.String())
	}

	var resp map[string]string
	if err := json.NewDecoder(rr.Body).Decode(&resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp["message"] != snmpTestGenericFailureMsg {
		t.Errorf("message = %q, want %q", resp["message"], snmpTestGenericFailureMsg)
	}
	if strings.Contains(rr.Body.String(), "i/o timeout") || strings.Contains(rr.Body.String(), "read udp") {
		t.Errorf("raw SNMP error leaked in response: %s", rr.Body.String())
	}
	if strings.Contains(rr.Body.String(), secretCommunity) {
		t.Errorf("community string leaked in response: %s", rr.Body.String())
	}

	logs := logBuf.String()
	if !strings.Contains(logs, "snmp_test_failed") || !strings.Contains(logs, "i/o timeout") {
		t.Errorf("expected real SNMP error in zap logs, got: %s", logs)
	}
	if !strings.Contains(logs, "req-probe-fail") {
		t.Errorf("expected request_id in zap logs, got: %s", logs)
	}
	if strings.Contains(logs, secretCommunity) {
		t.Errorf("community string leaked in zap logs: %s", logs)
	}
}

func TestDefaultSNMPProbe_ConnectError(t *testing.T) {
	_, err := defaultSNMPProbe(context.Background(), "", 0, "")
	if err == nil || !strings.Contains(err.Error(), "snmp connect") {
		t.Fatalf("defaultSNMPProbe error = %v, want wrapped snmp connect error", err)
	}
}

// scriptedSNMPAgent answers GET requests on loopback. reply maps a requested
// OID (no leading dot) to the PDU to return; a nil reply with empty=true sends
// a response with no varbinds.
func scriptedSNMPAgent(t *testing.T, reply func(oid string) (gosnmp.SnmpPDU, bool), empty bool) uint16 {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("udp: %v", err)
	}
	t.Cleanup(func() { _ = pc.Close() })
	dec := &gosnmp.GoSNMP{Version: gosnmp.Version2c, Community: "public"}
	go func() {
		buf := make([]byte, 4096)
		for {
			n, addr, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			req, err := dec.SnmpDecodePacket(buf[:n])
			if err != nil {
				continue
			}
			resp := &gosnmp.SnmpPacket{
				Version:   gosnmp.Version2c,
				Community: "public",
				PDUType:   gosnmp.GetResponse,
				RequestID: req.RequestID,
			}
			if !empty {
				for _, v := range req.Variables {
					pdu, ok := reply(strings.TrimPrefix(v.Name, "."))
					if !ok {
						pdu = gosnmp.SnmpPDU{Type: gosnmp.NoSuchObject}
					}
					pdu.Name = v.Name
					resp.Variables = append(resp.Variables, pdu)
				}
			}
			out, err := resp.MarshalMsg()
			if err != nil {
				continue
			}
			_, _ = pc.WriteTo(out, addr)
		}
	}()
	return uint16(pc.LocalAddr().(*net.UDPAddr).Port)
}

func TestDefaultSNMPProbeDetails_Detection(t *testing.T) {
	t.Setenv("SNMP_TIMEOUT_SECONDS", "1")
	t.Setenv("SNMP_RETRIES", "0")

	oidVal := func(v string) gosnmp.SnmpPDU {
		return gosnmp.SnmpPDU{Type: gosnmp.ObjectIdentifier, Value: v}
	}
	str := func(v string) gosnmp.SnmpPDU {
		return gosnmp.SnmpPDU{Type: gosnmp.OctetString, Value: []byte(v)}
	}
	ticks := gosnmp.SnmpPDU{Type: gosnmp.TimeTicks, Value: uint32(12345)}

	tests := []struct {
		name       string
		sysObject  string
		sysDescr   string
		model      string
		hiosoSig   string
		wantVendor string
		wantOK     bool
	}{
		{"nscrtv resolved to cdata epon by model", ".1.3.6.1.4.1.17409.1", "OLT", "FD1104S-B1", "", config.VendorCDataEPON, true},
		{"nscrtv model probe unavailable keeps hsgq", ".1.3.6.1.4.1.17409.1", "OLT", "", "", config.VendorHSGQEPON, true},
		{"unknown enterprise resolved to hioso by signature", ".1.3.6.1.4.1.99999.1", "generic", "", "HA7302 v1", config.VendorHiOSO, true},
		{"unknown enterprise without signature stays unsupported", ".1.3.6.1.4.1.99999.1", "generic", "", "", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			port := scriptedSNMPAgent(t, func(oid string) (gosnmp.SnmpPDU, bool) {
				switch oid {
				case "1.3.6.1.2.1.1.3.0":
					return ticks, true
				case "1.3.6.1.2.1.1.2.0":
					return oidVal(tt.sysObject), true
				case "1.3.6.1.2.1.1.1.0":
					return str(tt.sysDescr), true
				case driver.OIDCDataModel:
					return str(tt.model), tt.model != ""
				case driver.OIDHiOSOFirmwareSig:
					return str(tt.hiosoSig), tt.hiosoSig != ""
				}
				return gosnmp.SnmpPDU{}, false
			}, false)
			d, err := defaultSNMPProbeDetails(context.Background(), "127.0.0.1", port, "public")
			if err != nil {
				t.Fatalf("probe: %v", err)
			}
			if d.VendorSupported != tt.wantOK || (tt.wantOK && d.DetectedVendor != tt.wantVendor) {
				t.Fatalf("vendor=%q supported=%v, want %q/%v", d.DetectedVendor, d.VendorSupported, tt.wantVendor, tt.wantOK)
			}
		})
	}
}

func TestDefaultSNMPProbeDetails_EmptyResponse(t *testing.T) {
	t.Setenv("SNMP_TIMEOUT_SECONDS", "1")
	t.Setenv("SNMP_RETRIES", "0")
	port := scriptedSNMPAgent(t, nil, true)
	_, err := defaultSNMPProbeDetails(context.Background(), "127.0.0.1", port, "public")
	if err == nil || !strings.Contains(err.Error(), "empty response") {
		t.Fatalf("error = %v, want empty response", err)
	}
}
