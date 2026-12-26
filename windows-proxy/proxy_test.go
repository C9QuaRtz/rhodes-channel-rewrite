package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rhodes.local/postsrewrite"
	"rhodes.local/postsrewrite/certgen"
)

func startTestProxy(t *testing.T, cfgPath string) (string, *postsrewrite.PostsRewriter, []byte, func()) {
	t.Helper()
	return startTestProxyWithTransport(t, cfgPath, nil)
}

func startTestProxyWithTransport(t *testing.T, cfgPath string, transport *http.Transport) (string, *postsrewrite.PostsRewriter, []byte, func()) {
	t.Helper()
	store, err := postsrewrite.NewRewriterStore(postsrewrite.RewriterOptions{
		TargetHost: "ak-webview.hypergryph.com",
		ConfigPath: cfgPath,
	})
	if err != nil {
		t.Fatalf("NewRewriterStore: %v", err)
	}
	certDir := t.TempDir()
	if _, err := certgen.Ensure(certDir, "ak-webview.hypergryph.com"); err != nil {
		t.Fatalf("certgen.Ensure: %v", err)
	}
	cert, err := certgen.LoadCertificate(certDir, "ak-webview.hypergryph.com")
	if err != nil {
		t.Fatalf("certgen.LoadCertificate: %v", err)
	}
	caPEM, err := os.ReadFile(filepath.Join(certDir, "ca.crt"))
	if err != nil {
		t.Fatalf("read generated CA: %v", err)
	}
	if transport == nil {
		transport = &http.Transport{
			Proxy:              nil,
			ForceAttemptHTTP2:  false,
			DisableCompression: true,
			TLSClientConfig:    &tls.Config{MinVersion: tls.VersionTLS12},
		}
	}
	app := &proxyApp{
		serverCert:  cert,
		targets:     map[string]struct{}{"ak-webview.hypergryph.com": {}},
		targetOrder: []string{"ak-webview.hypergryph.com"},
		rewriter:    store,
		transport:   transport,
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	app.pacProxy = advertiseAddress(ln)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go app.handleConn(conn)
		}
	}()
	return "http://" + ln.Addr().String(), store.Get(), caPEM, func() {
		ln.Close()
		transport.CloseIdleConnections()
	}
}

type testImage struct {
	data []byte
	mime string
}

func makePNG(t *testing.T, w, h int) testImage {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{R: uint8(x * 17), G: uint8(y * 13), B: 120, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return testImage{data: buf.Bytes(), mime: "image/png"}
}

func b64(data []byte) string {
	return base64.StdEncoding.EncodeToString(data)
}

func testModePost(
	t *testing.T,
	id, mode string,
	index any,
	replaceID any,
	author string,
	timestamp int64,
	img testImage,
	content string,
) map[string]any {
	t.Helper()
	return map[string]any{
		"id":            id,
		"mode":          mode,
		"index":         index,
		"time":          "2026-12-25T20:00:00+08:00",
		"timestamp":     timestamp,
		"replacePostId": replaceID,
		"author": map[string]any{
			"name":      author,
			"nameColor": nil,
			"avatar":    map[string]any{"mime": "image/png", "data": b64(img.data)},
		},
		"content": content,
		"images": []any{
			map[string]any{"mime": "image/png", "data": b64(img.data), "width": 10, "height": 10},
		},
	}
}

func writeConfigFile(t *testing.T, path string, payload any) {
	t.Helper()
	data, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal config: %v", err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
}

func testMITMClient(t *testing.T, proxyAddr string, caPEM []byte) *http.Client {
	t.Helper()
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(caPEM) {
		t.Fatal("parse CA certificate")
	}
	proxyURL, err := url.Parse(proxyAddr)
	if err != nil {
		t.Fatalf("parse proxy URL: %v", err)
	}
	transport := &http.Transport{
		Proxy:             http.ProxyURL(proxyURL),
		ForceAttemptHTTP2: false,
		TLSClientConfig:   &tls.Config{RootCAs: roots},
	}
	t.Cleanup(transport.CloseIdleConnections)
	return &http.Client{Transport: transport, Timeout: 10 * time.Second}
}

func writeTestConfig(t *testing.T) string {
	t.Helper()
	img := makePNG(t, 10, 10)
	cfgPath := filepath.Join(t.TempDir(), "rhodes-posts.json")
	writeConfigFile(t, cfgPath, map[string]any{
		"version": 1,
		"posts": []any{
			testModePost(t, "newA", "insert", 0, nil, "A", 1000, img, "hello"),
		},
	})
	return cfgPath
}

func TestProxyMITMWithTrustedCA(t *testing.T) {
	proxyAddr, rw, caPEM, shutdown := startTestProxy(t, writeTestConfig(t))
	defer shutdown()
	client := testMITMClient(t, proxyAddr, caPEM)

	urls := rw.AssetURLs()
	if len(urls) == 0 {
		t.Fatal("no assets in rewriter")
	}
	assetName := strings.TrimPrefix(urls[0], "https://ak-webview.hypergryph.com"+postsrewrite.AssetPathPrefix)
	asset, ok := rw.LookupAsset(assetName)
	if !ok {
		t.Fatalf("asset %s missing", assetName)
	}
	resp, err := client.Get("https://ak-webview.hypergryph.com/__rhodes/assets/" + assetName)
	if err != nil {
		t.Fatalf("asset GET through MITM: %v", err)
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatalf("read asset response: %v", err)
	}
	if resp.StatusCode != http.StatusOK || !bytes.Equal(body, asset.Data) {
		t.Fatalf("asset response status=%d len=%d, want 200 len=%d", resp.StatusCode, len(body), len(asset.Data))
	}

	for _, tc := range []struct {
		method string
		want   bool
	}{
		{http.MethodPost, true},
		{http.MethodDelete, false},
	} {
		req, err := http.NewRequest(tc.method,
			"https://ak-webview.hypergryph.com/sub-server/communication-channel/api/posts/newA/favorite", nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s favorite through MITM: %v", tc.method, err)
		}
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s favorite status = %d body=%s", tc.method, resp.StatusCode, raw)
		}
		var payload struct {
			Code int `json:"code"`
			Data struct {
				Favorited bool `json:"favorited"`
			} `json:"data"`
		}
		if err := json.Unmarshal(raw, &payload); err != nil {
			t.Fatalf("decode %s favorite: %v body=%s", tc.method, err, raw)
		}
		if payload.Code != 0 || payload.Data.Favorited != tc.want {
			t.Fatalf("%s favorite payload = %+v, want favorited=%v", tc.method, payload, tc.want)
		}
	}
}

func TestProxyPlainHTTPAndHealth(t *testing.T) {
	proxyAddr, _, _, shutdown := startTestProxy(t, writeTestConfig(t))
	defer shutdown()

	// Health endpoint is answered by the proxy itself.
	directClient := &http.Client{
		Transport: &http.Transport{Proxy: nil},
		Timeout:   5 * time.Second,
	}
	resp, err := directClient.Get(proxyAddr + "/__rhodes/health")
	if err != nil {
		t.Fatalf("health request: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"windows-proxy"`) {
		t.Fatalf("health response status=%d body=%s", resp.StatusCode, body)
	}

	pacResp, err := directClient.Get(proxyAddr + "/proxy.pac")
	if err != nil {
		t.Fatalf("PAC request: %v", err)
	}
	pacBody, _ := io.ReadAll(pacResp.Body)
	pacResp.Body.Close()
	pacText := string(pacBody)
	if pacResp.StatusCode != http.StatusOK ||
		!strings.Contains(pacText, "FindProxyForURL") ||
		!strings.Contains(pacText, "ak-webview.hypergryph.com") ||
		!strings.Contains(pacText, "PROXY "+strings.TrimPrefix(proxyAddr, "http://")) ||
		!strings.Contains(pacText, "return 'DIRECT'") {
		t.Fatalf("unexpected PAC response status=%d body=%s", pacResp.StatusCode, pacText)
	}

	// Plain HTTP absolute-form requests are forwarded to the origin.
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "plain-"+r.URL.Path)
	}))
	defer upstream.Close()
	proxyURL, _ := url.Parse(proxyAddr)
	client := &http.Client{
		Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)},
		Timeout:   5 * time.Second,
	}
	resp, err = client.Get(upstream.URL + "/hello")
	if err != nil {
		t.Fatalf("plain HTTP through proxy: %v", err)
	}
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "plain-/hello" {
		t.Fatalf("plain HTTP response status=%d body=%q", resp.StatusCode, body)
	}
}

func TestProxyTunnelsOtherSNI(t *testing.T) {
	proxyAddr, _, _, shutdown := startTestProxy(t, writeTestConfig(t))
	defer shutdown()

	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "tunneled")
	}))
	defer upstream.Close()
	upstreamURL, _ := url.Parse(upstream.URL)
	targetURL := "https://localhost:" + upstreamURL.Port() + "/"

	proxyURL, _ := url.Parse(proxyAddr)
	client := &http.Client{
		Transport: &http.Transport{
			Proxy:           http.ProxyURL(proxyURL),
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		},
		Timeout: 10 * time.Second,
	}
	resp, err := client.Get(targetURL)
	if err != nil {
		t.Fatalf("tunneled request: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "tunneled" {
		t.Fatalf("tunneled response status=%d body=%q", resp.StatusCode, body)
	}
}

func TestProxyFeedCacheRevalidationAndSyntheticFavorites(t *testing.T) {
	feedBody := func(ids ...string) []byte {
		posts := make([]any, 0, len(ids))
		for _, id := range ids {
			posts = append(posts, map[string]any{"id": id})
		}
		payload := map[string]any{
			"code": 0,
			"msg":  "",
			"data": map[string]any{
				"posts":      posts,
				"nextCursor": "",
				"hasMore":    false,
			},
		}
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatalf("marshal feed: %v", err)
		}
		return raw
	}
	var sawConditional bool
	var favoriteWrites int
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			favoriteWrites++
		}
		if r.Header.Get("If-None-Match") != "" || r.Header.Get("If-Modified-Since") != "" {
			sawConditional = true
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("ETag", `W/"feed-etag"`)
		w.Header().Set("Last-Modified", "Sat, 26 Dec 2026 10:00:00 GMT")
		w.Header().Set("Cache-Control", "max-age=0")
		switch r.URL.Path {
		case postsrewrite.CategoriesPath:
			_, _ = w.Write([]byte(`{"code":0,"data":{"categories":[]}}`))
			return
		case postsrewrite.EmojisPath:
			_, _ = w.Write([]byte(`{"code":0,"data":{"emojis":[]}}`))
			return
		}
		if r.URL.Query().Get("category") == "favorites" {
			_, _ = w.Write(feedBody("OFFICIAL_2"))
			return
		}
		_, _ = w.Write(feedBody("OFFICIAL_1"))
	}))
	defer upstream.Close()
	upstreamAddr := upstream.Listener.Addr().String()
	transport := &http.Transport{
		Proxy:              nil,
		ForceAttemptHTTP2:  false,
		DisableCompression: true,
		TLSClientConfig:    &tls.Config{InsecureSkipVerify: true},
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, upstreamAddr)
		},
	}
	proxyAddr, _, caPEM, shutdown := startTestProxyWithTransport(t, writeTestConfig(t), transport)
	defer shutdown()
	client := testMITMClient(t, proxyAddr, caPEM)

	decodePosts := func(raw []byte) ([]string, map[string]bool) {
		t.Helper()
		var payload struct {
			Code int `json:"code"`
			Data struct {
				Posts []struct {
					ID          string `json:"id"`
					IsFavorited bool   `json:"isFavorited"`
				} `json:"posts"`
			} `json:"data"`
		}
		if err := json.Unmarshal(raw, &payload); err != nil {
			t.Fatalf("decode feed: %v body=%s", err, raw)
		}
		ids := make([]string, 0, len(payload.Data.Posts))
		favorited := make(map[string]bool, len(payload.Data.Posts))
		for _, post := range payload.Data.Posts {
			ids = append(ids, post.ID)
			favorited[post.ID] = post.IsFavorited
		}
		return ids, favorited
	}
	getFeed := func(category string, conditional bool) ([]string, map[string]bool, *http.Response) {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet,
			"https://ak-webview.hypergryph.com/sub-server/communication-channel/api/posts?category="+category+"&limit=20", nil)
		if err != nil {
			t.Fatal(err)
		}
		if conditional {
			req.Header.Set("If-None-Match", `W/"feed-etag"`)
			req.Header.Set("If-Modified-Since", "Sat, 26 Dec 2026 10:00:00 GMT")
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s feed request: %v", category, err)
		}
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s feed status=%d body=%s", category, resp.StatusCode, raw)
		}
		ids, favorited := decodePosts(raw)
		return ids, favorited, resp
	}

	ids, _, resp := getFeed("favorites", true)
	if sawConditional {
		t.Fatal("conditional feed headers reached upstream")
	}
	if strings.Join(ids, ",") != "OFFICIAL_2" {
		t.Fatalf("favorites ids before like = %v", ids)
	}
	if resp.Header.Get("ETag") != "" || resp.Header.Get("Last-Modified") != "" {
		t.Fatalf("response validators survived: ETag=%q Last-Modified=%q",
			resp.Header.Get("ETag"), resp.Header.Get("Last-Modified"))
	}
	if resp.Header.Get("Cache-Control") != "no-store, max-age=0" {
		t.Fatalf("Cache-Control = %q", resp.Header.Get("Cache-Control"))
	}

	sawConditional = false
	for _, tc := range []struct {
		path string
		body string
	}{
		{postsrewrite.CategoriesPath, `{"code":0,"data":{"categories":[]}}`},
		{postsrewrite.EmojisPath, `{"code":0,"data":{"emojis":[]}}`},
	} {
		req, err := http.NewRequest(http.MethodGet, "https://ak-webview.hypergryph.com"+tc.path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("If-None-Match", `W/"feed-etag"`)
		req.Header.Set("If-Modified-Since", "Sat, 26 Dec 2026 10:00:00 GMT")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s request: %v", tc.path, err)
		}
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || string(raw) != tc.body {
			t.Fatalf("%s status=%d body=%q", tc.path, resp.StatusCode, raw)
		}
		if resp.Header.Get("ETag") != "" || resp.Header.Get("Last-Modified") != "" {
			t.Fatalf("%s validators survived", tc.path)
		}
		if resp.Header.Get("Cache-Control") != "no-store, max-age=0" {
			t.Fatalf("%s Cache-Control = %q", tc.path, resp.Header.Get("Cache-Control"))
		}
	}
	if sawConditional {
		t.Fatal("conditional headers reached upstream for refresh APIs")
	}

	favoriteReq, err := http.NewRequest(http.MethodPost,
		"https://ak-webview.hypergryph.com/sub-server/communication-channel/api/posts/newA/favorite", nil)
	if err != nil {
		t.Fatal(err)
	}
	favoriteResp, err := client.Do(favoriteReq)
	if err != nil {
		t.Fatalf("favorite POST: %v", err)
	}
	_, _ = io.ReadAll(favoriteResp.Body)
	favoriteResp.Body.Close()
	if favoriteResp.StatusCode != http.StatusOK || favoriteWrites != 0 {
		t.Fatalf("favorite status=%d upstreamWrites=%d", favoriteResp.StatusCode, favoriteWrites)
	}

	ids, favorited, _ := getFeed("all", false)
	if strings.Join(ids, ",") != "newA,OFFICIAL_1" || !favorited["newA"] {
		t.Fatalf("all after like ids=%v favorited=%v", ids, favorited)
	}
	ids, favorited, _ = getFeed("favorites", true)
	if strings.Join(ids, ",") != "newA,OFFICIAL_2" || !favorited["newA"] {
		t.Fatalf("favorites after like ids=%v favorited=%v", ids, favorited)
	}

	unfavoriteReq, err := http.NewRequest(http.MethodDelete,
		"https://ak-webview.hypergryph.com/sub-server/communication-channel/api/posts/newA/favorite", nil)
	if err != nil {
		t.Fatal(err)
	}
	unfavoriteResp, err := client.Do(unfavoriteReq)
	if err != nil {
		t.Fatalf("favorite DELETE: %v", err)
	}
	_, _ = io.ReadAll(unfavoriteResp.Body)
	unfavoriteResp.Body.Close()
	if unfavoriteResp.StatusCode != http.StatusOK || favoriteWrites != 0 {
		t.Fatalf("unfavorite status=%d upstreamWrites=%d", unfavoriteResp.StatusCode, favoriteWrites)
	}
	ids, favorited, _ = getFeed("all", false)
	if strings.Join(ids, ",") != "newA,OFFICIAL_1" || favorited["newA"] {
		t.Fatalf("all after unlike ids=%v favorited=%v", ids, favorited)
	}
	ids, _, _ = getFeed("favorites", false)
	if strings.Join(ids, ",") != "OFFICIAL_2" {
		t.Fatalf("favorites after unlike ids=%v", ids)
	}
}
