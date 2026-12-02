package main

import (
	"crypto/x509"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestTempoTLSInsecure(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	for _, setting := range []string{"false", "true"} {
		t.Run(setting, func(t *testing.T) {
			client, err := tempoClient(setting)
			if err != nil {
				t.Fatal(err)
			}
			defer client.CloseIdleConnections()
			resp, err := client.Get(server.URL)
			if setting == "false" {
				var untrusted x509.UnknownAuthorityError
				if !errors.As(err, &untrusted) {
					t.Fatalf("expected unknown authority error, got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusNoContent {
				t.Fatal(resp.StatusCode)
			}
		})
	}
	if _, err := tempoClient("invalid"); err == nil {
		t.Fatal("accepted an invalid TLS setting")
	}
}
