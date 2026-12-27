package main

import (
	"bufio"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"rhodes.local/iosproxy"
)

func TestHandleConnectionRejectsNonConnect(t *testing.T) {
	client, proxy := net.Pipe()
	defer client.Close()
	app := &iosproxy.Server{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		handleConnection(app, proxy)
	}()
	_ = client.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.WriteString(client, "GET / HTTP/1.1\r\nHost: example.invalid\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	response, err := io.ReadAll(client)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(response), "HTTPS CONNECT proxy only") {
		t.Fatalf("unexpected response: %q", response)
	}
	<-done
}

func TestHandleConnectionRelaysNonTargetSNI(t *testing.T) {
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "relayed")
	}))
	defer upstream.Close()
	parsed, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}

	client, proxy := net.Pipe()
	defer client.Close()
	app := &iosproxy.Server{Targets: map[string]struct{}{"target.invalid": {}}}
	go handleConnection(app, proxy)
	_ = client.SetDeadline(time.Now().Add(10 * time.Second))

	if _, err := fmt.Fprintf(client, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", parsed.Host, parsed.Host); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(client)
	status, err := reader.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(status, "200") {
		t.Fatalf("CONNECT status = %q", status)
	}
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		if strings.TrimSpace(line) == "" {
			break
		}
	}

	tlsConn := tls.Client(client, &tls.Config{ServerName: "example.invalid", InsecureSkipVerify: true})
	if err := tlsConn.Handshake(); err != nil {
		t.Fatalf("client TLS handshake: %v", err)
	}
	if _, err := io.WriteString(tlsConn, "GET / HTTP/1.1\r\nHost: example.invalid\r\nConnection: close\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(tlsConn), nil)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != "relayed" {
		t.Fatalf("relayed body = %q", body)
	}
}
