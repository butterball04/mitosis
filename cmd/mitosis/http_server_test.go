package main

import (
	"net/http"
	"testing"
)

func TestNewAPIServerHasBoundedTimeouts(t *testing.T) {
	server := newAPIServer("127.0.0.1:8400", http.NewServeMux())
	if server.ReadHeaderTimeout <= 0 {
		t.Error("ReadHeaderTimeout must be bounded")
	}
	if server.ReadTimeout <= 0 {
		t.Error("ReadTimeout must be bounded")
	}
	if server.WriteTimeout <= 0 {
		t.Error("WriteTimeout must be bounded")
	}
	if server.IdleTimeout <= 0 {
		t.Error("IdleTimeout must be bounded")
	}
}
