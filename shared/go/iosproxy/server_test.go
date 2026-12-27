package iosproxy

import (
	"bufio"
	"crypto/tls"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"rhodes.local/postsrewrite"
)

func TestServeMITMInterceptsTargetSNI(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "rhodes-posts.json")
	if err := os.WriteFile(configPath, []byte(`{"version":1,"kind":"rhodes-posts","posts":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := postsrewrite.NewRewriterStore(postsrewrite.RewriterOptions{
		TargetHost: "example.invalid",
		ConfigPath: configPath,
	})
	if err != nil {
		t.Fatal(err)
	}
	identity, err := NewWitnessIdentity(true)
	if err != nil {
		t.Fatal(err)
	}
	cache := NewOriginChainCache()
	cache.entries["example.invalid"] = originChainEntry{
		fetched: time.Now(),
		certs:   [][]byte{append([]byte(nil), identity.leafDER...)},
	}
	server := &Server{
		Identity:    identity,
		Origins:     cache,
		Targets:     map[string]struct{}{"example.invalid": {}},
		TargetOrder: []string{"example.invalid"},
		Rewriter:    store,
		Transport:   NewTransport(false),
		Logger:      log.New(io.Discard, "", 0),
	}

	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer serverConn.Close()
		hello, sni, err := ReadClientHello(serverConn)
		if err != nil {
			t.Errorf("ReadClientHello: %v", err)
			return
		}
		if sni != "example.invalid" {
			t.Errorf("SNI = %q, want example.invalid", sni)
			return
		}
		server.ServeMITM(serverConn, hello, sni)
	}()

	_ = clientConn.SetDeadline(time.Now().Add(10 * time.Second))
	client := tls.Client(clientConn, &tls.Config{ServerName: "example.invalid", InsecureSkipVerify: true})
	if err := client.Handshake(); err != nil {
		t.Fatalf("client handshake: %v", err)
	}
	if _, err := io.WriteString(client, "GET /__rhodes/assets/missing HTTP/1.1\r\nHost: example.invalid\r\nConnection: close\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(client), nil)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, body = %q", resp.StatusCode, body)
	}
	<-done
}
