package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"rhodes.local/postsrewrite"
	"rhodes.local/postsrewrite/certgen"
)

const (
	fallbackUpstreamIP = "43.145.18.240"
	dohEndpoint        = "https://dns.alidns.com/resolve?name=ak-webview.hypergryph.com&type=1"

	maxFeedBodyBytes = 16 << 20
)

var hopHeaders = []string{
	"Connection",
	"Proxy-Connection",
	"Keep-Alive",
	"Proxy-Authenticate",
	"Proxy-Authorization",
	"Te",
	"Trailer",
	"Transfer-Encoding",
	"Upgrade",
}

type localServer struct {
	upstream   http.RoundTripper
	upstreamIP string
	logger     *log.Logger
	posts      *postsrewrite.RewriterStore
}

func main() {
	listenAddr := flag.String("listen", "127.0.0.1:443", "TLS listen address")
	configPath := flag.String("config", "", "posts config JSON (required)")
	certDir := flag.String("cert-dir", "", "directory for the local CA and server certificate")
	initCerts := flag.Bool("init-certs", false, "create or renew the local CA and server certificate, then exit")
	host := flag.String("host", postsrewrite.DefaultTargetHost, "TLS target host")
	upstreamIP := flag.String("upstream-ip", "", "optional real upstream IP")
	dnsServers := flag.String("dns", "119.29.29.29:53,223.5.5.5:53", "comma-separated DNS servers for DoH bootstrap")
	validateConfig := flag.String("validate-config", "", "validate a rhodes-posts config JSON and exit")
	flag.Parse()

	if *validateConfig != "" {
		summary, err := postsrewrite.ValidateConfigFile(strings.TrimSpace(*validateConfig))
		if err != nil {
			fmt.Fprintf(os.Stderr, "配置无效：%v\n", err)
			os.Exit(2)
		}
		fmt.Printf(
			"配置有效：共 %d 条帖子（插入 %d · 按索引替换 %d · 按 ID 替换 %d）· 资源 %d · officialIndex %d\n",
			summary.Posts,
			summary.Insert,
			summary.Replace,
			summary.ReplaceByID,
			summary.Assets,
			summary.OfficialIndex,
		)
		return
	}

	if *initCerts {
		if strings.TrimSpace(*certDir) == "" {
			log.Fatal("-init-certs requires -cert-dir")
		}
		meta, err := certgen.Ensure(*certDir, *host)
		if err != nil {
			log.Fatalf("init certificates: %v", err)
		}
		encoded, _ := json.MarshalIndent(meta, "", "  ")
		fmt.Println(string(encoded))
		return
	}

	if strings.TrimSpace(*configPath) == "" {
		log.Fatal("-config is required")
	}
	if strings.TrimSpace(*certDir) == "" {
		log.Fatal("-cert-dir is required")
	}
	logger := log.New(os.Stdout, "[android-proxy] ", log.LstdFlags)
	store, err := postsrewrite.NewRewriterStore(postsrewrite.RewriterOptions{
		TargetHost: *host,
		ConfigPath: strings.TrimSpace(*configPath),
		Logger:     logger,
	})
	if err != nil {
		logger.Fatalf("load config: %v", err)
	}
	if _, err := certgen.Ensure(*certDir, *host); err != nil {
		logger.Fatalf("ensure certificates: %v", err)
	}
	certificate, err := certgen.LoadCertificate(*certDir, *host)
	if err != nil {
		logger.Fatalf("load certificate: %v", err)
	}

	resolvedIP := strings.TrimSpace(*upstreamIP)
	if resolvedIP == "" {
		resolver := newResolver(parseList(*dnsServers))
		resolvedIP, err = resolveUpstreamIP(resolver)
		if err != nil {
			resolvedIP = fallbackUpstreamIP
			logger.Printf("doh_resolve_failed err=%v fallback_ip=%s", err, resolvedIP)
		} else {
			logger.Printf("doh_resolved ip=%s", resolvedIP)
		}
	}

	directDialer := &net.Dialer{Timeout: 12 * time.Second, KeepAlive: 30 * time.Second}
	upstream := &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, network string, _ string) (net.Conn, error) {
			return directDialer.DialContext(ctx, network, net.JoinHostPort(resolvedIP, "443"))
		},
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          8,
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
	}

	app := &localServer{
		upstream:   upstream,
		upstreamIP: resolvedIP,
		logger:     logger,
		posts:      store,
	}
	if rw := store.Get(); !rw.HasConfig() {
		logger.Fatalf("config_path=%s is not valid", *configPath)
	} else {
		logger.Printf("config_path=%s %s", *configPath, rw.Summary())
	}

	tlsConfig := &tls.Config{
		Certificates: []tls.Certificate{certificate},
		NextProtos:   []string{"http/1.1"},
		MinVersion:   tls.VersionTLS12,
	}
	httpServer := &http.Server{
		Addr:              *listenAddr,
		Handler:           app,
		TLSConfig:         tlsConfig,
		TLSNextProto:      make(map[string]func(*http.Server, *tls.Conn, http.Handler)),
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       3 * time.Minute,
	}

	rawListener, err := net.Listen("tcp", *listenAddr)
	if err != nil {
		logger.Fatalf("listen: %v", err)
	}
	tlsListener := tls.NewListener(rawListener, tlsConfig)
	logger.Printf(
		"started listen=%s target=%s upstream_ip=%s",
		*listenAddr,
		*host,
		resolvedIP,
	)
	if err := httpServer.Serve(tlsListener); err != nil && !errors.Is(err, http.ErrServerClosed) {
		logger.Fatalf("serve: %v", err)
	}
}

func (s *localServer) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	if (request.Method == http.MethodGet || request.Method == http.MethodHead) &&
		strings.HasPrefix(request.URL.Path, postsrewrite.AssetPathPrefix) {
		s.serveAsset(writer, request)
		return
	}
	s.proxyUpstream(writer, request)
}

func (s *localServer) serveAsset(writer http.ResponseWriter, request *http.Request) {
	name := strings.TrimPrefix(request.URL.Path, postsrewrite.AssetPathPrefix)
	if name == "" || strings.Contains(name, "/") {
		http.NotFound(writer, request)
		return
	}
	asset, ok := s.posts.Get().LookupAsset(name)
	if !ok {
		http.NotFound(writer, request)
		return
	}
	writer.Header().Set("Content-Type", asset.MIME)
	writer.Header().Set("Content-Length", strconv.Itoa(len(asset.Data)))
	writer.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	writer.Header().Set("X-Content-Type-Options", "nosniff")
	writer.WriteHeader(http.StatusOK)
	if request.Method != http.MethodHead {
		_, _ = writer.Write(asset.Data)
	}
	s.logger.Printf("ASSET name=%s status=200 bytes=%d", name, len(asset.Data))
}

func (s *localServer) proxyUpstream(writer http.ResponseWriter, request *http.Request) {
	rw := s.posts.Get()
	if rw.HasConfig() {
		if request.Method == http.MethodPost && request.URL.Path == postsrewrite.MarkReadPath {
			if s.handleMarkRead(writer, request, rw) {
				return
			}
		}
		if request.Method == http.MethodPost || request.Method == http.MethodDelete {
			if id, synthetic := rw.SyntheticFavoriteID(request.URL.Path); synthetic {
				favorited := request.Method != http.MethodDelete
				rw.SetSyntheticFavorite(id, favorited)
				s.writeLocalBody(writer, postsrewrite.LocalFavoriteResponse(request.Method))
				s.logger.Printf("FAVORITE local id=%s method=%s favorited=%t", id, request.Method, favorited)
				return
			}
		}
	}

	outbound := request.Clone(context.Background())
	outbound.RequestURI = ""
	outbound.URL.Scheme = "https"
	outbound.URL.Host = postsrewrite.DefaultTargetHost
	outbound.Host = postsrewrite.DefaultTargetHost
	removeHopHeaders(outbound.Header)

	freshAPI := rw.Active() && postsrewrite.IsUncachedAPIGet(request.Method, request.URL.Path)
	if freshAPI {
		outbound.Header.Set("Accept-Encoding", "identity")
		postsrewrite.StripConditionalRequestHeaders(outbound.Header)
	}

	response, err := s.upstream.RoundTrip(outbound)
	if err != nil {
		s.logger.Printf("API_ERROR method=%s path=%s err=%v", request.Method, request.URL.Path, err)
		http.Error(writer, "upstream request failed", http.StatusBadGateway)
		return
	}
	defer response.Body.Close()

	if freshAPI && response.StatusCode == http.StatusOK {
		if request.URL.Path == postsrewrite.FeedPath {
			s.handleFeedResponse(writer, request, response, rw)
			return
		}
		s.handlePlainAPIResponse(writer, request, response)
		return
	}

	copyHeaders(writer.Header(), response.Header)
	writer.WriteHeader(response.StatusCode)
	if request.Method != http.MethodHead {
		_, _ = io.Copy(writer, response.Body)
	}
	s.logger.Printf("API method=%s path=%s status=%d", request.Method, request.URL.Path, response.StatusCode)
}

func (s *localServer) handlePlainAPIResponse(writer http.ResponseWriter, request *http.Request, response *http.Response) {
	raw, err := io.ReadAll(io.LimitReader(response.Body, maxFeedBodyBytes+1))
	if err != nil || len(raw) > maxFeedBodyBytes {
		s.logger.Printf("API_READ_ERROR path=%s err=%v", request.URL.Path, err)
		http.Error(writer, "upstream response read failed", http.StatusBadGateway)
		return
	}
	copyHeaders(writer.Header(), response.Header)
	postsrewrite.NormalizeAPIResponseHeaders(writer.Header())
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	writer.Header().Set("Content-Length", strconv.Itoa(len(raw)))
	writer.WriteHeader(response.StatusCode)
	if request.Method != http.MethodHead {
		_, _ = writer.Write(raw)
	}
	s.logger.Printf("API_UNCACHED path=%s bytes=%d", request.URL.Path, len(raw))
}

func (s *localServer) handleFeedResponse(writer http.ResponseWriter, request *http.Request, response *http.Response, rw *postsrewrite.PostsRewriter) {
	raw, err := io.ReadAll(io.LimitReader(response.Body, maxFeedBodyBytes+1))
	if err != nil {
		s.logger.Printf("FEED_READ_ERROR path=%s err=%v", request.URL.Path, err)
		http.Error(writer, "upstream feed read failed", http.StatusBadGateway)
		return
	}
	if len(raw) > maxFeedBodyBytes {
		s.logger.Printf("FEED_TOO_LARGE path=%s", request.URL.Path)
		http.Error(writer, "upstream feed too large", http.StatusBadGateway)
		return
	}

	encoding := strings.ToLower(strings.TrimSpace(response.Header.Get("Content-Encoding")))
	decoded := raw
	if encoding == "gzip" || encoding == "x-gzip" {
		reader, gzipErr := gzip.NewReader(bytes.NewReader(raw))
		if gzipErr != nil {
			s.writeRawResponse(writer, request, response, raw)
			return
		}
		decoded, gzipErr = io.ReadAll(io.LimitReader(reader, maxFeedBodyBytes+1))
		_ = reader.Close()
		if gzipErr != nil || len(decoded) > maxFeedBodyBytes {
			s.writeRawResponse(writer, request, response, raw)
			return
		}
	} else if encoding != "" && encoding != "identity" {
		s.writeRawResponse(writer, request, response, raw)
		return
	}

	query := request.URL.Query()
	patched, changed, err := rw.PatchFeed(decoded, query)
	if err != nil {
		s.logger.Printf("FEED_PATCH_ERROR query=%q err=%v", request.URL.RawQuery, err)
		patched = decoded
		changed = false
	}

	copyHeaders(writer.Header(), response.Header)
	postsrewrite.NormalizeAPIResponseHeaders(writer.Header())
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	writer.Header().Set("Content-Length", strconv.Itoa(len(patched)))
	writer.WriteHeader(response.StatusCode)
	if request.Method != http.MethodHead {
		_, _ = writer.Write(patched)
	}
	s.logger.Printf(
		"FEED query=%q changed=%t cursor=%t %s bytes=%d",
		request.URL.RawQuery,
		changed,
		query.Get("cursor") != "",
		rw.Summary(),
		len(patched),
	)
}

func (s *localServer) writeRawResponse(writer http.ResponseWriter, request *http.Request, response *http.Response, raw []byte) {
	copyHeaders(writer.Header(), response.Header)
	writer.Header().Set("Content-Length", strconv.Itoa(len(raw)))
	writer.WriteHeader(response.StatusCode)
	if request.Method != http.MethodHead {
		_, _ = writer.Write(raw)
	}
}

func (s *localServer) handleMarkRead(writer http.ResponseWriter, request *http.Request, rw *postsrewrite.PostsRewriter) bool {
	if request.Body == nil {
		return false
	}
	body, err := io.ReadAll(request.Body)
	_ = request.Body.Close()
	if err != nil {
		request.Body = io.NopCloser(bytes.NewReader(nil))
		return false
	}
	rewritten, shortCircuit, changed := rw.RewriteMarkRead(body)
	if shortCircuit {
		s.writeLocalBody(writer, []byte(`{"code":0,"msg":"","data":null}`))
		s.logger.Printf("MARK_READ local synthetic reason=no_official_id")
		return true
	}
	if !changed {
		request.Body = io.NopCloser(bytes.NewReader(body))
		return false
	}
	request.Body = io.NopCloser(bytes.NewReader(rewritten))
	request.ContentLength = int64(len(rewritten))
	request.TransferEncoding = nil
	request.Header.Set("Content-Length", strconv.Itoa(len(rewritten)))
	request.Header.Del("Transfer-Encoding")
	request.Header.Del("Content-Encoding")
	s.logger.Printf("MARK_READ rewrite bytes=%d", len(rewritten))
	return false
}

func (s *localServer) writeLocalBody(writer http.ResponseWriter, body []byte) {
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	writer.Header().Set("Content-Length", strconv.Itoa(len(body)))
	writer.Header().Set("Cache-Control", "no-store, max-age=0")
	writer.WriteHeader(http.StatusOK)
	_, _ = writer.Write(body)
}

func parseList(value string) []string {
	entries := make([]string, 0)
	for _, entry := range strings.Split(value, ",") {
		if trimmed := strings.TrimSpace(entry); trimmed != "" {
			entries = append(entries, trimmed)
		}
	}
	return entries
}

func newResolver(servers []string) *net.Resolver {
	return &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, network string, _ string) (net.Conn, error) {
			dialer := net.Dialer{Timeout: 5 * time.Second}
			var lastErr error
			for _, server := range servers {
				connection, err := dialer.DialContext(ctx, network, server)
				if err == nil {
					return connection, nil
				}
				lastErr = err
			}
			if lastErr == nil {
				lastErr = errors.New("no DNS servers configured")
			}
			return nil, lastErr
		},
	}
}

func resolveUpstreamIP(resolver *net.Resolver) (string, error) {
	dialer := &net.Dialer{Timeout: 5 * time.Second, Resolver: resolver}
	client := &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			Proxy:       nil,
			DialContext: dialer.DialContext,
		},
	}
	request, err := http.NewRequestWithContext(context.Background(), http.MethodGet, dohEndpoint, nil)
	if err != nil {
		return "", err
	}
	response, err := client.Do(request)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("DoH HTTP %d", response.StatusCode)
	}
	var payload struct {
		Answer []struct {
			Type int    `json:"type"`
			Data string `json:"data"`
		} `json:"Answer"`
	}
	if err := json.NewDecoder(response.Body).Decode(&payload); err != nil {
		return "", err
	}
	for _, answer := range payload.Answer {
		if answer.Type != 1 {
			continue
		}
		ip := net.ParseIP(answer.Data)
		if ip != nil && ip.To4() != nil {
			return ip.String(), nil
		}
	}
	return "", errors.New("no IPv4 answer")
}

func removeHopHeaders(header http.Header) {
	connectionTokens := make([]string, 0)
	for _, value := range header.Values("Connection") {
		for _, token := range strings.Split(value, ",") {
			if name := strings.TrimSpace(token); name != "" {
				connectionTokens = append(connectionTokens, name)
			}
		}
	}
	for _, name := range hopHeaders {
		header.Del(name)
	}
	for _, name := range connectionTokens {
		header.Del(name)
	}
}

func copyHeaders(destination http.Header, source http.Header) {
	for name, values := range source {
		if isHopHeader(name) {
			continue
		}
		for _, value := range values {
			destination.Add(name, value)
		}
	}
}

func isHopHeader(name string) bool {
	for _, hop := range hopHeaders {
		if strings.EqualFold(name, hop) {
			return true
		}
	}
	return false
}
