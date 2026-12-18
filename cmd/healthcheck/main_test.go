package main

import (
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

func TestHealthcheck(t *testing.T) {
	serve := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			w.WriteHeader(404)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
	server := httptest.NewServer(serve)
	defer server.Close()
	secure := httptest.NewTLSServer(serve)
	defer secure.Close()
	failed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(503) }))
	defer failed.Close()
	redirect := httptest.NewServer(http.RedirectHandler(server.URL+"/healthz", http.StatusFound))
	defer redirect.Close()
	file := filepath.Join(t.TempDir(), "cert.pem")
	write := func(data []byte) {
		t.Helper()
		if err := os.WriteFile(file, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	pemCert := func(data []byte) []byte { return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: data}) }
	check := func(s *httptest.Server, want bool) {
		t.Helper()
		u, err := url.Parse(s.URL)
		if err != nil {
			t.Fatal(err)
		}
		t.Setenv("SERVER_PORT", u.Port())
		if got := healthy(); got != want {
			t.Fatalf("%s healthy=%t, want %t", s.URL, got, want)
		}
	}
	t.Setenv("USE_TLS", "false")
	check(server, true)
	check(failed, false)
	check(redirect, false)
	t.Setenv("USE_TLS", "true")
	t.Setenv("TLS_CERT_FILE", file)
	check(secure, false)
	write([]byte("invalid"))
	check(secure, false)
	write(pemCert([]byte("invalid")))
	check(secure, false)
	wrong := append([]byte(nil), secure.Certificate().Raw...)
	wrong[len(wrong)-1] ^= 1
	write(pemCert(wrong))
	check(secure, false)
	write(pemCert(secure.Certificate().Raw))
	check(secure, true)
}
