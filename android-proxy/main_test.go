package main

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"rhodes.local/postsrewrite"
)

const tinyPNGBase64 = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

func makeConfig(t *testing.T, officialIndex int, posts ...map[string]any) string {
	t.Helper()
	payload := map[string]any{
		"version":    1,
		"kind":       "rhodes-posts",
		"exportedAt": "2026-12-25T00:00:00Z",
		"placement":  map[string]any{"officialIndex": officialIndex},
		"posts":      posts,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal config: %v", err)
	}
	return string(body)
}

func makePost(id string, timestamp int64, replacePostID, name, content string) map[string]any {
	post := map[string]any{
		"id":            id,
		"time":          time.UnixMilli(timestamp).UTC().Format(time.RFC3339Nano),
		"timestamp":     timestamp,
		"replacePostId": nil,
		"author": map[string]any{
			"name":      name,
			"nameColor": nil,
			"avatar": map[string]any{
				"mime": "image/png",
				"data": tinyPNGBase64,
			},
		},
		"content": content,
		"images": []map[string]any{
			{
				"mime":   "image/png",
				"data":   tinyPNGBase64,
				"width":  100,
				"height": 200,
			},
		},
	}
	if replacePostID != "" {
		post["replacePostId"] = replacePostID
	}
	return post
}

func officialPost(id string) map[string]any {
	return map[string]any{
		"id":               id,
		"type":             "pic",
		"title":            nil,
		"content":          "official " + id,
		"coverUrl":         "https://example.invalid/" + id + ".jpg",
		"coverAspectRatio": 1.0,
		"coverParams":      nil,
		"assets": []any{
			map[string]any{
				"type":   "image",
				"url":    "https://example.invalid/" + id + ".jpg",
				"width":  100,
				"height": 100,
			},
		},
		"author":        map[string]any{"name": "official", "avatar": "https://example.invalid/avatar.png"},
		"displayParams": map[string]any{"authorNameColor": nil, "detailAuthorNameColor": nil},
		"likedBy":       []any{},
		"categories":    []any{"cat"},
		"isFavorited":   false,
		"isNew":         false,
	}
}

func feedJSON(t *testing.T, posts ...map[string]any) []byte {
	t.Helper()
	items := make([]any, 0, len(posts))
	for _, post := range posts {
		items = append(items, post)
	}
	payload := map[string]any{
		"code": 0,
		"msg":  "",
		"data": map[string]any{
			"posts":      items,
			"nextCursor": "cursor-next",
			"hasMore":    true,
		},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal feed: %v", err)
	}
	return body
}

func responseWithBody(status int, body []byte, headers map[string]string) *http.Response {
	header := http.Header{}
	for name, value := range headers {
		header.Set(name, value)
	}
	return &http.Response{
		StatusCode:    status,
		Header:        header,
		Body:          io.NopCloser(bytes.NewReader(body)),
		ContentLength: int64(len(body)),
	}
}

func newTestServer(t *testing.T, configBody string, upstream http.RoundTripper) (*localServer, string) {
	t.Helper()
	configPath := filepath.Join(t.TempDir(), "posts.json")
	if configBody == "" {
		configBody = makeConfig(t, 0)
	}
	if err := os.WriteFile(configPath, []byte(configBody), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	logger := log.New(io.Discard, "", 0)
	if upstream == nil {
		upstream = roundTripFunc(func(request *http.Request) (*http.Response, error) {
			return responseWithBody(http.StatusOK, []byte(`{"code":0,"data":{"posts":[]}}`), map[string]string{"Content-Type": "application/json"}), nil
		})
	}
	store, err := postsrewrite.NewRewriterStore(postsrewrite.RewriterOptions{
		TargetHost: postsrewrite.DefaultTargetHost,
		ConfigPath: configPath,
		Logger:     logger,
	})
	if err != nil {
		t.Fatalf("NewRewriterStore: %v", err)
	}
	server := &localServer{
		upstream: upstream,
		logger:   logger,
		posts:    store,
	}
	return server, configPath
}

func decodeFeed(t *testing.T, body []byte) map[string]any {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var payload map[string]any
	if err := dec.Decode(&payload); err != nil {
		t.Fatalf("decode feed: %v", err)
	}
	return payload
}

func feedPosts(t *testing.T, payload map[string]any) []map[string]any {
	t.Helper()
	data := payload["data"].(map[string]any)
	rawPosts := data["posts"].([]any)
	posts := make([]map[string]any, 0, len(rawPosts))
	for _, raw := range rawPosts {
		posts = append(posts, raw.(map[string]any))
	}
	return posts
}

func postIDs(t *testing.T, payload map[string]any) []string {
	t.Helper()
	posts := feedPosts(t, payload)
	ids := make([]string, 0, len(posts))
	for _, post := range posts {
		id, _ := post["id"].(string)
		ids = append(ids, id)
	}
	return ids
}

func TestServeHTTPFeedPatchAndGzip(t *testing.T) {
	configBody := makeConfig(t, 0, makePost("NEW_A", 1000, "", "A", "hello"))
	feed := feedJSON(t, officialPost("OFFICIAL_1"), officialPost("OFFICIAL_2"))

	t.Run("plain", func(t *testing.T) {
		var sawIdentity bool
		server, _ := newTestServer(t, configBody, roundTripFunc(func(request *http.Request) (*http.Response, error) {
			if request.URL.Host != postsrewrite.DefaultTargetHost {
				t.Errorf("upstream host = %q", request.URL.Host)
			}
			if request.Header.Get("Accept-Encoding") == "identity" {
				sawIdentity = true
			}
			return responseWithBody(http.StatusOK, feed, map[string]string{
				"Content-Type": "application/json",
				"ETag":         `"abc"`,
			}), nil
		}))
		request := httptest.NewRequest(http.MethodGet, "https://"+postsrewrite.DefaultTargetHost+postsrewrite.FeedPath+"?category=all&limit=20", nil)
		recorder := httptest.NewRecorder()
		server.ServeHTTP(recorder, request)
		response := recorder.Result()
		body, _ := io.ReadAll(response.Body)
		if response.StatusCode != http.StatusOK {
			t.Fatalf("status = %d", response.StatusCode)
		}
		if !sawIdentity {
			t.Fatalf("feed request did not force Accept-Encoding: identity")
		}
		if response.Header.Get("Content-Encoding") != "" {
			t.Fatalf("unexpected Content-Encoding %q", response.Header.Get("Content-Encoding"))
		}
		if response.Header.Get("ETag") != "" {
			t.Fatalf("ETag should be stripped")
		}
		if response.Header.Get("Cache-Control") != "no-store, max-age=0" {
			t.Fatalf("Cache-Control = %q", response.Header.Get("Cache-Control"))
		}
		if response.ContentLength != int64(len(body)) || response.Header.Get("Content-Length") != strconv.Itoa(len(body)) {
			t.Fatalf("content length mismatch: %d vs %d", response.ContentLength, len(body))
		}
		ids := postIDs(t, decodeFeed(t, body))
		if strings.Join(ids, ",") != "NEW_A,OFFICIAL_1,OFFICIAL_2" {
			t.Fatalf("ids = %v", ids)
		}
	})

	t.Run("gzip", func(t *testing.T) {
		var compressed bytes.Buffer
		zw := gzip.NewWriter(&compressed)
		_, _ = zw.Write(feed)
		_ = zw.Close()
		server, _ := newTestServer(t, configBody, roundTripFunc(func(request *http.Request) (*http.Response, error) {
			return responseWithBody(http.StatusOK, compressed.Bytes(), map[string]string{
				"Content-Type":     "application/json",
				"Content-Encoding": "gzip",
			}), nil
		}))
		request := httptest.NewRequest(http.MethodGet, "https://"+postsrewrite.DefaultTargetHost+postsrewrite.FeedPath+"?category=all", nil)
		recorder := httptest.NewRecorder()
		server.ServeHTTP(recorder, request)
		response := recorder.Result()
		body, _ := io.ReadAll(response.Body)
		if response.Header.Get("Content-Encoding") != "" {
			t.Fatalf("Content-Encoding should be stripped for patched feed")
		}
		ids := postIDs(t, decodeFeed(t, body))
		if strings.Join(ids, ",") != "NEW_A,OFFICIAL_1,OFFICIAL_2" {
			t.Fatalf("ids = %v", ids)
		}
	})

	t.Run("unchanged_gzip_normalized", func(t *testing.T) {
		var compressed bytes.Buffer
		zw := gzip.NewWriter(&compressed)
		_, _ = zw.Write(feed)
		_ = zw.Close()
		emptyConfig := makeConfig(t, 0)
		server, _ := newTestServer(t, emptyConfig, roundTripFunc(func(request *http.Request) (*http.Response, error) {
			return responseWithBody(http.StatusOK, compressed.Bytes(), map[string]string{
				"Content-Type":     "application/json",
				"Content-Encoding": "gzip",
				"ETag":             `W/"old"`,
				"Last-Modified":    "Sat, 26 Dec 2026 10:00:00 GMT",
			}), nil
		}))
		request := httptest.NewRequest(http.MethodGet, "https://"+postsrewrite.DefaultTargetHost+postsrewrite.FeedPath+"?category=all", nil)
		recorder := httptest.NewRecorder()
		server.ServeHTTP(recorder, request)
		response := recorder.Result()
		body, _ := io.ReadAll(response.Body)
		if response.Header.Get("Content-Encoding") != "" {
			t.Fatalf("Content-Encoding should be stripped from decoded unchanged feed")
		}
		if response.Header.Get("ETag") != "" || response.Header.Get("Last-Modified") != "" {
			t.Fatalf("cache validators were not stripped: ETag=%q Last-Modified=%q",
				response.Header.Get("ETag"), response.Header.Get("Last-Modified"))
		}
		if response.Header.Get("Cache-Control") != "no-store, max-age=0" {
			t.Fatalf("Cache-Control = %q", response.Header.Get("Cache-Control"))
		}
		if !bytes.Equal(body, feed) {
			t.Fatalf("unchanged decoded feed body mismatch")
		}
	})
}

func TestEmptyConfigKeepsFeedAndForcesRefreshHeaders(t *testing.T) {
	var upstreamCalls atomic.Int32
	feed := feedJSON(t, officialPost("OFFICIAL_1"))
	server, _ := newTestServer(t, "", roundTripFunc(func(request *http.Request) (*http.Response, error) {
		upstreamCalls.Add(1)
		if request.Method == http.MethodGet && request.URL.Path == postsrewrite.FeedPath && request.Header.Get("Accept-Encoding") != "identity" {
			t.Errorf("%s %s Accept-Encoding = %q, want identity", request.Method, request.URL.Path, request.Header.Get("Accept-Encoding"))
		}
		return responseWithBody(http.StatusOK, feed, map[string]string{
			"Content-Type":  "application/json",
			"ETag":          `W/"empty-config"`,
			"Cache-Control": "max-age=60",
		}), nil
	}))

	getReq := httptest.NewRequest(http.MethodGet, "https://"+postsrewrite.DefaultTargetHost+postsrewrite.FeedPath+"?category=all", nil)
	getRec := httptest.NewRecorder()
	server.ServeHTTP(getRec, getReq)
	if getRec.Code != http.StatusOK || !bytes.Equal(getRec.Body.Bytes(), feed) {
		t.Fatalf("empty config feed changed: status=%d body=%s", getRec.Code, getRec.Body.String())
	}
	if getRec.Header().Get("Cache-Control") != "no-store, max-age=0" || getRec.Header().Get("ETag") != "" {
		t.Fatalf("refresh headers not normalized: Cache-Control=%q ETag=%q",
			getRec.Header().Get("Cache-Control"), getRec.Header().Get("ETag"))
	}

	favReq := httptest.NewRequest(http.MethodPost, "https://"+postsrewrite.DefaultTargetHost+postsrewrite.FavoritePathBase+"NEW_A/favorite", nil)
	favRec := httptest.NewRecorder()
	server.ServeHTTP(favRec, favReq)
	if upstreamCalls.Load() != 2 {
		t.Fatalf("upstream calls = %d, want 2", upstreamCalls.Load())
	}

	assetReq := httptest.NewRequest(http.MethodGet, "https://"+postsrewrite.DefaultTargetHost+postsrewrite.AssetPathPrefix+"x.png", nil)
	assetRec := httptest.NewRecorder()
	server.ServeHTTP(assetRec, assetReq)
	if assetRec.Code != http.StatusNotFound || upstreamCalls.Load() != 2 {
		t.Fatalf("asset without config: status=%d upstream=%d", assetRec.Code, upstreamCalls.Load())
	}
}

func TestAssetRoute(t *testing.T) {
	configBody := makeConfig(t, 0, makePost("NEW_A", 1000, "", "A", "hello"))
	server, _ := newTestServer(t, configBody, nil)
	rw := server.posts.Get()
	if !rw.HasConfig() {
		t.Fatalf("config not loaded")
	}
	urls := rw.AssetURLs()
	if len(urls) != 1 {
		t.Fatalf("asset urls = %v, want 1 (avatar and image deduplicate)", urls)
	}
	expectedURL := urls[0]
	wantPrefix := "https://" + postsrewrite.DefaultTargetHost + postsrewrite.AssetPathPrefix
	if !strings.HasPrefix(expectedURL, wantPrefix) || !strings.HasSuffix(expectedURL, ".png") {
		t.Fatalf("asset url = %q", expectedURL)
	}
	name := strings.TrimPrefix(expectedURL, wantPrefix)
	asset, ok := rw.LookupAsset(name)
	if !ok {
		t.Fatalf("asset %s missing", name)
	}
	decoded, err := base64.StdEncoding.DecodeString(tinyPNGBase64)
	if err != nil {
		t.Fatalf("decode tiny png: %v", err)
	}
	if !bytes.Equal(asset.Data, decoded) {
		t.Fatalf("asset data mismatch")
	}

	request := httptest.NewRequest(http.MethodGet, "https://"+postsrewrite.DefaultTargetHost+postsrewrite.AssetPathPrefix+name, nil)
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	response := recorder.Result()
	body, _ := io.ReadAll(response.Body)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("asset status = %d", response.StatusCode)
	}
	if response.Header.Get("Content-Type") != "image/png" {
		t.Fatalf("Content-Type = %q", response.Header.Get("Content-Type"))
	}
	if response.Header.Get("Cache-Control") != "public, max-age=31536000, immutable" {
		t.Fatalf("Cache-Control = %q", response.Header.Get("Cache-Control"))
	}
	if !bytes.Equal(body, decoded) {
		t.Fatalf("asset body mismatch")
	}

	headRequest := httptest.NewRequest(http.MethodHead, "https://"+postsrewrite.DefaultTargetHost+postsrewrite.AssetPathPrefix+name, nil)
	headRecorder := httptest.NewRecorder()
	server.ServeHTTP(headRecorder, headRequest)
	if headRecorder.Code != http.StatusOK || headRecorder.Body.Len() != 0 {
		t.Fatalf("HEAD asset failed: status=%d body=%d", headRecorder.Code, headRecorder.Body.Len())
	}
	if headRecorder.Header().Get("Content-Length") != strconv.Itoa(len(decoded)) {
		t.Fatalf("HEAD Content-Length = %q", headRecorder.Header().Get("Content-Length"))
	}

	for _, path := range []string{postsrewrite.AssetPathPrefix + "missing.png", postsrewrite.AssetPathPrefix + "a/b.png", postsrewrite.AssetPathPrefix} {
		req := httptest.NewRequest(http.MethodGet, "https://"+postsrewrite.DefaultTargetHost+path, nil)
		rec := httptest.NewRecorder()
		server.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET %s status = %d, want 404", path, rec.Code)
		}
	}
}

func TestMarkReadRewriteAndFallback(t *testing.T) {
	configBody := makeConfig(t, 0, makePost("NEW_A", 1000, "", "A", "hello"))
	feed := feedJSON(t, officialPost("OFFICIAL_1"), officialPost("OFFICIAL_2"))

	var markReadBodies [][]byte
	server, _ := newTestServer(t, configBody, roundTripFunc(func(request *http.Request) (*http.Response, error) {
		switch {
		case request.Method == http.MethodGet && request.URL.Path == postsrewrite.FeedPath:
			return responseWithBody(http.StatusOK, feed, map[string]string{"Content-Type": "application/json"}), nil
		case request.Method == http.MethodPost && request.URL.Path == postsrewrite.MarkReadPath:
			body, _ := io.ReadAll(request.Body)
			markReadBodies = append(markReadBodies, body)
			return responseWithBody(http.StatusOK, []byte(`{"code":0,"data":null}`), map[string]string{"Content-Type": "application/json"}), nil
		default:
			return responseWithBody(http.StatusNotFound, nil, nil), nil
		}
	}))

	feedRequest := httptest.NewRequest(http.MethodGet, "https://"+postsrewrite.DefaultTargetHost+postsrewrite.FeedPath+"?category=all", nil)
	feedRecorder := httptest.NewRecorder()
	server.ServeHTTP(feedRecorder, feedRequest)

	syntheticBody := `{"lastSeenId":"NEW_A","extra":"kept"}`
	request := httptest.NewRequest(http.MethodPost, "https://"+postsrewrite.DefaultTargetHost+postsrewrite.MarkReadPath, strings.NewReader(syntheticBody))
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("mark-read status = %d", recorder.Code)
	}
	if len(markReadBodies) != 1 {
		t.Fatalf("upstream mark-read calls = %d, want 1", len(markReadBodies))
	}
	var forwarded map[string]any
	if err := json.Unmarshal(markReadBodies[0], &forwarded); err != nil {
		t.Fatalf("decode forwarded body: %v", err)
	}
	if forwarded["lastSeenId"] != "OFFICIAL_1" || forwarded["extra"] != "kept" {
		t.Fatalf("forwarded body = %#v", forwarded)
	}

	officialBody := `{"lastSeenId":"REAL_ID"}`
	request2 := httptest.NewRequest(http.MethodPost, "https://"+postsrewrite.DefaultTargetHost+postsrewrite.MarkReadPath, strings.NewReader(officialBody))
	recorder2 := httptest.NewRecorder()
	server.ServeHTTP(recorder2, request2)
	if len(markReadBodies) != 2 || string(markReadBodies[1]) != officialBody {
		t.Fatalf("official mark-read body altered: %q", markReadBodies)
	}

	// If the real first official post is not known yet, handle mark-read locally.
	freshServer, _ := newTestServer(t, configBody, roundTripFunc(func(request *http.Request) (*http.Response, error) {
		if request.URL.Path == postsrewrite.MarkReadPath {
			t.Fatalf("mark-read must not be forwarded without an official fallback id")
		}
		return responseWithBody(http.StatusInternalServerError, nil, nil), nil
	}))
	request3 := httptest.NewRequest(http.MethodPost, "https://"+postsrewrite.DefaultTargetHost+postsrewrite.MarkReadPath, strings.NewReader(syntheticBody))
	recorder3 := httptest.NewRecorder()
	freshServer.ServeHTTP(recorder3, request3)
	if recorder3.Code != http.StatusOK {
		t.Fatalf("local mark-read status = %d", recorder3.Code)
	}
	var localPayload map[string]any
	if err := json.Unmarshal(recorder3.Body.Bytes(), &localPayload); err != nil {
		t.Fatalf("decode local response: %v", err)
	}
	if localPayload["code"].(float64) != 0 || localPayload["msg"] != "" {
		t.Fatalf("local response = %#v", localPayload)
	}
}

func TestFavoriteShortCircuit(t *testing.T) {
	configBody := makeConfig(t, 0,
		makePost("NEW_A", 1000, "", "A", "hello"),
		makePost("REPLACED", 2000, "OFFICIAL_1", "B", "replacement"),
	)
	var upstreamCalls atomic.Int32
	server, _ := newTestServer(t, configBody, roundTripFunc(func(request *http.Request) (*http.Response, error) {
		upstreamCalls.Add(1)
		return responseWithBody(http.StatusOK, []byte(`{"code":0,"data":{"forwarded":true}}`), map[string]string{"Content-Type": "application/json"}), nil
	}))

	for _, method := range []string{http.MethodPost, http.MethodDelete} {
		request := httptest.NewRequest(method, "https://"+postsrewrite.DefaultTargetHost+postsrewrite.FavoritePathBase+"NEW_A/favorite", nil)
		recorder := httptest.NewRecorder()
		server.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s favorite status = %d", method, recorder.Code)
		}
		var payload map[string]any
		if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
			t.Fatalf("decode favorite response: %v", err)
		}
		data, ok := payload["data"].(map[string]any)
		if !ok || payload["code"].(float64) != 0 || payload["msg"] != "" {
			t.Fatalf("unexpected local favorite payload: %#v", payload)
		}
		wantFavorited := method == http.MethodPost
		if data["favorited"] != wantFavorited {
			t.Fatalf("%s favorite favorited = %v, want %v", method, data["favorited"], wantFavorited)
		}
	}
	if upstreamCalls.Load() != 0 {
		t.Fatalf("synthetic favorite reached upstream %d times", upstreamCalls.Load())
	}

	officialFavorite := httptest.NewRequest(http.MethodPost, "https://"+postsrewrite.DefaultTargetHost+postsrewrite.FavoritePathBase+"OFFICIAL_1/favorite", nil)
	officialRecorder := httptest.NewRecorder()
	server.ServeHTTP(officialRecorder, officialFavorite)
	if upstreamCalls.Load() != 1 {
		t.Fatalf("official favorite calls = %d, want 1", upstreamCalls.Load())
	}

	other := httptest.NewRequest(http.MethodPost, "https://"+postsrewrite.DefaultTargetHost+postsrewrite.FavoritePathBase+"NEW_A/other", nil)
	otherRecorder := httptest.NewRecorder()
	server.ServeHTTP(otherRecorder, other)
	if upstreamCalls.Load() != 2 {
		t.Fatalf("other endpoint calls = %d, want 2", upstreamCalls.Load())
	}
}

func TestHotReloadThroughProxy(t *testing.T) {
	feed := feedJSON(t, officialPost("OFFICIAL_1"))
	server, configPath := newTestServer(t, "", roundTripFunc(func(request *http.Request) (*http.Response, error) {
		return responseWithBody(http.StatusOK, feed, map[string]string{"Content-Type": "application/json"}), nil
	}))
	write := func(body string) {
		t.Helper()
		time.Sleep(20 * time.Millisecond)
		if err := os.WriteFile(configPath, []byte(body), 0o600); err != nil {
			t.Fatalf("write config: %v", err)
		}
	}
	firstIDs := func() string {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "https://"+postsrewrite.DefaultTargetHost+postsrewrite.FeedPath+"?category=all", nil)
		rec := httptest.NewRecorder()
		server.ServeHTTP(rec, req)
		return strings.Join(postIDs(t, decodeFeed(t, rec.Body.Bytes())), ",")
	}

	if got := firstIDs(); got != "OFFICIAL_1" {
		t.Fatalf("initial passthrough ids = %q", got)
	}
	write(makeConfig(t, 0, makePost("NEW_A", 1000, "", "A", "one")))
	if got := firstIDs(); got != "NEW_A,OFFICIAL_1" {
		t.Fatalf("first config ids = %q", got)
	}
	write(makeConfig(t, 0, makePost("NEW_BBBB", 2000, "", "B", "second version")))
	if got := firstIDs(); got != "NEW_BBBB,OFFICIAL_1" {
		t.Fatalf("reloaded ids = %q", got)
	}
	write(`{"version":1,"kind":"rhodes-posts","posts":[{"id":"BROKEN"}]}`)
	if got := firstIDs(); got != "NEW_BBBB,OFFICIAL_1" {
		t.Fatalf("invalid config should keep previous, ids = %q", got)
	}
	if err := os.Remove(configPath); err != nil {
		t.Fatalf("remove config: %v", err)
	}
	if got := firstIDs(); got != "NEW_BBBB,OFFICIAL_1" {
		t.Fatalf("removed config should keep previous, ids = %q", got)
	}
	write(makeConfig(t, 0, makePost("NEW_CCCCCC", 3000, "", "C", "third version")))
	if got := firstIDs(); got != "NEW_CCCCCC,OFFICIAL_1" {
		t.Fatalf("restored config ids = %q", got)
	}
}

func TestPageForwardedToUpstream(t *testing.T) {
	page := []byte("<!doctype html><html><body>Synthetic upstream page</body></html>")
	server, _ := newTestServer(t, makeConfig(t, 0), roundTripFunc(func(request *http.Request) (*http.Response, error) {
		if request.URL.Path != "/page/communication-channel" {
			t.Fatalf("upstream path = %q", request.URL.Path)
		}
		return responseWithBody(http.StatusOK, page, map[string]string{"Content-Type": "text/html; charset=utf-8"}), nil
	}))
	request := httptest.NewRequest(http.MethodGet, "https://"+postsrewrite.DefaultTargetHost+"/page/communication-channel", nil)
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || !bytes.Equal(recorder.Body.Bytes(), page) {
		t.Fatalf("page response: %d %q", recorder.Code, recorder.Body.String())
	}
	if recorder.Header().Get("X-Local-Replacement") != "" {
		t.Fatal("page should be forwarded upstream without local replacement headers")
	}
}

func TestFeedStripsConditionalHeadersAndRevalidators(t *testing.T) {
	configBody := makeConfig(t, 0, makePost("NEW_A", 1000, "", "A", "hello"))
	feed := feedJSON(t, officialPost("OFFICIAL_1"))
	var sawConditional bool
	server, _ := newTestServer(t, configBody, roundTripFunc(func(request *http.Request) (*http.Response, error) {
		if request.Header.Get("If-None-Match") != "" || request.Header.Get("If-Modified-Since") != "" {
			sawConditional = true
		}
		return responseWithBody(http.StatusOK, feed, map[string]string{
			"Content-Type":  "application/json; charset=utf-8",
			"ETag":          `W/"abc"`,
			"Last-Modified": "Sat, 26 Dec 2026 10:00:00 GMT",
			"Cache-Control": "max-age=0",
		}), nil
	}))

	request := httptest.NewRequest(http.MethodGet, "https://"+postsrewrite.DefaultTargetHost+postsrewrite.FeedPath+"?category=favorites&limit=20", nil)
	request.Header.Set("If-None-Match", `W/"abc"`)
	request.Header.Set("If-Modified-Since", "Sat, 26 Dec 2026 10:00:00 GMT")
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	response := recorder.Result()
	if sawConditional {
		t.Fatal("conditional feed headers reached upstream")
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200 full body", response.StatusCode)
	}
	if response.Header.Get("ETag") != "" || response.Header.Get("Last-Modified") != "" {
		t.Fatalf("response validators survived: ETag=%q Last-Modified=%q",
			response.Header.Get("ETag"), response.Header.Get("Last-Modified"))
	}
	if response.Header.Get("Cache-Control") != "no-store, max-age=0" {
		t.Fatalf("Cache-Control = %q", response.Header.Get("Cache-Control"))
	}
	ids := postIDs(t, decodeFeed(t, recorder.Body.Bytes()))
	if strings.Join(ids, ",") != "OFFICIAL_1" {
		t.Fatalf("favorites ids = %v", ids)
	}
}

func TestSyntheticFavoriteAppearsInFavoritesAndAll(t *testing.T) {
	configBody := makeConfig(t, 0, makePost("NEW_A", 1000, "", "A", "hello"))
	allFeed := feedJSON(t, officialPost("OFFICIAL_1"))
	favoritesFeed := feedJSON(t, officialPost("OFFICIAL_2"))
	var favoriteWrites atomic.Int32
	server, _ := newTestServer(t, configBody, roundTripFunc(func(request *http.Request) (*http.Response, error) {
		if request.Method != http.MethodGet {
			favoriteWrites.Add(1)
			return responseWithBody(http.StatusInternalServerError, nil, nil), nil
		}
		switch request.URL.Query().Get("category") {
		case "favorites":
			return responseWithBody(http.StatusOK, favoritesFeed, map[string]string{"Content-Type": "application/json"}), nil
		default:
			return responseWithBody(http.StatusOK, allFeed, map[string]string{"Content-Type": "application/json"}), nil
		}
	}))

	requestFavorite := func(method string) {
		t.Helper()
		request := httptest.NewRequest(method, "https://"+postsrewrite.DefaultTargetHost+postsrewrite.FavoritePathBase+"NEW_A/favorite", nil)
		recorder := httptest.NewRecorder()
		server.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s favorite status = %d", method, recorder.Code)
		}
	}
	requestFeed := func(category string) ([]map[string]any, *http.Response) {
		t.Helper()
		request := httptest.NewRequest(http.MethodGet, "https://"+postsrewrite.DefaultTargetHost+postsrewrite.FeedPath+"?category="+category+"&limit=20", nil)
		recorder := httptest.NewRecorder()
		server.ServeHTTP(recorder, request)
		response := recorder.Result()
		if response.StatusCode != http.StatusOK {
			t.Fatalf("%s feed status = %d", category, response.StatusCode)
		}
		return feedPosts(t, decodeFeed(t, recorder.Body.Bytes())), response
	}

	requestFavorite(http.MethodPost)
	if favoriteWrites.Load() != 0 {
		t.Fatalf("synthetic favorite reached upstream %d times", favoriteWrites.Load())
	}

	allPosts, _ := requestFeed("all")
	if len(allPosts) != 2 || allPosts[0]["id"] != "NEW_A" || allPosts[0]["isFavorited"] != true {
		t.Fatalf("all feed after like = %#v", allPosts)
	}
	favoritePosts, response := requestFeed("favorites")
	if len(favoritePosts) != 2 || favoritePosts[0]["id"] != "NEW_A" || favoritePosts[0]["isFavorited"] != true {
		t.Fatalf("favorites feed after like = %#v", favoritePosts)
	}
	if favoritePosts[1]["id"] != "OFFICIAL_2" {
		t.Fatalf("favorites official post missing: %#v", favoritePosts)
	}
	if response.Header.Get("Cache-Control") != "no-store, max-age=0" {
		t.Fatalf("favorites Cache-Control = %q", response.Header.Get("Cache-Control"))
	}

	requestFavorite(http.MethodDelete)
	allPosts, _ = requestFeed("all")
	if allPosts[0]["id"] != "NEW_A" || allPosts[0]["isFavorited"] != false {
		t.Fatalf("all feed after unlike = %#v", allPosts)
	}
	favoritePosts, _ = requestFeed("favorites")
	if len(favoritePosts) != 1 || favoritePosts[0]["id"] != "OFFICIAL_2" {
		t.Fatalf("favorites feed after unlike = %#v", favoritePosts)
	}
}

func TestRefreshAPIsForceUncached200(t *testing.T) {
	configBody := makeConfig(t, 0, makePost("NEW_A", 1000, "", "A", "hello"))
	bodies := map[string][]byte{
		postsrewrite.CategoriesPath: []byte(`{"code":0,"data":{"categories":[]}}`),
		postsrewrite.EmojisPath:     []byte(`{"code":0,"data":{"emojis":[]}}`),
	}
	var sawConditional bool
	server, _ := newTestServer(t, configBody, roundTripFunc(func(request *http.Request) (*http.Response, error) {
		if request.Header.Get("If-None-Match") != "" || request.Header.Get("If-Modified-Since") != "" {
			sawConditional = true
		}
		if request.Header.Get("Accept-Encoding") != "identity" {
			t.Errorf("%s Accept-Encoding = %q, want identity", request.URL.Path, request.Header.Get("Accept-Encoding"))
		}
		body, ok := bodies[request.URL.Path]
		if !ok {
			t.Fatalf("unexpected upstream path %q", request.URL.Path)
		}
		return responseWithBody(http.StatusOK, body, map[string]string{
			"Content-Type":  "application/json; charset=utf-8",
			"ETag":          `W/"api-etag"`,
			"Last-Modified": "Sat, 26 Dec 2026 10:00:00 GMT",
			"Cache-Control": "max-age=0",
		}), nil
	}))

	for path, wantBody := range bodies {
		t.Run(path, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "https://"+postsrewrite.DefaultTargetHost+path, nil)
			request.Header.Set("If-None-Match", `W/"api-etag"`)
			request.Header.Set("If-Modified-Since", "Sat, 26 Dec 2026 10:00:00 GMT")
			recorder := httptest.NewRecorder()
			server.ServeHTTP(recorder, request)
			response := recorder.Result()
			if response.StatusCode != http.StatusOK {
				t.Fatalf("status = %d, want 200", response.StatusCode)
			}
			if !bytes.Equal(recorder.Body.Bytes(), wantBody) {
				t.Fatalf("body = %q, want %q", recorder.Body.String(), wantBody)
			}
			if response.Header.Get("ETag") != "" || response.Header.Get("Last-Modified") != "" {
				t.Fatalf("validators survived: ETag=%q Last-Modified=%q",
					response.Header.Get("ETag"), response.Header.Get("Last-Modified"))
			}
			if response.Header.Get("Cache-Control") != "no-store, max-age=0" {
				t.Fatalf("Cache-Control = %q", response.Header.Get("Cache-Control"))
			}
		})
	}
	if sawConditional {
		t.Fatal("conditional headers reached upstream for refresh APIs")
	}
}
