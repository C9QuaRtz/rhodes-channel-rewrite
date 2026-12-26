// Package postsrewrite implements the shared, transport-agnostic rewrite logic
// for the Windows, iOS and Android local proxies: config parsing/normalization,
// feed patching, synthetic assets, mark-read/favorite protection and hot reload.
package postsrewrite

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"log"
	"math"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	feedPath         = "/sub-server/communication-channel/api/posts"
	markReadPath     = "/sub-server/communication-channel/api/posts/mark-read"
	favoritePathBase = "/sub-server/communication-channel/api/posts/"
	assetPathPrefix  = "/__rhodes/assets/"
)

// Exported protocol constants shared by the transport layers.
const (
	DefaultTargetHost = "ak-webview.hypergryph.com"
	FeedPath          = feedPath
	CategoriesPath    = "/sub-server/communication-channel/api/categories"
	EmojisPath        = "/sub-server/communication-channel/api/emojis"
	MarkReadPath      = markReadPath
	FavoritePathBase  = favoritePathBase
	AssetPathPrefix   = assetPathPrefix
)

// Official emoji codes from /api/emojis (cached on 2026-12-25).
// Used only to protect literal ":code:" strings that the game's markup parser
// would otherwise render as "[code]" when the code is unknown.
var officialEmojiCodes = map[string]struct{}{
	"q9Oz": {}, "C93H": {}, "eqx7": {}, "JON6": {}, "t75L": {},
	"h5oD": {}, "iPQd": {}, "F00S": {}, "CdTc": {}, "GsO3": {},
	"v8bX": {}, "LlGU": {}, "K6Lq": {}, "GIwD": {}, "Jgyu": {},
	"k2q4": {}, "Tv9L": {}, "1xNn": {}, "Pwly": {}, "TDSg": {},
	"nxsY": {}, "clqF": {}, "lopk": {}, "GUBk": {}, "TS2s": {},
}

// Asset is a locally served image keyed by its content-derived filename.
type Asset struct {
	Name string
	MIME string
	Data []byte
}

type imageRef struct {
	url    string
	width  int
	height int
}

func (i imageRef) aspectRatio() float64 {
	if i.height <= 0 {
		return 1
	}
	return math.Round((float64(i.width)/float64(i.height))*1e6) / 1e6
}

type runtimePost struct {
	id            string
	mode          string
	index         int
	timestamp     int64
	order         int
	replacePostID string
	authorName    string
	authorColor   any // nil or "#RRGGBB"
	avatarURL     string
	content       string
	images        []imageRef
}

type runtimeConfig struct {
	officialIndex  int
	newPosts       []runtimePost
	insertGroups   map[int][]runtimePost
	insertIndexes  []int
	replacements   map[string]runtimePost
	replaceByIndex map[int]runtimePost
	syntheticIDs   map[string]struct{}
	syntheticPosts map[string]runtimePost
}

type PostsRewriter struct {
	targetHost string
	assets     map[string]Asset // filename -> bytes
	assetOrder []string

	config *runtimeConfig

	localFavorites      *localFavoriteState
	mu                  sync.Mutex
	lastOfficialFirstID string
}

type localFavoriteState struct {
	mu     sync.Mutex
	order  []string
	active map[string]struct{}
}

func newLocalFavoriteState() *localFavoriteState {
	return &localFavoriteState{active: make(map[string]struct{})}
}

func (s *localFavoriteState) set(id string, favorited bool) {
	if s == nil || id == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, existing := range s.order {
		if existing == id {
			s.order = append(s.order[:i], s.order[i+1:]...)
			break
		}
	}
	if !favorited {
		delete(s.active, id)
		return
	}
	s.active[id] = struct{}{}
	s.order = append(s.order, "")
	copy(s.order[1:], s.order)
	s.order[0] = id
}

func (s *localFavoriteState) isFavorited(id string) bool {
	if s == nil || id == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.active[id]
	return ok
}

func (s *localFavoriteState) snapshot() []string {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.order) == 0 {
		return nil
	}
	out := make([]string, 0, len(s.order))
	for _, id := range s.order {
		if _, ok := s.active[id]; ok {
			out = append(out, id)
		}
	}
	return out
}

// RewriterOptions configures a PostsRewriter / RewriterStore.
type RewriterOptions struct {
	TargetHost string
	ConfigPath string
	Logger     *log.Logger
}

func newPostsRewriter(opts RewriterOptions) (*PostsRewriter, error) {
	if opts.TargetHost == "" {
		return nil, errors.New("target host is required")
	}
	if strings.TrimSpace(opts.ConfigPath) == "" {
		return nil, errors.New("config path is required")
	}
	r := &PostsRewriter{
		targetHost:     normalizeHost(opts.TargetHost),
		assets:         make(map[string]Asset),
		localFavorites: newLocalFavoriteState(),
	}
	cfg, err := loadRuntimeConfig(opts.ConfigPath, r)
	if err != nil {
		return nil, fmt.Errorf("load config %s: %w", opts.ConfigPath, err)
	}
	r.config = cfg
	return r, nil
}

// HasConfig reports whether a posts config is loaded.
func (r *PostsRewriter) HasConfig() bool {
	return r != nil && r.config != nil
}

// Active reports whether the rewriter has a loaded config.
func (r *PostsRewriter) Active() bool {
	return r.HasConfig()
}

func (r *PostsRewriter) assetURL(name string) string {
	return "https://" + r.targetHost + assetPathPrefix + name
}

func (r *PostsRewriter) addAsset(mime string, data []byte) (Asset, error) {
	mime = normalizeImageMime(mime, data)
	if !supportedImageMime(mime) {
		return Asset{}, fmt.Errorf("unsupported image mime %q (supported: png, jpeg, webp, gif)", mime)
	}
	sum := sha256.Sum256(data)
	name := hex.EncodeToString(sum[:8]) + "." + extForMime(mime)
	if existing, ok := r.assets[name]; ok {
		return existing, nil
	}
	a := Asset{Name: name, MIME: mime, Data: append([]byte(nil), data...)}
	r.assets[name] = a
	r.assetOrder = append(r.assetOrder, name)
	return a, nil
}

func (r *PostsRewriter) LookupAsset(name string) (Asset, bool) {
	a, ok := r.assets[name]
	return a, ok
}

func (r *PostsRewriter) AssetURLs() []string {
	urls := make([]string, 0, len(r.assetOrder))
	for _, name := range r.assetOrder {
		urls = append(urls, r.assetURL(name))
	}
	return urls
}

// Summary returns a short human-readable description of the active config mode.
func (r *PostsRewriter) Summary() string {
	if r == nil || r.config == nil {
		return "mode=none assets=0"
	}
	return fmt.Sprintf(
		"mode=config inserts=%d insert_groups=%d replace_by_id=%d replace_by_index=%d assets=%d",
		len(r.config.newPosts),
		len(r.config.insertGroups),
		len(r.config.replacements),
		len(r.config.replaceByIndex),
		len(r.assets),
	)
}

func (r *PostsRewriter) setLastOfficialFirstID(id string) {
	if id == "" {
		return
	}
	r.mu.Lock()
	r.lastOfficialFirstID = id
	r.mu.Unlock()
}

func (r *PostsRewriter) getLastOfficialFirstID() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.lastOfficialFirstID
}

func (r *PostsRewriter) IsSyntheticID(id string) bool {
	if r.config == nil || id == "" {
		return false
	}
	_, ok := r.config.syntheticIDs[id]
	return ok
}

// SetSyntheticFavorite records the local favorite state for an inserted
// synthetic post. Synthetic posts do not exist upstream, so their state must
// be served consistently across category switches from this process.
func (r *PostsRewriter) SetSyntheticFavorite(id string, favorited bool) {
	if r == nil || !r.IsSyntheticID(id) || r.localFavorites == nil {
		return
	}
	r.localFavorites.set(id, favorited)
}

// IsSyntheticFavorited reports whether an inserted synthetic post is currently
// favorited in this proxy process.
func (r *PostsRewriter) IsSyntheticFavorited(id string) bool {
	if r == nil || r.localFavorites == nil {
		return false
	}
	return r.localFavorites.isFavorited(id)
}

// StripConditionalRequestHeaders removes cache validators from an outbound
// feed request so the upstream always returns a full JSON body instead of 304.
func StripConditionalRequestHeaders(header http.Header) {
	for _, name := range []string{
		"If-None-Match",
		"If-Modified-Since",
		"If-Match",
		"If-Unmodified-Since",
		"If-Range",
	} {
		header.Del(name)
	}
}

// IsUncachedAPIGet reports whether a GET belongs to the small set of channel
// APIs that must always receive a full 200 response body from the proxy.
func IsUncachedAPIGet(method, path string) bool {
	if method != http.MethodGet {
		return false
	}
	switch path {
	case FeedPath, CategoriesPath, EmojisPath:
		return true
	default:
		return false
	}
}

// NormalizeAPIResponseHeaders makes a proxied API response non-cacheable
// regardless of whether its payload was rewritten, preventing empty 304s.
func NormalizeAPIResponseHeaders(header http.Header) {
	header.Del("Content-Encoding")
	header.Del("ETag")
	header.Del("Last-Modified")
	header.Del("Content-MD5")
	header.Set("Cache-Control", "no-store, max-age=0")
}

func (r *PostsRewriter) SyntheticFavoriteID(path string) (string, bool) {
	if r.config == nil {
		return "", false
	}
	if !strings.HasPrefix(path, favoritePathBase) || !strings.HasSuffix(path, "/favorite") {
		return "", false
	}
	rest := strings.TrimPrefix(path, favoritePathBase)
	id := strings.TrimSuffix(rest, "/favorite")
	if id == "" || strings.Contains(id, "/") {
		return "", false
	}
	if decoded, err := url.PathUnescape(id); err == nil {
		id = decoded
	}
	return id, r.IsSyntheticID(id)
}

// PatchFeed rewrites a /api/posts response body. It returns the original bytes
// and changed=false when nothing applies.
func (r *PostsRewriter) PatchFeed(raw []byte, query url.Values) ([]byte, bool, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var payload map[string]any
	if err := dec.Decode(&payload); err != nil {
		return nil, false, fmt.Errorf("decode feed json: %w", err)
	}
	code, ok := intValue(payload["code"])
	if !ok || code != 0 {
		return nil, false, nil
	}
	data, ok := payload["data"].(map[string]any)
	if !ok {
		return nil, false, nil
	}
	rawPosts, ok := data["posts"].([]any)
	if !ok {
		return nil, false, nil
	}

	posts := make([]any, len(rawPosts))
	copy(posts, rawPosts)

	category := strings.ToLower(strings.TrimSpace(query.Get("category")))
	if category == "" {
		category = "all"
	}
	allFeed := category == "all"
	favoritesFeed := category == "favorites"
	firstPage := strings.TrimSpace(query.Get("cursor")) == ""

	firstOfficialID := ""
	if len(posts) > 0 {
		if first, ok := posts[0].(map[string]any); ok {
			firstOfficialID, _ = stringValue(first["id"])
		}
	}
	if firstPage && allFeed && firstOfficialID != "" {
		r.setLastOfficialFirstID(firstOfficialID)
	}

	changed := false
	if r.config != nil {
		for _, item := range posts {
			post, ok := item.(map[string]any)
			if !ok {
				continue
			}
			id, _ := stringValue(post["id"])
			if id == "" {
				continue
			}
			if replacement, ok := r.config.replacements[id]; ok {
				applyPostFields(post, replacement, false)
				changed = true
			}
		}

		if firstPage && allFeed {
			for idx, replacement := range r.config.replaceByIndex {
				if idx < 0 || idx >= len(posts) {
					continue
				}
				if post, ok := posts[idx].(map[string]any); ok {
					applyPostFields(post, replacement, false)
					changed = true
				}
			}

			if len(r.config.insertGroups) > 0 {
				existing := make(map[string]struct{})
				for _, item := range posts {
					if post, ok := item.(map[string]any); ok {
						if id, ok := stringValue(post["id"]); ok && id != "" {
							existing[id] = struct{}{}
						}
					}
				}

				merged := make([]any, 0, len(posts)+len(r.config.newPosts))
				officialCount := len(posts)
				groupPos := 0
				appendGroup := func(index int) {
					for _, newPost := range r.config.insertGroups[index] {
						if _, exists := existing[newPost.id]; exists {
							continue
						}
						existing[newPost.id] = struct{}{}
						merged = append(merged, newPost.toFeedMap(r.IsSyntheticFavorited(newPost.id)))
					}
				}
				for i := 0; i < officialCount; i++ {
					for groupPos < len(r.config.insertIndexes) && r.config.insertIndexes[groupPos] == i {
						appendGroup(r.config.insertIndexes[groupPos])
						groupPos++
					}
					merged = append(merged, posts[i])
				}
				for groupPos < len(r.config.insertIndexes) {
					appendGroup(r.config.insertIndexes[groupPos])
					groupPos++
				}
				if len(merged) != len(posts) {
					data["posts"] = merged
					changed = true
				}
			}
		}

		if firstPage && favoritesFeed && len(r.config.syntheticPosts) > 0 {
			existing := make(map[string]struct{}, len(posts))
			for _, item := range posts {
				post, ok := item.(map[string]any)
				if !ok {
					continue
				}
				if id, ok := stringValue(post["id"]); ok && id != "" {
					existing[id] = struct{}{}
				}
			}
			localFavorites := make([]any, 0)
			for _, id := range r.localFavorites.snapshot() {
				if _, exists := existing[id]; exists {
					continue
				}
				post, ok := r.config.syntheticPosts[id]
				if !ok {
					continue
				}
				existing[id] = struct{}{}
				localFavorites = append(localFavorites, post.toFeedMap(true))
			}
			if len(localFavorites) > 0 {
				data["posts"] = append(localFavorites, posts...)
				changed = true
			}
		}
	}

	if !changed {
		return raw, false, nil
	}
	out, err := json.Marshal(payload)
	if err != nil {
		return nil, false, fmt.Errorf("encode feed json: %w", err)
	}
	return out, true, nil
}

// RewriteMarkRead rewrites a mark-read request body. It returns:
//   - shortCircuit=true: do not forward; reply locally with {"code":0}.
//   - changed=true, shortCircuit=false: forward the returned body.
//   - changed=false: forward the original body unchanged.
func (r *PostsRewriter) RewriteMarkRead(body []byte) (newBody []byte, shortCircuit bool, changed bool) {
	if r.config == nil || len(body) == 0 || len(r.config.syntheticIDs) == 0 {
		return nil, false, false
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var payload map[string]any
	if err := dec.Decode(&payload); err != nil {
		return nil, false, false
	}
	lastSeen, ok := stringValue(payload["lastSeenId"])
	if !ok || !r.IsSyntheticID(lastSeen) {
		return nil, false, false
	}
	if official := r.getLastOfficialFirstID(); official != "" {
		payload["lastSeenId"] = official
		out, err := json.Marshal(payload)
		if err != nil {
			return nil, false, false
		}
		return out, false, true
	}
	return nil, true, true
}

func applyPostFields(post map[string]any, p runtimePost, synthetic bool) {
	post["type"] = "pic"
	post["title"] = nil
	post["content"] = p.content
	if len(p.images) > 0 {
		cover := p.images[0]
		post["coverUrl"] = cover.url
		post["coverAspectRatio"] = cover.aspectRatio()
	} else {
		post["coverUrl"] = ""
		post["coverAspectRatio"] = 1
	}
	post["coverParams"] = nil
	assets := make([]any, 0, len(p.images))
	for _, img := range p.images {
		assets = append(assets, map[string]any{
			"type":   "image",
			"url":    img.url,
			"width":  img.width,
			"height": img.height,
		})
	}
	post["assets"] = assets

	author, ok := post["author"].(map[string]any)
	if !ok {
		author = map[string]any{}
	}
	author["name"] = p.authorName
	author["avatar"] = p.avatarURL
	post["author"] = author

	post["displayParams"] = map[string]any{
		"authorNameColor":       p.authorColor,
		"detailAuthorNameColor": nil,
	}

	if synthetic {
		post["id"] = p.id
		post["likedBy"] = []any{}
		post["categories"] = []any{}
		post["isFavorited"] = false
		post["isNew"] = false
	}
}

func (p runtimePost) toFeedMap(favorited bool) map[string]any {
	post := map[string]any{
		"id":      p.id,
		"type":    "pic",
		"title":   nil,
		"content": p.content,
	}
	if len(p.images) > 0 {
		cover := p.images[0]
		post["coverUrl"] = cover.url
		post["coverAspectRatio"] = cover.aspectRatio()
	} else {
		post["coverUrl"] = ""
		post["coverAspectRatio"] = 1
	}
	post["coverParams"] = nil
	assets := make([]any, 0, len(p.images))
	for _, img := range p.images {
		assets = append(assets, map[string]any{
			"type":   "image",
			"url":    img.url,
			"width":  img.width,
			"height": img.height,
		})
	}
	post["assets"] = assets
	post["author"] = map[string]any{
		"name":   p.authorName,
		"avatar": p.avatarURL,
	}
	post["displayParams"] = map[string]any{
		"authorNameColor":       p.authorColor,
		"detailAuthorNameColor": nil,
	}
	post["likedBy"] = []any{}
	post["categories"] = []any{}
	post["isFavorited"] = favorited
	post["isNew"] = false
	return post
}

// protectLiteralEmojiCodes inserts U+200B after the opening colon of any
// ":code:" sequence that is not an official emoji code, preventing the game's
// markup parser from turning things like "12:30:45" into "[30]".
func protectLiteralEmojiCodes(text string) string {
	var b strings.Builder
	b.Grow(len(text))
	for i := 0; i < len(text); {
		if text[i] != ':' {
			b.WriteByte(text[i])
			i++
			continue
		}
		j := i + 1
		for j < len(text) && isEmojiCodeByte(text[j]) {
			j++
		}
		codeLen := j - (i + 1)
		if codeLen >= 2 && codeLen <= 32 && j < len(text) && text[j] == ':' {
			code := text[i+1 : j]
			b.WriteByte(':')
			if _, ok := officialEmojiCodes[code]; ok {
				b.WriteString(code)
				b.WriteByte(':')
				i = j + 1
			} else {
				// Leave the closing colon for the next iteration: in a chain
				// like "12:30:45:56" that colon can start another :code: match.
				b.WriteString("\u200b")
				b.WriteString(code)
				i = j
			}
			continue
		}
		b.WriteByte(':')
		i++
	}
	return b.String()
}

func isEmojiCodeByte(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-'
}

type postsConfigFile struct {
	Version   int    `json:"version"`
	Kind      string `json:"kind"`
	Placement struct {
		OfficialIndex int `json:"officialIndex"`
	} `json:"placement"`
	Posts []postConfigFile `json:"posts"`
}

type postConfigFile struct {
	ID            string  `json:"id"`
	Mode          string  `json:"mode"`
	Index         *int    `json:"index"`
	Time          string  `json:"time"`
	Timestamp     int64   `json:"timestamp"`
	ReplacePostID *string `json:"replacePostId"`
	Author        struct {
		Name      string       `json:"name"`
		NameColor *string      `json:"nameColor"`
		Avatar    encodedImage `json:"avatar"`
	} `json:"author"`
	Content string         `json:"content"`
	Images  []encodedImage `json:"images"`
}

type encodedImage struct {
	Mime   string `json:"mime"`
	Data   string `json:"data"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	Name   string `json:"name,omitempty"`
}

func loadRuntimeConfig(path string, r *PostsRewriter) (*runtimeConfig, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var file postsConfigFile
	if err := json.Unmarshal(raw, &file); err != nil {
		return nil, err
	}
	if file.Version != 1 {
		return nil, fmt.Errorf("unsupported version %d (expected 1)", file.Version)
	}
	if file.Kind != "" && file.Kind != "rhodes-posts" {
		return nil, fmt.Errorf("unexpected kind %q", file.Kind)
	}
	if file.Placement.OfficialIndex < 0 {
		return nil, errors.New("placement.officialIndex must be >= 0")
	}

	cfg := &runtimeConfig{
		officialIndex:  file.Placement.OfficialIndex,
		insertGroups:   make(map[int][]runtimePost),
		replacements:   make(map[string]runtimePost),
		replaceByIndex: make(map[int]runtimePost),
		syntheticIDs:   make(map[string]struct{}),
		syntheticPosts: make(map[string]runtimePost),
	}
	if len(file.Posts) == 0 {
		return cfg, nil
	}

	seenInsertIDs := make(map[string]struct{})
	for i, p := range file.Posts {
		rt, mode, postIndex, err := buildRuntimePost(i, p, cfg.officialIndex, r)
		if err != nil {
			return nil, fmt.Errorf("post[%d] (id=%s): %w", i, strings.TrimSpace(p.ID), err)
		}
		switch mode {
		case "insert":
			if rt.id == "" {
				rt.id = randomPostID()
			}
			if _, exists := seenInsertIDs[rt.id]; exists {
				return nil, fmt.Errorf("post[%d]: duplicate post id %q", i, rt.id)
			}
			seenInsertIDs[rt.id] = struct{}{}
			cfg.syntheticIDs[rt.id] = struct{}{}
			cfg.syntheticPosts[rt.id] = rt
			cfg.insertGroups[postIndex] = append(cfg.insertGroups[postIndex], rt)
		case "replace":
			if _, exists := cfg.replaceByIndex[postIndex]; exists {
				return nil, fmt.Errorf("post[%d]: duplicate replace index %d", i, postIndex)
			}
			cfg.replaceByIndex[postIndex] = rt
		case "replaceById":
			if rt.replacePostID == "" {
				return nil, fmt.Errorf("post[%d]: replacePostId is required for replaceById", i)
			}
			if _, exists := cfg.replacements[rt.replacePostID]; exists {
				return nil, fmt.Errorf("post[%d]: duplicate replacePostId %q", i, rt.replacePostID)
			}
			cfg.replacements[rt.replacePostID] = rt
		}
	}

	indexes := make([]int, 0, len(cfg.insertGroups))
	for idx := range cfg.insertGroups {
		indexes = append(indexes, idx)
	}
	sort.Ints(indexes)
	cfg.insertIndexes = indexes
	for _, idx := range indexes {
		group := cfg.insertGroups[idx]
		sort.SliceStable(group, func(i, j int) bool {
			if group[i].timestamp == group[j].timestamp {
				return group[i].order < group[j].order
			}
			return group[i].timestamp > group[j].timestamp
		})
		cfg.insertGroups[idx] = group
		cfg.newPosts = append(cfg.newPosts, group...)
	}
	return cfg, nil
}

func buildRuntimePost(order int, p postConfigFile, defaultIndex int, r *PostsRewriter) (runtimePost, string, int, error) {
	rt := runtimePost{order: order}
	replaceID := ""
	if p.ReplacePostID != nil {
		replaceID = strings.TrimSpace(*p.ReplacePostID)
	}
	mode := strings.TrimSpace(p.Mode)
	if mode == "" {
		if replaceID != "" {
			mode = "replaceById"
		} else {
			mode = "insert"
		}
	}
	switch mode {
	case "insert", "replace", "replaceById":
	default:
		return rt, mode, -1, fmt.Errorf("unsupported mode %q", p.Mode)
	}

	postIndex := -1
	if mode != "replaceById" {
		if p.Index != nil {
			postIndex = *p.Index
			if postIndex < 0 {
				return rt, mode, -1, errors.New("index must be >= 0")
			}
		} else {
			postIndex = defaultIndex
		}
	}

	rt.id = strings.TrimSpace(p.ID)
	rt.mode = mode
	rt.index = postIndex
	if mode == "replaceById" {
		if replaceID == "" {
			return rt, mode, -1, errors.New("replacePostId is required for replaceById")
		}
		rt.replacePostID = replaceID
	}
	rt.authorName = strings.TrimSpace(p.Author.Name)
	if rt.authorName == "" {
		return rt, mode, -1, errors.New("author.name is empty")
	}
	if p.Author.NameColor != nil {
		color := strings.TrimSpace(*p.Author.NameColor)
		if color != "" {
			if !isHexColor(color) {
				return rt, mode, -1, fmt.Errorf("invalid author.nameColor %q (expected #RRGGBB)", color)
			}
			rt.authorColor = color
		}
	}
	rt.timestamp = p.Timestamp
	if rt.timestamp <= 0 {
		rt.timestamp = parsePostTime(p.Time)
	}
	if mode == "insert" && rt.timestamp <= 0 {
		return rt, mode, -1, errors.New("timestamp or time is required for a new post")
	}
	rt.content = protectLiteralEmojiCodes(p.Content)

	if len(p.Images) == 0 {
		return rt, mode, -1, errors.New("at least one image is required")
	}
	avatar, err := decodeImage("avatar", p.Author.Avatar)
	if err != nil {
		return rt, mode, -1, err
	}
	avatarAsset, err := r.addAsset(avatar.mime, avatar.data)
	if err != nil {
		return rt, mode, -1, fmt.Errorf("avatar: %w", err)
	}
	rt.avatarURL = r.assetURL(avatarAsset.Name)

	for idx, img := range p.Images {
		decoded, err := decodeImage(fmt.Sprintf("images[%d]", idx), img)
		if err != nil {
			return rt, mode, -1, err
		}
		a, err := r.addAsset(decoded.mime, decoded.data)
		if err != nil {
			return rt, mode, -1, fmt.Errorf("images[%d]: %w", idx, err)
		}
		width, height := img.Width, img.Height
		if width <= 0 || height <= 0 {
			if cfg, _, decErr := image.DecodeConfig(bytes.NewReader(decoded.data)); decErr == nil && cfg.Width > 0 && cfg.Height > 0 {
				width, height = cfg.Width, cfg.Height
			} else {
				return rt, mode, -1, fmt.Errorf("images[%d]: missing/invalid width/height", idx)
			}
		}
		rt.images = append(rt.images, imageRef{
			url:    r.assetURL(a.Name),
			width:  width,
			height: height,
		})
	}
	return rt, mode, postIndex, nil
}

type decodedImage struct {
	mime string
	data []byte
}

func decodeImage(label string, img encodedImage) (decodedImage, error) {
	data := strings.TrimSpace(img.Data)
	if data == "" {
		return decodedImage{}, fmt.Errorf("%s data is empty", label)
	}
	if idx := strings.Index(data, ","); strings.HasPrefix(data, "data:") && idx > 0 {
		data = data[idx+1:]
	}
	decoded, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		if decoded, err = base64.RawStdEncoding.DecodeString(strings.TrimRight(data, "=")); err != nil {
			return decodedImage{}, fmt.Errorf("%s: invalid base64: %w", label, err)
		}
	}
	if len(decoded) == 0 {
		return decodedImage{}, fmt.Errorf("%s decoded to zero bytes", label)
	}
	return decodedImage{mime: normalizeImageMime(img.Mime, decoded), data: decoded}, nil
}

func normalizeImageMime(given string, data []byte) string {
	if detected := sniffImageMime(data); detected != "" {
		return detected
	}
	mime := strings.ToLower(strings.TrimSpace(strings.Split(given, ";")[0]))
	if mime == "" {
		mime = strings.ToLower(strings.TrimSpace(strings.Split(http.DetectContentType(data), ";")[0]))
	}
	if mime == "image/jpg" {
		mime = "image/jpeg"
	}
	return mime
}

func sniffImageMime(data []byte) string {
	detected := strings.ToLower(strings.TrimSpace(strings.Split(http.DetectContentType(data), ";")[0]))
	if supportedImageMime(detected) {
		return detected
	}
	return ""
}

func supportedImageMime(mime string) bool {
	switch mime {
	case "image/png", "image/jpeg", "image/webp", "image/gif":
		return true
	default:
		return false
	}
}

func extForMime(mime string) string {
	switch mime {
	case "image/png":
		return "png"
	case "image/jpeg":
		return "jpg"
	case "image/webp":
		return "webp"
	case "image/gif":
		return "gif"
	default:
		return "bin"
	}
}

func parsePostTime(value string) int64 {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	if t, err := time.Parse(time.RFC3339Nano, value); err == nil {
		return t.UnixMilli()
	}
	if t, err := time.Parse(time.RFC3339, value); err == nil {
		return t.UnixMilli()
	}
	for _, layout := range []string{"2006-01-02T15:04:05", "2006-01-02T15:04"} {
		if t, err := time.ParseInLocation(layout, value, time.Local); err == nil {
			return t.UnixMilli()
		}
	}
	return 0
}

func isHexColor(value string) bool {
	if len(value) != 7 || value[0] != '#' {
		return false
	}
	for i := 1; i < len(value); i++ {
		c := value[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func randomPostID() string {
	const alphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-"
	const n = 21
	buf := make([]byte, n)
	max := big.NewInt(int64(len(alphabet)))
	for i := 0; i < n; i++ {
		v, err := rand.Int(rand.Reader, max)
		if err != nil {
			buf[i] = alphabet[i]
			continue
		}
		buf[i] = alphabet[v.Int64()]
	}
	return string(buf)
}

func intValue(v any) (int, bool) {
	switch n := v.(type) {
	case json.Number:
		i, err := n.Int64()
		return int(i), err == nil
	case float64:
		return int(n), true
	case int:
		return n, true
	case int64:
		return int(n), true
	default:
		return 0, false
	}
}

func stringValue(v any) (string, bool) {
	s, ok := v.(string)
	return s, ok
}

func normalizeHost(host string) string {
	host = strings.ToLower(strings.TrimSpace(host))
	return strings.TrimSuffix(host, ".")
}

// ---------------------------------------------------------------- hot reload

type fileStamp struct {
	path    string
	exists  bool
	modTime int64
	size    int64
}

// RewriterStore hot-reloads a PostsRewriter when the config files change.
type RewriterStore struct {
	mu        sync.Mutex
	opts      RewriterOptions
	current   *PostsRewriter
	stamps    []fileStamp
	lastError string
	lastErrAt time.Time
}

// NewRewriterStore loads the initial config. A missing or invalid config fails
// startup; later reload failures keep the previous valid config.
func NewRewriterStore(opts RewriterOptions) (*RewriterStore, error) {
	rw, err := newPostsRewriter(opts)
	if err != nil {
		return nil, err
	}
	store := &RewriterStore{opts: opts, current: rw}
	store.stamps = takeStamps(watchedPaths(opts))
	return store, nil
}

func watchedPaths(opts RewriterOptions) []string {
	if strings.TrimSpace(opts.ConfigPath) == "" {
		return nil
	}
	return []string{opts.ConfigPath}
}

func takeStamps(paths []string) []fileStamp {
	stamps := make([]fileStamp, 0, len(paths))
	for _, path := range paths {
		stamp := fileStamp{path: path}
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			stamp.exists = true
			stamp.modTime = info.ModTime().UnixNano()
			stamp.size = info.Size()
		}
		stamps = append(stamps, stamp)
	}
	return stamps
}

func stampsEqual(a, b []fileStamp) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func (s *RewriterStore) logf(format string, args ...any) {
	if s.opts.Logger != nil {
		s.opts.Logger.Printf(format, args...)
	}
}

func (s *RewriterStore) maybeReload() {
	paths := watchedPaths(s.opts)
	stamps := takeStamps(paths)

	s.mu.Lock()
	if stampsEqual(s.stamps, stamps) {
		s.mu.Unlock()
		return
	}
	next, err := newPostsRewriter(s.opts)
	if err != nil {
		now := time.Now()
		if err.Error() != s.lastError || now.Sub(s.lastErrAt) >= 10*time.Second {
			s.logf("rewriter reload failed (keeping previous): %v", err)
			s.lastError = err.Error()
			s.lastErrAt = now
		}
		s.mu.Unlock()
		return
	}
	if s.current != nil {
		for name, asset := range s.current.assets {
			if _, exists := next.assets[name]; exists {
				continue
			}
			next.assets[name] = asset
			next.assetOrder = append(next.assetOrder, name)
		}
		next.localFavorites = s.current.localFavorites
		if id := s.current.getLastOfficialFirstID(); id != "" {
			next.setLastOfficialFirstID(id)
		}
	}
	s.current = next
	s.stamps = stamps
	s.lastError = ""
	s.mu.Unlock()
	s.logf("rewriter hot-reloaded: %s", next.Summary())
}

// Get reloads the config if watched files changed and returns the active rewriter.
func (s *RewriterStore) Get() *PostsRewriter {
	s.maybeReload()
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.current
}

// LocalFavoriteResponse returns the JSON body expected by the official
// frontend for a locally handled synthetic-post favorite request.
func LocalFavoriteResponse(method string) []byte {
	if method == http.MethodDelete {
		return []byte(`{"code":0,"msg":"","data":{"favorited":false}}`)
	}
	return []byte(`{"code":0,"msg":"","data":{"favorited":true}}`)
}

// ConfigSummary is the authoritative validation summary for CLIs and UIs.
type ConfigSummary struct {
	Posts         int `json:"posts"`
	Insert        int `json:"insert"`
	Replace       int `json:"replace"`
	ReplaceByID   int `json:"replaceById"`
	Assets        int `json:"assets"`
	OfficialIndex int `json:"officialIndex"`
}

// ValidateConfigFile validates a rhodes-posts.json file with the same parser
// and normalizer used by the proxies.
func ValidateConfigFile(path string) (ConfigSummary, error) {
	rw, err := newPostsRewriter(RewriterOptions{
		TargetHost: DefaultTargetHost,
		ConfigPath: path,
	})
	if err != nil {
		return ConfigSummary{}, err
	}
	if rw.config == nil {
		return ConfigSummary{}, errors.New("config is empty or could not be loaded")
	}
	cfg := rw.config
	return ConfigSummary{
		Posts:         len(cfg.newPosts) + len(cfg.replacements) + len(cfg.replaceByIndex),
		Insert:        len(cfg.newPosts),
		Replace:       len(cfg.replaceByIndex),
		ReplaceByID:   len(cfg.replacements),
		Assets:        len(rw.assets),
		OfficialIndex: cfg.officialIndex,
	}, nil
}
