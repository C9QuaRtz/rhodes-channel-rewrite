package postsrewrite

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type testImage struct {
	mime   string
	data   []byte
	width  int
	height int
}

func makePNG(t *testing.T, w, h int) testImage {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: 0x23, G: 0xc7, B: 0xc9, A: 0xff})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return testImage{mime: "image/png", data: buf.Bytes(), width: w, height: h}
}

func makeJPEG(t *testing.T, w, h int) testImage {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: 0x4a, G: 0x4a, B: 0x4a, A: 0xff})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 80}); err != nil {
		t.Fatalf("encode jpeg: %v", err)
	}
	return testImage{mime: "image/jpeg", data: buf.Bytes(), width: w, height: h}
}

func officialPost(id string, extra map[string]any) map[string]any {
	post := map[string]any{
		"id":               id,
		"type":             "pic",
		"title":            nil,
		"content":          "official content " + id,
		"coverUrl":         "https://example.invalid/" + id + ".png",
		"coverAspectRatio": 1.0,
		"coverParams":      nil,
		"assets": []any{
			map[string]any{"type": "image", "url": "https://example.invalid/" + id + ".png", "width": 100, "height": 100},
		},
		"author": map[string]any{"name": "Official", "avatar": "https://example.invalid/avatar.png"},
		"displayParams": map[string]any{
			"authorNameColor":       "#4a4a4a",
			"detailAuthorNameColor": nil,
		},
		"likedBy":     []any{},
		"categories":  []any{},
		"isFavorited": true,
		"isNew":       true,
	}
	for k, v := range extra {
		post[k] = v
	}
	return post
}

func encodeFeed(t *testing.T, posts []any) []byte {
	t.Helper()
	payload := map[string]any{
		"code": 0,
		"msg":  "",
		"data": map[string]any{
			"posts":      posts,
			"nextCursor": "cursor-next",
			"hasMore":    true,
		},
	}
	out, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal feed: %v", err)
	}
	return out
}

func decodeFeed(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var payload map[string]any
	if err := dec.Decode(&payload); err != nil {
		t.Fatalf("decode feed: %v", err)
	}
	return payload
}

func feedPosts(t *testing.T, raw []byte) []map[string]any {
	t.Helper()
	payload := decodeFeed(t, raw)
	data := payload["data"].(map[string]any)
	items := data["posts"].([]any)
	out := make([]map[string]any, 0, len(items))
	for _, item := range items {
		out = append(out, item.(map[string]any))
	}
	return out
}

func mustFloat(t *testing.T, v any) float64 {
	t.Helper()
	switch n := v.(type) {
	case json.Number:
		f, err := n.Float64()
		if err != nil {
			t.Fatalf("not a float: %v", v)
		}
		return f
	case float64:
		return n
	default:
		t.Fatalf("not a float: %T %v", v, v)
		return 0
	}
}

func mustInt(t *testing.T, v any) int {
	t.Helper()
	i, ok := intValue(v)
	if !ok {
		t.Fatalf("not an int: %T %v", v, v)
	}
	return i
}

func TestProtectLiteralEmojiCodes(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"plain text", "plain text"},
		{":GsO3:", ":GsO3:"},
		{"12:30:45", "12:\u200b30:45"},
		{"10:20:30", "10:\u200b20:30"},
		{"12:30:45:56", "12:\u200b30:\u200b45:56"},
		{":GsO3:TS2s:", ":GsO3:TS2s:"},
		{":unknown: then :TS2s:", ":\u200bunknown: then :TS2s:"},
		{":abc-12_x:", ":\u200babc-12_x:"},
		{":a:", ":a:"}, // 1 char is not a valid emoji code
		{"https://example.com/a", "https://example.com/a"},
	}
	for _, tc := range cases {
		got := protectLiteralEmojiCodes(tc.in)
		if got != tc.want {
			t.Errorf("protectLiteralEmojiCodes(%q) = %q, want %q", tc.in, got, tc.want)
		}
		if again := protectLiteralEmojiCodes(got); again != got {
			t.Errorf("protectLiteralEmojiCodes is not idempotent for %q: %q", tc.in, again)
		}
	}
}

func mustPatch(t *testing.T, rw *PostsRewriter, feed []byte) []byte {
	t.Helper()
	out, _, err := rw.PatchFeed(feed, url.Values{"category": {"all"}})
	if err != nil {
		t.Fatalf("PatchFeed: %v", err)
	}
	return out
}

func b64(data []byte) string {
	return base64.StdEncoding.EncodeToString(data)
}

func TestConfigModeMultiPost(t *testing.T) {
	dir := t.TempDir()
	avatar := makePNG(t, 32, 32)
	imgA1 := makePNG(t, 300, 200)
	imgA2 := makePNG(t, 100, 100)
	imgB := makePNG(t, 400, 200)
	imgR := makePNG(t, 50, 50)

	cfg := map[string]any{
		"version": 1,
		"kind":    "rhodes-posts",
		"placement": map[string]any{
			"officialIndex": 1,
		},
		"posts": []any{
			map[string]any{
				"id":        "newA",
				"time":      "2026-12-25T10:00:00+08:00",
				"timestamp": 1000,
				"author": map[string]any{
					"name":      "Author A",
					"nameColor": nil,
					"avatar":    map[string]any{"mime": "image/png", "data": b64(avatar.data)},
				},
				"content": "A :GsO3: 12:30:45",
				"images": []any{
					map[string]any{"mime": "image/png", "data": b64(imgA1.data), "width": 300, "height": 200},
					map[string]any{"mime": "image/png", "data": b64(imgA2.data), "width": 100, "height": 100},
				},
			},
			map[string]any{
				"id":        "newB",
				"time":      "2026-12-25T12:00:00+08:00",
				"timestamp": 2000,
				"author": map[string]any{
					"name":      "Author B",
					"nameColor": "#0098dc",
					"avatar":    map[string]any{"mime": "image/png", "data": b64(avatar.data)},
				},
				"content": "B",
				"images": []any{
					map[string]any{"mime": "image/png", "data": b64(imgB.data), "width": 400, "height": 200},
				},
			},
			map[string]any{
				"id":            "ignored",
				"replacePostId": "official-2",
				"author": map[string]any{
					"name":   "Replacer",
					"avatar": map[string]any{"mime": "image/png", "data": b64(avatar.data)},
				},
				"content": "replaced official-2",
				"images": []any{
					map[string]any{"mime": "image/png", "data": b64(imgR.data), "width": 50, "height": 50},
				},
			},
		},
	}
	cfgBytes, _ := json.Marshal(cfg)
	cfgPath := filepath.Join(dir, "rhodes-posts.json")
	if err := os.WriteFile(cfgPath, cfgBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	rw, err := newPostsRewriter(RewriterOptions{
		TargetHost: "ak-webview.hypergryph.com",
		ConfigPath: cfgPath,
	})
	if err != nil {
		t.Fatalf("newPostsRewriter: %v", err)
	}
	if !rw.Active() {
		t.Fatal("rewriter should be active")
	}
	if len(rw.config.newPosts) != 2 {
		t.Fatalf("newPosts = %d", len(rw.config.newPosts))
	}
	if rw.config.newPosts[0].id != "newB" || rw.config.newPosts[1].id != "newA" {
		t.Fatalf("newPosts were not sorted by timestamp desc: %v", []string{rw.config.newPosts[0].id, rw.config.newPosts[1].id})
	}
	if _, ok := rw.config.replacements["official-2"]; !ok {
		t.Fatal("replacement for official-2 missing")
	}

	feed := encodeFeed(t, []any{officialPost("official-1", nil), officialPost("official-2", nil), officialPost("official-3", nil)})
	out, changed, err := rw.PatchFeed(feed, url.Values{"category": {"all"}})
	if err != nil {
		t.Fatalf("PatchFeed: %v", err)
	}
	if !changed {
		t.Fatal("PatchFeed changed=false")
	}
	posts := feedPosts(t, out)
	if len(posts) != 5 {
		t.Fatalf("posts len = %d, want 5", len(posts))
	}
	ids := []string{}
	for _, p := range posts {
		ids = append(ids, p["id"].(string))
	}
	wantIDs := []string{"official-1", "newB", "newA", "official-2", "official-3"}
	for i := range wantIDs {
		if ids[i] != wantIDs[i] {
			t.Fatalf("order = %v, want %v", ids, wantIDs)
		}
	}

	newB := posts[1]
	if newB["type"] != "pic" || newB["title"] != nil || newB["content"] != "B" {
		t.Errorf("newB base fields = %v", newB)
	}
	if mustFloat(t, newB["coverAspectRatio"]) != 2.0 {
		t.Errorf("newB aspect = %v", newB["coverAspectRatio"])
	}
	if newB["isNew"] != false || newB["isFavorited"] != false {
		t.Errorf("newB state fields = %v / %v", newB["isNew"], newB["isFavorited"])
	}
	dpB := newB["displayParams"].(map[string]any)
	if dpB["authorNameColor"] != "#0098dc" || dpB["detailAuthorNameColor"] != nil {
		t.Errorf("newB displayParams = %v", dpB)
	}
	if len(newB["assets"].([]any)) != 1 {
		t.Errorf("newB assets = %v", newB["assets"])
	}

	newA := posts[2]
	if newA["content"] != "A :GsO3: 12:\u200b30:45" {
		t.Errorf("newA content = %q", newA["content"])
	}
	if len(newA["assets"].([]any)) != 2 {
		t.Errorf("newA assets len = %d, want 2", len(newA["assets"].([]any)))
	}
	firstAsset := newA["assets"].([]any)[0].(map[string]any)
	if mustInt(t, firstAsset["width"]) != 300 || mustInt(t, firstAsset["height"]) != 200 {
		t.Errorf("newA first asset dims = %v x %v", firstAsset["width"], firstAsset["height"])
	}
	if newA["coverUrl"] != firstAsset["url"] {
		t.Errorf("coverUrl should be first image")
	}

	replaced := posts[3]
	if replaced["id"] != "official-2" || replaced["content"] != "replaced official-2" {
		t.Errorf("replaced post = %v", replaced)
	}
	if replaced["isFavorited"] != true || replaced["isNew"] != true {
		t.Errorf("replaced post lost official state: %v / %v", replaced["isFavorited"], replaced["isNew"])
	}
	if replaced["author"].(map[string]any)["name"] != "Replacer" {
		t.Errorf("replaced author = %v", replaced["author"])
	}

	// Cursor page: replacements only, no new posts.
	out, changed, err = rw.PatchFeed(feed, url.Values{"category": {"all"}, "cursor": {"c1"}})
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("cursor page should still apply replacements")
	}
	posts = feedPosts(t, out)
	if len(posts) != 3 {
		t.Fatalf("cursor page len = %d, want 3", len(posts))
	}
	if posts[1]["content"] != "replaced official-2" {
		t.Errorf("cursor page replacement missing")
	}

	// Favorites feed: no new posts, replacement applies.
	out, _, err = rw.PatchFeed(feed, url.Values{"category": {"favorites"}})
	if err != nil {
		t.Fatal(err)
	}
	posts = feedPosts(t, out)
	if len(posts) != 3 || posts[1]["content"] != "replaced official-2" {
		t.Errorf("favorites feed mismatch: len=%d", len(posts))
	}

	// Mark-read rewrite: synthetic id -> last official first id.
	newBody, short, changed := rw.RewriteMarkRead([]byte(`{"lastSeenId":"newA"}`))
	if short || !changed {
		t.Fatalf("RewriteMarkRead short=%v changed=%v", short, changed)
	}
	var mr map[string]any
	if err := json.Unmarshal(newBody, &mr); err != nil {
		t.Fatal(err)
	}
	if mr["lastSeenId"] != "official-1" {
		t.Errorf("mark-read lastSeenId = %v, want official-1", mr["lastSeenId"])
	}

	// Official id is untouched.
	if _, short, changed = rw.RewriteMarkRead([]byte(`{"lastSeenId":"official-2"}`)); short || changed {
		t.Errorf("official mark-read should be unchanged: short=%v changed=%v", short, changed)
	}

	// Unknown official id is not synthetic.
	if _, short, changed = rw.RewriteMarkRead([]byte(`{"lastSeenId":"official-9"}`)); short || changed {
		t.Errorf("unknown official mark-read should be unchanged: short=%v changed=%v", short, changed)
	}

	if id, ok := rw.SyntheticFavoriteID("/sub-server/communication-channel/api/posts/newA/favorite"); !ok || id != "newA" {
		t.Errorf("SyntheticFavoriteID newA = %q, %v", id, ok)
	}
	if _, ok := rw.SyntheticFavoriteID("/sub-server/communication-channel/api/posts/official-2/favorite"); ok {
		t.Error("official-2 should not be treated as synthetic")
	}

	// Assets: all decode and resolve.
	for _, name := range rw.assetOrder {
		a, ok := rw.LookupAsset(name)
		if !ok || len(a.Data) == 0 || a.MIME != "image/png" {
			t.Errorf("bad asset %s: ok=%v len=%d mime=%q", name, ok, len(a.Data), a.MIME)
		}
	}
	if len(rw.assets) != 5 {
		// avatar dedupes across all 3 posts, plus imgA1, imgA2, imgB, imgR -> 5 total
		t.Errorf("assets count = %d, want 5 (avatar dedupe + 4 images)", len(rw.assets))
	}
}

func TestMarkReadShortCircuitWithoutOfficialID(t *testing.T) {
	dir := t.TempDir()
	img := makePNG(t, 10, 10)
	cfg := map[string]any{
		"version": 1,
		"posts": []any{
			map[string]any{
				"id":        "newA",
				"timestamp": 1000,
				"author": map[string]any{
					"name":   "A",
					"avatar": map[string]any{"mime": "image/png", "data": b64(img.data)},
				},
				"content": "A",
				"images": []any{
					map[string]any{"mime": "image/png", "data": b64(img.data), "width": 10, "height": 10},
				},
			},
		},
	}
	cfgBytes, _ := json.Marshal(cfg)
	cfgPath := filepath.Join(dir, "rhodes-posts.json")
	if err := os.WriteFile(cfgPath, cfgBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	rw, err := newPostsRewriter(RewriterOptions{TargetHost: "ak-webview.hypergryph.com", ConfigPath: cfgPath})
	if err != nil {
		t.Fatal(err)
	}
	_, short, changed := rw.RewriteMarkRead([]byte(`{"lastSeenId":"newA"}`))
	if !short || !changed {
		t.Fatalf("without official id expected short-circuit: short=%v changed=%v", short, changed)
	}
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

func TestConfigModeIndexInsertReplace(t *testing.T) {
	dir := t.TempDir()
	img := makePNG(t, 10, 10)
	cfg := map[string]any{
		"version":   1,
		"kind":      "rhodes-posts",
		"placement": map[string]any{"officialIndex": 0},
		"posts": []any{
			testModePost(t, "insA", "insert", 1, nil, "InsertA", 1000, img, "A content"),
			testModePost(t, "insB", "insert", 1, nil, "InsertB", 2000, img, "B content"),
			testModePost(t, "insC", "insert", 5, nil, "InsertC", 500, img, "C content"),
			testModePost(t, "rep0", "replace", 0, nil, "Replace0", 100, img, "R content"),
			testModePost(t, "byid", "replaceById", nil, "official-3", "ReplaceByID", 50, img, "ByID content"),
			testModePost(t, "out-of-range", "replace", 99, nil, "OutOfRange", 10, img, "ignored"),
		},
	}
	cfgPath := filepath.Join(dir, "rhodes-posts.json")
	writeConfigFile(t, cfgPath, cfg)

	rw, err := newPostsRewriter(RewriterOptions{
		TargetHost: "ak-webview.hypergryph.com",
		ConfigPath: cfgPath,
	})
	if err != nil {
		t.Fatalf("newPostsRewriter: %v", err)
	}
	if !rw.Active() {
		t.Fatal("rewriter should be active")
	}
	if len(rw.config.insertGroups) != 2 || len(rw.config.replaceByIndex) != 2 || len(rw.config.replacements) != 1 {
		t.Fatalf("unexpected config groups: insert=%d replaceIndex=%d replaceByID=%d",
			len(rw.config.insertGroups), len(rw.config.replaceByIndex), len(rw.config.replacements))
	}

	feed := encodeFeed(t, []any{
		officialPost("official-1", nil),
		officialPost("official-2", nil),
		officialPost("official-3", nil),
	})
	out, changed, err := rw.PatchFeed(feed, url.Values{"category": {"all"}})
	if err != nil {
		t.Fatalf("PatchFeed: %v", err)
	}
	if !changed {
		t.Fatal("PatchFeed changed=false")
	}
	posts := feedPosts(t, out)
	wantIDs := []string{"official-1", "insB", "insA", "official-2", "official-3", "insC"}
	wantAuthors := []string{"Replace0", "InsertB", "InsertA", "Official", "ReplaceByID", "InsertC"}
	if len(posts) != len(wantIDs) {
		t.Fatalf("posts length = %d, want %d", len(posts), len(wantIDs))
	}
	for i := range wantIDs {
		if posts[i]["id"] != wantIDs[i] {
			t.Errorf("post[%d].id = %v, want %s", i, posts[i]["id"], wantIDs[i])
		}
		if got := posts[i]["author"].(map[string]any)["name"]; got != wantAuthors[i] {
			t.Errorf("post[%d].author = %v, want %s", i, got, wantAuthors[i])
		}
	}
	// Replacements preserve official IDs and structural fields.
	if posts[0]["isFavorited"] != true || posts[0]["isNew"] != true {
		t.Errorf("replace-by-index lost official fields")
	}
	if posts[4]["isFavorited"] != true || posts[4]["isNew"] != true {
		t.Errorf("replace-by-id lost official fields")
	}
	// Inserts are synthetic posts with empty interaction state.
	if posts[1]["isFavorited"] != false || posts[1]["isNew"] != false {
		t.Errorf("inserted post has unexpected interaction state")
	}
	if posts[1]["content"] != "B content" || posts[2]["content"] != "A content" || posts[5]["content"] != "C content" {
		t.Errorf("insert contents mismatch")
	}
	// Out-of-range replace index is ignored.
	for _, post := range posts {
		if post["author"].(map[string]any)["name"] == "OutOfRange" {
			t.Errorf("out-of-range replace was applied")
		}
	}

	if rw.getLastOfficialFirstID() != "official-1" {
		t.Errorf("lastOfficialFirstID = %q", rw.getLastOfficialFirstID())
	}
	for _, id := range []string{"insA", "insB", "insC"} {
		if !rw.IsSyntheticID(id) {
			t.Errorf("%s should be synthetic", id)
		}
		if _, ok := rw.SyntheticFavoriteID("/sub-server/communication-channel/api/posts/" + id + "/favorite"); !ok {
			t.Errorf("%s favorite should be intercepted", id)
		}
	}
	for _, id := range []string{"official-1", "official-3", "rep0", "byid"} {
		if rw.IsSyntheticID(id) {
			t.Errorf("%s should not be synthetic", id)
		}
	}

	newBody, short, mrChanged := rw.RewriteMarkRead([]byte(`{"lastSeenId":"insA"}`))
	if short || !mrChanged {
		t.Fatalf("mark-read rewrite short=%v changed=%v", short, mrChanged)
	}
	var mr map[string]any
	if err := json.Unmarshal(newBody, &mr); err != nil {
		t.Fatal(err)
	}
	if mr["lastSeenId"] != "official-1" {
		t.Errorf("mark-read rewritten id = %v", mr["lastSeenId"])
	}
	if _, short, mrChanged = rw.RewriteMarkRead([]byte(`{"lastSeenId":"official-1"}`)); short || mrChanged {
		t.Errorf("official mark-read should be unchanged")
	}

	// Cursor/category pages only apply replaceById.
	out, changed, err = rw.PatchFeed(feed, url.Values{"category": {"all"}, "cursor": {"next"}})
	if err != nil || !changed {
		t.Fatalf("cursor PatchFeed err=%v changed=%v", err, changed)
	}
	posts = feedPosts(t, out)
	if len(posts) != 3 {
		t.Fatalf("cursor page length = %d, want 3", len(posts))
	}
	if posts[0]["author"].(map[string]any)["name"] != "Official" || posts[1]["author"].(map[string]any)["name"] != "Official" {
		t.Errorf("cursor page should not apply inserts or replace-by-index")
	}
	if posts[2]["author"].(map[string]any)["name"] != "ReplaceByID" {
		t.Errorf("cursor page should apply replaceById")
	}

	out, changed, err = rw.PatchFeed(feed, url.Values{"category": {"favorites"}})
	if err != nil || !changed {
		t.Fatalf("favorites PatchFeed err=%v changed=%v", err, changed)
	}
	posts = feedPosts(t, out)
	if len(posts) != 3 || posts[2]["author"].(map[string]any)["name"] != "ReplaceByID" {
		t.Errorf("favorites page should only apply replaceById")
	}
}

func TestConfigModeEmptyPosts(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "rhodes-posts.json")
	writeConfigFile(t, cfgPath, map[string]any{
		"version":   1,
		"kind":      "rhodes-posts",
		"placement": map[string]any{"officialIndex": 0},
		"posts":     []any{},
	})
	rw, err := newPostsRewriter(RewriterOptions{
		TargetHost: "ak-webview.hypergryph.com",
		ConfigPath: cfgPath,
	})
	if err != nil {
		t.Fatalf("empty config should be valid: %v", err)
	}
	if !rw.Active() || len(rw.config.newPosts) != 0 || len(rw.assets) != 0 {
		t.Fatalf("unexpected empty config state")
	}
	feed := encodeFeed(t, []any{officialPost("official-1", nil), officialPost("official-2", nil)})
	out, changed, err := rw.PatchFeed(feed, url.Values{"category": {"all"}})
	if err != nil {
		t.Fatal(err)
	}
	if changed || !bytes.Equal(out, feed) {
		t.Errorf("empty config should leave feed unchanged")
	}
	if _, ok := rw.SyntheticFavoriteID("/sub-server/communication-channel/api/posts/anything/favorite"); ok {
		t.Errorf("empty config should not intercept favorite")
	}
	if _, short, changed := rw.RewriteMarkRead([]byte(`{"lastSeenId":"anything"}`)); short || changed {
		t.Errorf("empty config should not rewrite mark-read")
	}
}

func TestConfigModeValidationErrors(t *testing.T) {
	dir := t.TempDir()
	img := makePNG(t, 10, 10)
	cases := []struct {
		name  string
		posts []any
	}{
		{
			name: "duplicate replace index",
			posts: []any{
				testModePost(t, "a", "replace", 0, nil, "A", 1, img, "a"),
				testModePost(t, "b", "replace", 0, nil, "B", 2, img, "b"),
			},
		},
		{
			name: "duplicate insert id",
			posts: []any{
				testModePost(t, "same-id", "insert", 0, nil, "A", 1, img, "a"),
				testModePost(t, "same-id", "insert", 0, nil, "B", 2, img, "b"),
			},
		},
		{
			name: "duplicate replaceById target",
			posts: []any{
				testModePost(t, "a", "replaceById", nil, "official-1", "A", 1, img, "a"),
				testModePost(t, "b", "replaceById", nil, "official-1", "B", 2, img, "b"),
			},
		},
		{
			name: "replaceById without target",
			posts: []any{
				testModePost(t, "a", "replaceById", nil, "", "A", 1, img, "a"),
			},
		},
		{
			name: "unsupported mode",
			posts: []any{
				testModePost(t, "a", "bogus", 0, nil, "A", 1, img, "a"),
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(dir, strings.ReplaceAll(tc.name, " ", "_")+".json")
			writeConfigFile(t, path, map[string]any{
				"version": 1,
				"kind":    "rhodes-posts",
				"posts":   tc.posts,
			})
			if _, err := newPostsRewriter(RewriterOptions{
				TargetHost: "ak-webview.hypergryph.com",
				ConfigPath: path,
			}); err == nil {
				t.Errorf("%s: expected load error", tc.name)
			}
		})
	}
}

func TestRewriterStoreHotReload(t *testing.T) {
	dir := t.TempDir()
	img := makePNG(t, 10, 10)
	cfgPath := filepath.Join(dir, "rhodes-posts.json")
	writeCfg := func(content string) {
		t.Helper()
		writeConfigFile(t, cfgPath, map[string]any{
			"version":   1,
			"kind":      "rhodes-posts",
			"placement": map[string]any{"officialIndex": 0},
			"posts": []any{
				testModePost(t, "hot", "insert", 0, nil, "Hot", 1000, img, content),
			},
		})
	}
	writeCfg("first")

	store, err := NewRewriterStore(RewriterOptions{
		TargetHost: "ak-webview.hypergryph.com",
		ConfigPath: cfgPath,
	})
	if err != nil {
		t.Fatalf("newRewriterStore: %v", err)
	}
	feed := encodeFeed(t, []any{officialPost("official-1", nil)})
	contentOf := func() string {
		t.Helper()
		out, changed, err := store.Get().PatchFeed(feed, url.Values{"category": {"all"}})
		if err != nil || !changed {
			t.Fatalf("PatchFeed err=%v changed=%v", err, changed)
		}
		posts := feedPosts(t, out)
		if len(posts) < 1 {
			t.Fatal("no posts after patch")
		}
		return posts[0]["content"].(string)
	}
	if got := contentOf(); got != "first" {
		t.Fatalf("initial content = %q", got)
	}

	time.Sleep(20 * time.Millisecond)
	writeCfg("second-version")
	if got := contentOf(); got != "second-version" {
		t.Fatalf("after reload content = %q", got)
	}

	// Invalid file keeps the previous config.
	if err := os.WriteFile(cfgPath, []byte("{invalid"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := contentOf(); got != "second-version" {
		t.Fatalf("invalid reload should keep previous config, got %q", got)
	}

	time.Sleep(20 * time.Millisecond)
	writeCfg("third")
	if got := contentOf(); got != "third" {
		t.Fatalf("after recovery content = %q", got)
	}
}

func TestRewriterStoreRequiresInitialConfig(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "rhodes-posts.json")
	if _, err := NewRewriterStore(RewriterOptions{
		TargetHost: "ak-webview.hypergryph.com",
		ConfigPath: cfgPath,
	}); err == nil {
		t.Fatal("NewRewriterStore should reject a missing config")
	}
	if err := os.WriteFile(cfgPath, []byte("{invalid"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := NewRewriterStore(RewriterOptions{
		TargetHost: "ak-webview.hypergryph.com",
		ConfigPath: cfgPath,
	}); err == nil {
		t.Fatal("NewRewriterStore should reject an invalid config")
	}
}

func TestRewriterStoreKeepsPreviousConfigWhenDeleted(t *testing.T) {
	dir := t.TempDir()
	img := makePNG(t, 10, 10)
	cfgPath := filepath.Join(dir, "rhodes-posts.json")
	writeConfigFile(t, cfgPath, map[string]any{
		"version":   1,
		"kind":      "rhodes-posts",
		"placement": map[string]any{"officialIndex": 0},
		"posts": []any{
			testModePost(t, "hot", "insert", 0, nil, "Hot", 1000, img, "first"),
		},
	})
	store, err := NewRewriterStore(RewriterOptions{
		TargetHost: "ak-webview.hypergryph.com",
		ConfigPath: cfgPath,
	})
	if err != nil {
		t.Fatalf("NewRewriterStore: %v", err)
	}
	feed := encodeFeed(t, []any{officialPost("official-1", nil)})
	contentOf := func() string {
		t.Helper()
		out, changed, err := store.Get().PatchFeed(feed, url.Values{"category": {"all"}})
		if err != nil || !changed {
			t.Fatalf("PatchFeed err=%v changed=%v", err, changed)
		}
		posts := feedPosts(t, out)
		return posts[0]["content"].(string)
	}
	if got := contentOf(); got != "first" {
		t.Fatalf("initial content = %q, want first", got)
	}
	if err := os.Remove(cfgPath); err != nil {
		t.Fatal(err)
	}
	if got := contentOf(); got != "first" {
		t.Fatalf("deleted config should keep previous content, got %q", got)
	}
}

func TestNormalizeImageMimeUsesContent(t *testing.T) {
	png := makePNG(t, 2, 2).data
	jpeg := makeJPEG(t, 2, 2).data
	cases := []struct {
		given string
		data  []byte
		want  string
	}{
		{"image/png", jpeg, "image/jpeg"},
		{"image/jpeg", png, "image/png"},
		{"image/png", png, "image/png"},
		{"image/webp", jpeg, "image/jpeg"},
		{"", png, "image/png"},
	}
	for _, tc := range cases {
		if got := normalizeImageMime(tc.given, tc.data); got != tc.want {
			t.Errorf("normalizeImageMime(%q, %d bytes) = %q, want %q", tc.given, len(tc.data), got, tc.want)
		}
	}
}

func TestLocalFavoriteResponse(t *testing.T) {
	cases := []struct {
		method string
		want   bool
	}{
		{http.MethodPost, true},
		{http.MethodDelete, false},
	}
	for _, tc := range cases {
		var payload struct {
			Code int    `json:"code"`
			Msg  string `json:"msg"`
			Data struct {
				Favorited bool `json:"favorited"`
			} `json:"data"`
		}
		if err := json.Unmarshal(LocalFavoriteResponse(tc.method), &payload); err != nil {
			t.Fatalf("%s response decode: %v", tc.method, err)
		}
		if payload.Code != 0 || payload.Data.Favorited != tc.want {
			t.Errorf("%s response = %+v, want favorited=%v", tc.method, payload, tc.want)
		}
	}
}

func TestSyntheticLocalFavoritesAcrossCategories(t *testing.T) {
	dir := t.TempDir()
	img := makePNG(t, 8, 8)
	cfgPath := filepath.Join(dir, "rhodes-posts.json")
	writeConfigFile(t, cfgPath, map[string]any{
		"version":   1,
		"kind":      "rhodes-posts",
		"placement": map[string]any{"officialIndex": 0},
		"posts": []any{
			testModePost(t, "newA", "insert", 0, nil, "NewA", 1000, img, "A"),
			testModePost(t, "newB", "insert", 1, nil, "NewB", 2000, img, "B"),
		},
	})
	rw, err := newPostsRewriter(RewriterOptions{
		TargetHost: "ak-webview.hypergryph.com",
		ConfigPath: cfgPath,
	})
	if err != nil {
		t.Fatalf("newPostsRewriter: %v", err)
	}
	feed := encodeFeed(t, []any{officialPost("official-1", nil), officialPost("official-2", nil)})
	postsByID := func(raw []byte) map[string]map[string]any {
		t.Helper()
		out := make(map[string]map[string]any)
		for _, post := range feedPosts(t, raw) {
			out[post["id"].(string)] = post
		}
		return out
	}

	out, changed, err := rw.PatchFeed(feed, url.Values{"category": {"all"}})
	if err != nil || !changed {
		t.Fatalf("all feed initial err=%v changed=%v", err, changed)
	}
	posts := postsByID(out)
	if posts["newA"]["isFavorited"] != false || posts["newB"]["isFavorited"] != false {
		t.Fatalf("initial synthetic favorite state mismatch: A=%v B=%v",
			posts["newA"]["isFavorited"], posts["newB"]["isFavorited"])
	}

	rw.SetSyntheticFavorite("newA", true)
	rw.SetSyntheticFavorite("newB", true)
	if !rw.IsSyntheticFavorited("newA") || !rw.IsSyntheticFavorited("newB") {
		t.Fatal("synthetic favorite state was not recorded")
	}

	out, changed, err = rw.PatchFeed(feed, url.Values{"category": {"all"}})
	if err != nil || !changed {
		t.Fatalf("all feed after like err=%v changed=%v", err, changed)
	}
	posts = postsByID(out)
	if posts["newA"]["isFavorited"] != true || posts["newB"]["isFavorited"] != true {
		t.Fatalf("all feed lost synthetic favorite state: A=%v B=%v",
			posts["newA"]["isFavorited"], posts["newB"]["isFavorited"])
	}

	out, changed, err = rw.PatchFeed(feed, url.Values{"category": {"favorites"}})
	if err != nil || !changed {
		t.Fatalf("favorites feed err=%v changed=%v", err, changed)
	}
	favorites := feedPosts(t, out)
	gotIDs := make([]string, 0, len(favorites))
	for _, post := range favorites {
		gotIDs = append(gotIDs, post["id"].(string))
	}
	if strings.Join(gotIDs, ",") != "newB,newA,official-1,official-2" {
		t.Fatalf("favorites ids = %v, want newest synthetic first", gotIDs)
	}
	if favorites[0]["isFavorited"] != true || favorites[1]["isFavorited"] != true {
		t.Fatalf("synthetic favorites not marked favorited: %v / %v",
			favorites[0]["isFavorited"], favorites[1]["isFavorited"])
	}

	// Liking an already-favorited synthetic post moves it to the front.
	rw.SetSyntheticFavorite("newA", true)
	out, _, err = rw.PatchFeed(feed, url.Values{"category": {"favorites"}})
	if err != nil {
		t.Fatalf("favorites reorder: %v", err)
	}
	gotIDs = gotIDs[:0]
	for _, post := range feedPosts(t, out) {
		gotIDs = append(gotIDs, post["id"].(string))
	}
	if strings.Join(gotIDs, ",") != "newA,newB,official-1,official-2" {
		t.Fatalf("favorites reorder = %v", gotIDs)
	}

	// Cursor pages never prepend the synthetic favorites again.
	out, changed, err = rw.PatchFeed(feed, url.Values{"category": {"favorites"}, "cursor": {"next"}})
	if err != nil || changed {
		t.Fatalf("favorites cursor err=%v changed=%v", err, changed)
	}
	if _, ok := postsByID(out)["newA"]; ok {
		t.Fatal("cursor page duplicated synthetic favorite")
	}

	rw.SetSyntheticFavorite("newA", false)
	out, changed, err = rw.PatchFeed(feed, url.Values{"category": {"all"}})
	if err != nil || !changed {
		t.Fatalf("all feed after unlike err=%v changed=%v", err, changed)
	}
	posts = postsByID(out)
	if posts["newA"]["isFavorited"] != false || posts["newB"]["isFavorited"] != true {
		t.Fatalf("unlike state mismatch: A=%v B=%v",
			posts["newA"]["isFavorited"], posts["newB"]["isFavorited"])
	}
	out, _, err = rw.PatchFeed(feed, url.Values{"category": {"favorites"}})
	if err != nil {
		t.Fatalf("favorites after unlike: %v", err)
	}
	if _, ok := postsByID(out)["newA"]; ok {
		t.Fatal("unfavorited synthetic post still present in favorites")
	}
}

func TestHotReloadPreservesSyntheticFavorites(t *testing.T) {
	dir := t.TempDir()
	img := makePNG(t, 8, 8)
	cfgPath := filepath.Join(dir, "rhodes-posts.json")
	writeCfg := func(content string) {
		t.Helper()
		writeConfigFile(t, cfgPath, map[string]any{
			"version":   1,
			"kind":      "rhodes-posts",
			"placement": map[string]any{"officialIndex": 0},
			"posts": []any{
				testModePost(t, "hot", "insert", 0, nil, "Hot", 1000, img, content),
			},
		})
	}
	writeCfg("first")
	store, err := NewRewriterStore(RewriterOptions{
		TargetHost: "ak-webview.hypergryph.com",
		ConfigPath: cfgPath,
	})
	if err != nil {
		t.Fatalf("NewRewriterStore: %v", err)
	}
	store.Get().SetSyntheticFavorite("hot", true)
	time.Sleep(20 * time.Millisecond)
	writeCfg("second")

	feed := encodeFeed(t, []any{officialPost("official-1", nil)})
	out, changed, err := store.Get().PatchFeed(feed, url.Values{"category": {"favorites"}})
	if err != nil || !changed {
		t.Fatalf("favorites PatchFeed err=%v changed=%v", err, changed)
	}
	posts := feedPosts(t, out)
	if len(posts) != 2 || posts[0]["id"] != "hot" || posts[0]["isFavorited"] != true {
		t.Fatalf("favorites after hot reload = %#v", posts)
	}
	if posts[0]["content"] != "second" {
		t.Fatalf("reloaded content = %v", posts[0]["content"])
	}
}

func TestFeedCacheHeaderHelpers(t *testing.T) {
	requestHeaders := http.Header{
		"If-None-Match":       {`W/"abc"`},
		"If-Modified-Since":   {"Sat, 26 Dec 2026 10:00:00 GMT"},
		"If-Match":            {`"abc"`},
		"If-Unmodified-Since": {"Sat, 26 Dec 2026 09:00:00 GMT"},
		"If-Range":            {`"abc"`},
		"Authorization":       {"Bearer token"},
	}
	StripConditionalRequestHeaders(requestHeaders)
	for _, name := range []string{"If-None-Match", "If-Modified-Since", "If-Match", "If-Unmodified-Since", "If-Range"} {
		if got := requestHeaders.Get(name); got != "" {
			t.Errorf("%s was not stripped: %q", name, got)
		}
	}
	if requestHeaders.Get("Authorization") != "Bearer token" {
		t.Errorf("Authorization was modified: %q", requestHeaders.Get("Authorization"))
	}

	responseHeaders := http.Header{
		"Content-Encoding": {"gzip"},
		"ETag":             {`W/"abc"`},
		"Last-Modified":    {"Sat, 26 Dec 2026 10:00:00 GMT"},
		"Content-MD5":      {"abc"},
		"Content-Type":     {"application/json; charset=utf-8"},
	}
	NormalizeAPIResponseHeaders(responseHeaders)
	for _, name := range []string{"Content-Encoding", "ETag", "Last-Modified", "Content-MD5"} {
		if got := responseHeaders.Get(name); got != "" {
			t.Errorf("%s was not removed: %q", name, got)
		}
	}
	if got := responseHeaders.Get("Cache-Control"); got != "no-store, max-age=0" {
		t.Errorf("Cache-Control = %q", got)
	}
	if got := responseHeaders.Get("Content-Type"); got != "application/json; charset=utf-8" {
		t.Errorf("Content-Type was modified: %q", got)
	}
	for _, path := range []string{FeedPath, CategoriesPath, EmojisPath} {
		if !IsUncachedAPIGet(http.MethodGet, path) {
			t.Errorf("GET %s should be treated as uncached API", path)
		}
		if IsUncachedAPIGet(http.MethodPost, path) {
			t.Errorf("POST %s must not be treated as uncached API GET", path)
		}
	}
	if IsUncachedAPIGet(http.MethodGet, "/sub-server/communication-channel/api/user-notice") {
		t.Error("user-notice should not be in the uncached API GET set")
	}
}
