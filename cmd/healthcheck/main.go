// Package main checks the local liveness endpoint for Docker HEALTHCHECK.
package main

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"net"
	"net/http"
	"os"
	"strings"
	"time"
)

func main() {
	if !healthy() {
		os.Exit(1)
	}
}

func healthy() bool {
	port := os.Getenv("SERVER_PORT")
	if port == "" {
		port = "8081"
	}
	scheme := "http"
	transport := &http.Transport{DisableKeepAlives: true}
	if os.Getenv("USE_TLS") == "true" {
		scheme = "https"
		data, err := os.ReadFile(os.Getenv("TLS_CERT_FILE"))
		if err != nil {
			return false
		}
		block, _ := pem.Decode(data)
		if block == nil || block.Type != "CERTIFICATE" {
			return false
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return false
		}
		// Dial only loopback, even if the certificate names a public hostname.
		// Trust just the configured leaf and verify its SAN and validity period.
		name := "127.0.0.1"
		if len(cert.DNSNames) > 0 {
			name = strings.Replace(cert.DNSNames[0], "*.", "healthcheck.", 1)
		} else if len(cert.IPAddresses) > 0 {
			name = cert.IPAddresses[0].String()
		}
		roots := x509.NewCertPool()
		roots.AddCert(cert)
		transport.TLSClientConfig = &tls.Config{RootCAs: roots, ServerName: name, MinVersion: tls.VersionTLS12}
	}
	client := http.Client{Transport: transport, Timeout: 2500 * time.Millisecond, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Get(scheme + "://" + net.JoinHostPort("127.0.0.1", port) + "/healthz")
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}
