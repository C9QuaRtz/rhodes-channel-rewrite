package iosproxy

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rhodes.local/postsrewrite"
)

func TestReadClientHelloExtractsSNI(t *testing.T) {
	clientConn, proxyConn := net.Pipe()
	defer proxyConn.Close()
	defer clientConn.Close()
	_ = proxyConn.SetDeadline(time.Now().Add(5 * time.Second))

	done := make(chan struct{})
	go func() {
		defer close(done)
		client := tls.Client(clientConn, &tls.Config{
			ServerName:         "example.invalid",
			InsecureSkipVerify: true,
		})
		_ = client.Handshake()
		_ = clientConn.Close()
	}()

	raw, sni, err := ReadClientHello(proxyConn)
	if err != nil {
		t.Fatalf("ReadClientHello: %v", err)
	}
	if sni != "example.invalid" {
		t.Fatalf("SNI = %q, want example.invalid", sni)
	}
	if len(raw) < 5 || raw[0] != 0x16 {
		t.Fatalf("raw ClientHello was not preserved: %v", raw)
	}
	_ = proxyConn.Close()
	<-done
}

func TestParseTargetsNormalizesAndRejectsEmpty(t *testing.T) {
	targets, order, err := ParseTargets("Example.Invalid., example.invalid ,other.invalid")
	if err != nil {
		t.Fatal(err)
	}
	if len(targets) != 2 || len(order) != 2 || order[0] != "example.invalid" || order[1] != "other.invalid" {
		t.Fatalf("unexpected targets: %v %v", targets, order)
	}
	if _, _, err := ParseTargets(" , "); err == nil {
		t.Fatal("empty target list should fail")
	}
}

func TestMarkReadRewriteReturnsUpdatedBody(t *testing.T) {
	const tinyPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="
	dir := t.TempDir()
	configPath := filepath.Join(dir, "rhodes-posts.json")
	config := map[string]any{
		"version": 1,
		"kind":    "rhodes-posts",
		"placement": map[string]any{
			"officialIndex": 0,
		},
		"posts": []any{
			map[string]any{
				"id":        "NEW_A",
				"mode":      "insert",
				"index":     0,
				"timestamp": 1000,
				"author": map[string]any{
					"name":      "Tester",
					"nameColor": nil,
					"avatar":    map[string]any{"mime": "image/png", "data": tinyPNG},
				},
				"content": "hello",
				"images": []any{
					map[string]any{"mime": "image/png", "data": tinyPNG, "width": 1, "height": 1},
				},
			},
		},
	}
	encoded, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, encoded, 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := postsrewrite.NewRewriterStore(postsrewrite.RewriterOptions{
		TargetHost: "example.invalid",
		ConfigPath: configPath,
	})
	if err != nil {
		t.Fatal(err)
	}
	rw := store.Get()
	feed := []byte(`{"code":0,"data":{"posts":[{"id":"OFFICIAL_1"}],"nextCursor":"","hasMore":false}}`)
	if _, _, err := rw.PatchFeed(feed, url.Values{"category": {"all"}}); err != nil {
		t.Fatalf("seed official id: %v", err)
	}

	req, err := http.NewRequest(http.MethodPost, "https://example.invalid"+postsrewrite.MarkReadPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	app := &Server{}
	handled, body := app.handleSyntheticWrites(&output, req, []byte(`{"lastSeenId":"NEW_A"}`), rw, false)
	if handled {
		t.Fatal("mark-read with known official id should be forwarded, not short-circuited")
	}
	if output.Len() != 0 {
		t.Fatalf("unexpected local response: %q", output.String())
	}
	if !strings.Contains(string(body), `"lastSeenId":"OFFICIAL_1"`) {
		t.Fatalf("rewritten mark-read body = %s", body)
	}
}
