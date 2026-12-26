package postsrewrite_test

import (
	"bytes"
	"encoding/json"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"rhodes.local/postsrewrite"
)

type contractImageExpectation struct {
	MIME   string `json:"mime"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

type contractPostExpectation struct {
	ID              string                     `json:"id"`
	Mode            string                     `json:"mode"`
	Index           *int                       `json:"index"`
	Timestamp       int64                      `json:"timestamp"`
	ReplacePostID   *string                    `json:"replacePostId"`
	AuthorName      string                     `json:"authorName"`
	AuthorNameColor *string                    `json:"authorNameColor"`
	AvatarMIME      string                     `json:"avatarMime"`
	Content         string                     `json:"content"`
	Images          []contractImageExpectation `json:"images"`
}

type contractFeedPostExpectation struct {
	ID               string                     `json:"id"`
	AuthorName       string                     `json:"authorName"`
	AuthorNameColor  *string                    `json:"authorNameColor"`
	Content          string                     `json:"content"`
	AvatarMIME       string                     `json:"avatarMime"`
	CoverAspectRatio float64                    `json:"coverAspectRatio"`
	Assets           []contractImageExpectation `json:"assets"`
}

type contractExpected struct {
	OfficialIndex int `json:"officialIndex"`
	Summary       struct {
		Posts         int `json:"posts"`
		Insert        int `json:"insert"`
		Replace       int `json:"replace"`
		ReplaceByID   int `json:"replaceById"`
		Assets        int `json:"assets"`
		OfficialIndex int `json:"officialIndex"`
	} `json:"summary"`
	AssetCount int `json:"assetCount"`
	Assets     []struct {
		Key  string `json:"key"`
		MIME string `json:"mime"`
	} `json:"assets"`
	Posts []contractPostExpectation `json:"posts"`
	Feed  struct {
		OfficialIDs       []string                    `json:"officialIds"`
		FirstPageIDs      []string                    `json:"firstPageIds"`
		CursorPageIDs     []string                    `json:"cursorPageIds"`
		FavoritesIDs      []string                    `json:"favoritesIds"`
		CursorPageAuthors []string                    `json:"cursorPageAuthors"`
		FavoritesAuthors  []string                    `json:"favoritesAuthors"`
		FirstOfficialID   string                      `json:"firstOfficialId"`
		ReplaceIndex      contractFeedPostExpectation `json:"replaceIndex"`
		ReplaceByID       contractFeedPostExpectation `json:"replaceById"`
		InsertNewer       contractFeedPostExpectation `json:"insertNewer"`
		InsertOlder       contractFeedPostExpectation `json:"insertOlder"`
	} `json:"feed"`
	MarkRead struct {
		SyntheticID string `json:"syntheticId"`
		RewrittenID string `json:"rewrittenId"`
		OfficialID  string `json:"officialId"`
	} `json:"markRead"`
	Favorite struct {
		SyntheticID string `json:"syntheticId"`
		PostBody    string `json:"postBody"`
		DeleteBody  string `json:"deleteBody"`
	} `json:"favorite"`
}

func loadContractJSON(t *testing.T, name string, target any) string {
	t.Helper()
	path := filepath.Join("..", "..", "contract", "fixtures", name)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fixture %s: %v", path, err)
	}
	if err := json.Unmarshal(raw, target); err != nil {
		t.Fatalf("decode fixture %s: %v", path, err)
	}
	return path
}

func decodeContractMap(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var payload map[string]any
	if err := dec.Decode(&payload); err != nil {
		t.Fatalf("decode feed JSON: %v", err)
	}
	return payload
}

func contractFeedPosts(t *testing.T, payload []byte) []map[string]any {
	t.Helper()
	decoded := decodeContractMap(t, payload)
	data, ok := decoded["data"].(map[string]any)
	if !ok {
		t.Fatalf("feed missing data object")
	}
	rawPosts, ok := data["posts"].([]any)
	if !ok {
		t.Fatalf("feed missing posts array")
	}
	posts := make([]map[string]any, 0, len(rawPosts))
	for _, item := range rawPosts {
		post, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("feed post is not an object")
		}
		posts = append(posts, post)
	}
	return posts
}

func contractPostIDs(t *testing.T, posts []map[string]any) []string {
	t.Helper()
	ids := make([]string, 0, len(posts))
	for _, post := range posts {
		id, ok := post["id"].(string)
		if !ok {
			t.Fatalf("feed post missing string id: %#v", post["id"])
		}
		ids = append(ids, id)
	}
	return ids
}

func contractPostAuthors(t *testing.T, posts []map[string]any) []string {
	t.Helper()
	authors := make([]string, 0, len(posts))
	for _, post := range posts {
		author, ok := post["author"].(map[string]any)
		if !ok {
			t.Fatalf("post missing author object")
		}
		name, ok := author["name"].(string)
		if !ok {
			t.Fatalf("post author missing name")
		}
		authors = append(authors, name)
	}
	return authors
}

func contractNumber(t *testing.T, value any) float64 {
	t.Helper()
	switch number := value.(type) {
	case json.Number:
		parsed, err := number.Float64()
		if err != nil {
			t.Fatalf("invalid json number %q: %v", number, err)
		}
		return parsed
	case float64:
		return number
	default:
		t.Fatalf("expected number, got %T (%v)", value, value)
		return 0
	}
}

func contractAssetName(t *testing.T, rawURL string) string {
	t.Helper()
	prefix := "https://" + postsrewrite.DefaultTargetHost + postsrewrite.AssetPathPrefix
	if !strings.HasPrefix(rawURL, prefix) {
		t.Fatalf("asset url %q does not use local prefix %q", rawURL, prefix)
	}
	name := strings.TrimPrefix(rawURL, prefix)
	if name == "" || strings.Contains(name, "/") {
		t.Fatalf("invalid local asset name %q", name)
	}
	return name
}

func assertContractImageList(
	t *testing.T,
	rw *postsrewrite.PostsRewriter,
	gotAssets []any,
	wantAssets []contractImageExpectation,
) {
	t.Helper()
	if len(gotAssets) != len(wantAssets) {
		t.Fatalf("asset count = %d, want %d", len(gotAssets), len(wantAssets))
	}
	for index, want := range wantAssets {
		asset, ok := gotAssets[index].(map[string]any)
		if !ok {
			t.Fatalf("assets[%d] is not an object", index)
		}
		if asset["type"] != "image" {
			t.Errorf("assets[%d].type = %v, want image", index, asset["type"])
		}
		rawURL, ok := asset["url"].(string)
		if !ok {
			t.Fatalf("assets[%d].url is not a string", index)
		}
		lookedUp, ok := rw.LookupAsset(contractAssetName(t, rawURL))
		if !ok {
			t.Fatalf("assets[%d].url %q not found locally", index, rawURL)
		}
		if lookedUp.MIME != want.MIME {
			t.Errorf("assets[%d].mime = %q, want %q", index, lookedUp.MIME, want.MIME)
		}
		if got := int(contractNumber(t, asset["width"])); got != want.Width {
			t.Errorf("assets[%d].width = %d, want %d", index, got, want.Width)
		}
		if got := int(contractNumber(t, asset["height"])); got != want.Height {
			t.Errorf("assets[%d].height = %d, want %d", index, got, want.Height)
		}
	}
}

func assertContractFeedPost(
	t *testing.T,
	rw *postsrewrite.PostsRewriter,
	post map[string]any,
	want contractFeedPostExpectation,
) {
	t.Helper()
	if post["id"] != want.ID {
		t.Fatalf("post id = %v, want %s", post["id"], want.ID)
	}
	author, ok := post["author"].(map[string]any)
	if !ok {
		t.Fatalf("post %s missing author", want.ID)
	}
	if author["name"] != want.AuthorName {
		t.Errorf("post %s author.name = %v, want %q", want.ID, author["name"], want.AuthorName)
	}
	avatarURL, _ := author["avatar"].(string)
	avatar, ok := rw.LookupAsset(contractAssetName(t, avatarURL))
	if !ok {
		t.Fatalf("post %s avatar %q not found locally", want.ID, avatarURL)
	}
	if avatar.MIME != want.AvatarMIME {
		t.Errorf("post %s avatar mime = %q, want %q", want.ID, avatar.MIME, want.AvatarMIME)
	}
	if post["content"] != want.Content {
		t.Errorf("post %s content = %v, want %q", want.ID, post["content"], want.Content)
	}
	display, ok := post["displayParams"].(map[string]any)
	if !ok {
		t.Fatalf("post %s missing displayParams", want.ID)
	}
	colorValue := display["authorNameColor"]
	if want.AuthorNameColor == nil {
		if colorValue != nil {
			t.Errorf("post %s authorNameColor = %v, want null", want.ID, colorValue)
		}
	} else if colorValue != *want.AuthorNameColor {
		t.Errorf("post %s authorNameColor = %v, want %q", want.ID, colorValue, *want.AuthorNameColor)
	}
	gotRatio := contractNumber(t, post["coverAspectRatio"])
	if math.Abs(gotRatio-want.CoverAspectRatio) > 1e-9 {
		t.Errorf("post %s coverAspectRatio = %v, want %v", want.ID, gotRatio, want.CoverAspectRatio)
	}
	assets, ok := post["assets"].([]any)
	if !ok {
		t.Fatalf("post %s missing assets array", want.ID)
	}
	assertContractImageList(t, rw, assets, want.Assets)
	if len(assets) > 0 {
		first := assets[0].(map[string]any)
		if post["coverUrl"] != first["url"] {
			t.Errorf("post %s coverUrl = %v, want first asset url %v", want.ID, post["coverUrl"], first["url"])
		}
	}
}

func contractPostMap(t *testing.T, posts []map[string]any) map[string]map[string]any {
	t.Helper()
	byID := make(map[string]map[string]any, len(posts))
	for _, post := range posts {
		id, _ := post["id"].(string)
		byID[id] = post
	}
	return byID
}

func TestSharedGoldenContract(t *testing.T) {
	var expected contractExpected
	loadContractJSON(t, "expected.json", &expected)
	fixturePath := loadContractJSON(t, "config.json", &map[string]any{})
	var officialFeed map[string]any
	loadContractJSON(t, "official-feed.json", &officialFeed)
	officialRaw, err := os.ReadFile(filepath.Join("..", "..", "contract", "fixtures", "official-feed.json"))
	if err != nil {
		t.Fatalf("read official feed: %v", err)
	}

	summary, err := postsrewrite.ValidateConfigFile(fixturePath)
	if err != nil {
		t.Fatalf("ValidateConfigFile: %v", err)
	}
	if summary.Posts != expected.Summary.Posts ||
		summary.Insert != expected.Summary.Insert ||
		summary.Replace != expected.Summary.Replace ||
		summary.ReplaceByID != expected.Summary.ReplaceByID ||
		summary.Assets != expected.Summary.Assets ||
		summary.OfficialIndex != expected.Summary.OfficialIndex {
		t.Fatalf("summary = %+v, want %+v", summary, expected.Summary)
	}

	store, err := postsrewrite.NewRewriterStore(postsrewrite.RewriterOptions{
		TargetHost: postsrewrite.DefaultTargetHost,
		ConfigPath: fixturePath,
	})
	if err != nil {
		t.Fatalf("NewRewriterStore: %v", err)
	}
	rw := store.Get()
	if !rw.HasConfig() {
		t.Fatal("fixture config not active")
	}

	urls := rw.AssetURLs()
	if len(urls) != expected.AssetCount {
		t.Fatalf("asset count = %d, want %d", len(urls), expected.AssetCount)
	}
	gotAssetMIMEs := make(map[string]string, len(urls))
	for _, rawURL := range urls {
		name := contractAssetName(t, rawURL)
		key := name
		if dot := strings.IndexByte(name, '.'); dot >= 0 {
			key = name[:dot]
		}
		asset, ok := rw.LookupAsset(name)
		if !ok {
			t.Fatalf("asset %q listed in AssetURLs but not found", name)
		}
		gotAssetMIMEs[key] = asset.MIME
	}
	for _, want := range expected.Assets {
		if got, ok := gotAssetMIMEs[want.Key]; !ok || got != want.MIME {
			t.Errorf("asset key %s: got mime %q (present=%v), want %q", want.Key, got, ok, want.MIME)
		}
	}

	firstPageRaw, changed, err := rw.PatchFeed(officialRaw, url.Values{"category": {"all"}})
	if err != nil || !changed {
		t.Fatalf("first-page PatchFeed changed=%v err=%v", changed, err)
	}
	firstPosts := contractFeedPosts(t, firstPageRaw)
	if got := contractPostIDs(t, firstPosts); strings.Join(got, ",") != strings.Join(expected.Feed.FirstPageIDs, ",") {
		t.Fatalf("first page ids = %v, want %v", got, expected.Feed.FirstPageIDs)
	}
	byID := contractPostMap(t, firstPosts)
	assertContractFeedPost(t, rw, byID[expected.Feed.ReplaceIndex.ID], expected.Feed.ReplaceIndex)
	assertContractFeedPost(t, rw, byID[expected.Feed.ReplaceByID.ID], expected.Feed.ReplaceByID)
	assertContractFeedPost(t, rw, byID[expected.Feed.InsertNewer.ID], expected.Feed.InsertNewer)
	assertContractFeedPost(t, rw, byID[expected.Feed.InsertOlder.ID], expected.Feed.InsertOlder)

	if table := byID["OfficialContract003"]; table != nil {
		if likedBy, ok := table["likedBy"].([]any); !ok || len(likedBy) != 1 {
			t.Errorf("replaceById did not preserve likedBy: %#v", table["likedBy"])
		}
		if categories, ok := table["categories"].([]any); !ok || len(categories) != 2 {
			t.Errorf("replaceById did not preserve categories: %#v", table["categories"])
		}
	}
	if newer := byID[expected.Feed.InsertNewer.ID]; newer != nil {
		if newer["type"] != "pic" || newer["title"] != nil {
			t.Errorf("synthetic post type/title = %v/%v", newer["type"], newer["title"])
		}
		if likedBy, ok := newer["likedBy"].([]any); !ok || len(likedBy) != 0 {
			t.Errorf("synthetic post likedBy = %#v", newer["likedBy"])
		}
		if categories, ok := newer["categories"].([]any); !ok || len(categories) != 0 {
			t.Errorf("synthetic post categories = %#v", newer["categories"])
		}
	}

	pagination := decodeContractMap(t, firstPageRaw)["data"].(map[string]any)
	officialData := officialFeed["data"].(map[string]any)
	if pagination["nextCursor"] != officialData["nextCursor"] || pagination["hasMore"] != officialData["hasMore"] {
		t.Errorf("pagination fields changed: %#v", pagination)
	}

	cursorRaw, cursorChanged, err := rw.PatchFeed(officialRaw, url.Values{"category": {"all"}, "cursor": {"contract-next"}})
	if err != nil || !cursorChanged {
		t.Fatalf("cursor-page PatchFeed changed=%v err=%v", cursorChanged, err)
	}
	cursorPosts := contractFeedPosts(t, cursorRaw)
	if got := contractPostIDs(t, cursorPosts); strings.Join(got, ",") != strings.Join(expected.Feed.CursorPageIDs, ",") {
		t.Fatalf("cursor page ids = %v, want %v", got, expected.Feed.CursorPageIDs)
	}
	if got := contractPostAuthors(t, cursorPosts); strings.Join(got, ",") != strings.Join(expected.Feed.CursorPageAuthors, ",") {
		t.Fatalf("cursor page authors = %v, want %v", got, expected.Feed.CursorPageAuthors)
	}

	favoritesRaw, favoritesChanged, err := rw.PatchFeed(officialRaw, url.Values{"category": {"favorites"}})
	if err != nil || !favoritesChanged {
		t.Fatalf("favorites PatchFeed changed=%v err=%v", favoritesChanged, err)
	}
	favoritesPosts := contractFeedPosts(t, favoritesRaw)
	if got := contractPostIDs(t, favoritesPosts); strings.Join(got, ",") != strings.Join(expected.Feed.FavoritesIDs, ",") {
		t.Fatalf("favorites ids = %v, want %v", got, expected.Feed.FavoritesIDs)
	}
	if got := contractPostAuthors(t, favoritesPosts); strings.Join(got, ",") != strings.Join(expected.Feed.FavoritesAuthors, ",") {
		t.Fatalf("favorites authors = %v, want %v", got, expected.Feed.FavoritesAuthors)
	}

	markReadBody := []byte(`{"lastSeenId":"` + expected.MarkRead.SyntheticID + `","keep":1}`)
	rewritten, shortCircuit, markChanged := rw.RewriteMarkRead(markReadBody)
	if shortCircuit || !markChanged {
		t.Fatalf("RewriteMarkRead shortCircuit=%v changed=%v", shortCircuit, markChanged)
	}
	var markPayload map[string]any
	if err := json.Unmarshal(rewritten, &markPayload); err != nil {
		t.Fatalf("decode rewritten mark-read: %v", err)
	}
	if markPayload["lastSeenId"] != expected.MarkRead.RewrittenID {
		t.Errorf("mark-read lastSeenId = %v, want %s", markPayload["lastSeenId"], expected.MarkRead.RewrittenID)
	}
	if number, ok := markPayload["keep"].(float64); !ok || number != 1 {
		t.Errorf("mark-read keep = %v, want 1", markPayload["keep"])
	}

	if newBody, short, changed := rw.RewriteMarkRead([]byte(`{"lastSeenId":"` + expected.MarkRead.OfficialID + `"}`)); short || changed || newBody != nil {
		t.Errorf("official mark-read should pass through unchanged: short=%v changed=%v body=%s", short, changed, newBody)
	}

	freshStore, err := postsrewrite.NewRewriterStore(postsrewrite.RewriterOptions{
		TargetHost: postsrewrite.DefaultTargetHost,
		ConfigPath: fixturePath,
	})
	if err != nil {
		t.Fatalf("fresh store: %v", err)
	}
	if newBody, short, changed := freshStore.Get().RewriteMarkRead(markReadBody); !short || !changed || newBody != nil {
		t.Errorf("mark-read without official id should short-circuit: short=%v changed=%v body=%s", short, changed, newBody)
	}

	favoritePath := postsrewrite.FavoritePathBase + expected.Favorite.SyntheticID + "/favorite"
	if id, synthetic := rw.SyntheticFavoriteID(favoritePath); !synthetic || id != expected.Favorite.SyntheticID {
		t.Errorf("SyntheticFavoriteID(%q) = %q, %v", favoritePath, id, synthetic)
	}
	officialFavoritePath := postsrewrite.FavoritePathBase + "OfficialContract002/favorite"
	if id, synthetic := rw.SyntheticFavoriteID(officialFavoritePath); synthetic || id != "OfficialContract002" {
		t.Errorf("official favorite should not be synthetic: id=%q synthetic=%v", id, synthetic)
	}
	if got := string(postsrewrite.LocalFavoriteResponse(http.MethodPost)); got != expected.Favorite.PostBody {
		t.Errorf("favorite POST body = %s, want %s", got, expected.Favorite.PostBody)
	}
	if got := string(postsrewrite.LocalFavoriteResponse(http.MethodDelete)); got != expected.Favorite.DeleteBody {
		t.Errorf("favorite DELETE body = %s, want %s", got, expected.Favorite.DeleteBody)
	}
}
