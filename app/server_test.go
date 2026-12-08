package app

import (
	"net/http"
	"testing"
)

func TestNewHTTPServerWriteTimeoutExceedsRequestTimeout(t *testing.T) {
	server := newHTTPServer(":0", http.NotFoundHandler())

	if server.WriteTimeout <= requestTimeout {
		t.Fatalf("WriteTimeout %s must exceed request timeout %s", server.WriteTimeout, requestTimeout)
	}
}
