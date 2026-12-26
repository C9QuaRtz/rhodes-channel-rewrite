package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	"rhodes.local/postsrewrite"
	"rhodes.local/postsrewrite/certgen"
)

var logger = log.New(os.Stdout, "[win-proxy] ", log.LstdFlags|log.Lmicroseconds)

func logf(format string, args ...any) {
	logger.Printf(format, args...)
}

type proxyApp struct {
	serverCert  tls.Certificate
	targets     map[string]struct{}
	targetOrder []string
	pacProxy    string
	rewriter    *postsrewrite.RewriterStore
	transport   *http.Transport
}

func main() {
	listen := flag.String("listen", "127.0.0.1:8464", "local HTTP proxy listen address")
	targetsRaw := flag.String("targets", "ak-webview.hypergryph.com", "single SNI target host to decrypt; all other CONNECT traffic is raw-tunneled")
	configPath := flag.String("config", "rhodes-posts.json", "rhodes-posts.json path")
	certDir := flag.String("cert-dir", "", "directory for the local CA and server certificate")
	initCerts := flag.Bool("init-certs", false, "create or renew the local CA and server certificate, then exit")
	validateConfig := flag.String("validate-config", "", "validate a rhodes-posts config JSON and exit")
	flag.Parse()

	targets, targetOrder, err := parseTargets(*targetsRaw)
	if err != nil {
		logf("invalid -targets: %v", err)
		os.Exit(2)
	}

	if strings.TrimSpace(*validateConfig) != "" {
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
	if len(targetOrder) != 1 {
		logf("-targets must contain exactly one host")
		os.Exit(2)
	}
	if *initCerts {
		if strings.TrimSpace(*certDir) == "" {
			logf("-init-certs requires -cert-dir")
			os.Exit(2)
		}
		meta, err := certgen.Ensure(*certDir, targetOrder[0])
		if err != nil {
			logf("init certificates: %v", err)
			os.Exit(1)
		}
		logf("certificates ready: dir=%s ca_subject_hash=%s leaf_not_after=%s", *certDir, meta.CASubjectHash, meta.LeafNotAfter)
		return
	}
	if strings.TrimSpace(*certDir) == "" {
		logf("-cert-dir is required")
		os.Exit(2)
	}

	rewriter, err := postsrewrite.NewRewriterStore(postsrewrite.RewriterOptions{
		TargetHost: targetOrder[0],
		ConfigPath: *configPath,
		Logger:     logger,
	})
	if err != nil {
		logf("load config: %v", err)
		os.Exit(1)
	}

	if _, err := certgen.Ensure(*certDir, targetOrder[0]); err != nil {
		logf("ensure certificates: %v", err)
		os.Exit(1)
	}
	serverCert, err := certgen.LoadCertificate(*certDir, targetOrder[0])
	if err != nil {
		logf("load server certificate: %v", err)
		os.Exit(1)
	}

	transport := &http.Transport{
		Proxy:                 nil,
		ForceAttemptHTTP2:     false,
		DisableCompression:    true,
		TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
		ResponseHeaderTimeout: 25 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		IdleConnTimeout:       60 * time.Second,
		MaxIdleConns:          32,
		MaxIdleConnsPerHost:   8,
		DialContext:           (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
	}

	app := &proxyApp{
		serverCert:  serverCert,
		targets:     targets,
		targetOrder: targetOrder,
		rewriter:    rewriter,
		transport:   transport,
	}

	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		logf("listen %s: %v", *listen, err)
		os.Exit(1)
	}
	defer ln.Close()
	app.pacProxy = advertiseAddress(ln)

	rw := rewriter.Get()
	logf("listening on %s", ln.Addr())
	logf("MITM targets: %s (all other CONNECT traffic is raw-tunneled)", strings.Join(targetOrder, ", "))
	logf("rewriter: %s", rw.Summary())
	logf("certificate: %s (SANs: %s)", serverCert.Leaf.Subject.String(), strings.Join(serverCert.Leaf.DNSNames, ", "))
	for _, u := range rw.AssetURLs() {
		logf("local asset: %s", u)
	}

	for {
		conn, err := ln.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			logf("accept: %v", err)
			continue
		}
		go app.handleConn(conn)
	}
}

func parseTargets(raw string) (map[string]struct{}, []string, error) {
	targets := make(map[string]struct{})
	var order []string
	for _, part := range strings.Split(raw, ",") {
		host := normalizeHost(part)
		if host == "" {
			continue
		}
		if _, exists := targets[host]; exists {
			continue
		}
		targets[host] = struct{}{}
		order = append(order, host)
	}
	if len(order) == 0 {
		return nil, nil, errors.New("no targets configured")
	}
	return targets, order, nil
}

func advertiseAddress(ln net.Listener) string {
	host, port, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		return ln.Addr().String()
	}
	if host == "" || host == "::" || host == "0.0.0.0" {
		host = "127.0.0.1"
	}
	return net.JoinHostPort(host, port)
}

func (a *proxyApp) pacScript() string {
	hosts := make([]string, 0, len(a.targetOrder))
	for _, target := range a.targetOrder {
		hosts = append(hosts, "'"+strings.ReplaceAll(target, "'", "\\'")+"'")
	}
	return fmt.Sprintf(
		"function FindProxyForURL(url, host) {\n"+
			"  host = String(host || '').toLowerCase();\n"+
			"  if ([%s].indexOf(host) !== -1) return 'PROXY %s';\n"+
			"  return 'DIRECT';\n"+
			"}\n",
		strings.Join(hosts, ", "),
		a.pacProxy,
	)
}

func (a *proxyApp) handleConn(conn net.Conn) {
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(30 * time.Second))

	br := bufio.NewReader(conn)
	firstLine, err := br.ReadString('\n')
	if err != nil {
		return
	}
	fields := strings.Fields(strings.TrimSpace(firstLine))
	if len(fields) < 2 {
		writeSimpleResponse(conn, http.StatusBadRequest, "Bad Request", "bad proxy request\n")
		return
	}
	if !strings.EqualFold(fields[0], "CONNECT") {
		a.handlePlainHTTP(conn, io.MultiReader(strings.NewReader(firstLine), br))
		return
	}
	if err := discardHeaders(br); err != nil {
		return
	}

	target := fields[1]
	host, port, err := splitTarget(target)
	if err != nil {
		writeSimpleResponse(conn, http.StatusBadRequest, "Bad Request", "bad CONNECT target\n")
		return
	}
	if _, err := io.WriteString(conn, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		return
	}

	var raw net.Conn = conn
	if br.Buffered() > 0 {
		prefix := make([]byte, br.Buffered())
		if _, err := io.ReadFull(br, prefix); err != nil {
			return
		}
		raw = &prefixConn{Conn: conn, prefix: prefix}
	}

	rawHello, sni, err := readClientHello(raw)
	if err != nil {
		logf("CONNECT %s: reading ClientHello failed: %v", target, err)
		return
	}
	sniHost := normalizeHost(sni)
	connectHost := hostWithoutPort(host)
	connectAddr := net.JoinHostPort(host, port)

	if sniHost == "" {
		logf("TUNNEL %s (no SNI) -> %s", target, connectAddr)
		passThroughTo(raw, rawHello, connectAddr, connectHost)
		return
	}
	if _, ok := a.targets[sniHost]; !ok {
		logf("TUNNEL %s sni=%s", target, sniHost)
		passThroughTo(raw, rawHello, connectAddr, sniHost)
		return
	}

	replayConn := &prefixConn{Conn: raw, prefix: rawHello}
	tlsConn := tls.Server(replayConn, &tls.Config{
		Certificates: []tls.Certificate{a.serverCert},
		NextProtos:   []string{"http/1.1"},
		MinVersion:   tls.VersionTLS12,
	})
	if err := tlsConn.Handshake(); err != nil {
		logf("MITM %s sni=%s: TLS handshake failed: %v", target, sniHost, err)
		return
	}
	state := tlsConn.ConnectionState()
	logf("MITM %s sni=%s handshake=ok version=%s alpn=%q", target, sniHost,
		tls.VersionName(state.Version), state.NegotiatedProtocol)
	a.serveMITM(tlsConn, sniHost)
}

func (a *proxyApp) handlePlainHTTP(conn net.Conn, r io.Reader) {
	conn.SetReadDeadline(time.Now().Add(2 * time.Minute))
	req, err := http.ReadRequest(bufio.NewReader(r))
	if err != nil {
		return
	}
	defer req.Body.Close()
	body, err := io.ReadAll(io.LimitReader(req.Body, 16<<20))
	if err != nil {
		return
	}
	conn.SetReadDeadline(time.Time{})

	if req.URL.Host == "" {
		if (req.Method == http.MethodGet || req.Method == http.MethodHead) &&
			(req.URL.Path == "/proxy.pac" || req.URL.Path == "/wpad.dat") {
			headers := http.Header{
				"Content-Type":  {"application/x-ns-proxy-autoconfig; charset=utf-8"},
				"Cache-Control": {"no-store, max-age=0"},
			}
			writeHTTPResponse(conn, req, http.StatusOK, headers, []byte(a.pacScript()), true, "")
			return
		}
		if req.URL.Path == "/__rhodes/health" {
			writeJSONResponse(conn, req, http.StatusOK, []byte(`{"ok":true,"service":"windows-proxy"}`), true)
			return
		}
		writeSimpleResponse(conn, http.StatusBadRequest, "Bad Request", "absolute-form HTTP proxy request required\n")
		return
	}

	out := req.Clone(context.Background())
	out.RequestURI = ""
	if out.URL.Scheme == "" {
		out.URL.Scheme = "http"
	}
	if out.URL.Host == "" {
		out.URL.Host = req.Host
	}
	out.Host = out.URL.Host
	if len(body) == 0 {
		out.Body = http.NoBody
		out.ContentLength = 0
	} else {
		out.Body = io.NopCloser(bytes.NewReader(body))
		out.ContentLength = int64(len(body))
	}
	removeHopHeaders(out.Header)
	out.Header.Del("Content-Length")

	resp, err := a.transport.RoundTrip(out)
	if err != nil {
		writeSimpleResponse(conn, http.StatusBadGateway, "Bad Gateway", "upstream request failed\n")
		return
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return
	}
	writeHTTPResponse(conn, req, resp.StatusCode, resp.Header, respBody, true, resp.Status)
}

func (a *proxyApp) serveMITM(conn *tls.Conn, sni string) {
	defer conn.Close()
	br := bufio.NewReader(conn)
	for {
		conn.SetReadDeadline(time.Now().Add(2 * time.Minute))
		req, err := http.ReadRequest(br)
		if err != nil {
			if !errors.Is(err, io.EOF) && !isTimeoutError(err) {
				logf("MITM %s: read request failed: %v", sni, err)
			}
			return
		}
		conn.SetReadDeadline(time.Now().Add(30 * time.Second))
		if strings.EqualFold(req.Header.Get("Expect"), "100-continue") {
			_, _ = io.WriteString(conn, "HTTP/1.1 100 Continue\r\n\r\n")
		}
		body, err := io.ReadAll(req.Body)
		req.Body.Close()
		if err != nil {
			logf("MITM %s: read request body failed: %v", sni, err)
			return
		}
		conn.SetReadDeadline(time.Time{})
		req.Body = io.NopCloser(bytes.NewReader(body))
		if len(body) == 0 {
			req.Body = http.NoBody
			req.ContentLength = 0
		} else {
			req.ContentLength = int64(len(body))
		}

		closeAfter := clientWantsClose(req)
		logLine := fmt.Sprintf("HTTP %s %s%s", req.Method, sni, req.URL.Path)
		rw := a.rewriter.Get()

		if (req.Method == http.MethodGet || req.Method == http.MethodHead) &&
			strings.HasPrefix(req.URL.Path, postsrewrite.AssetPathPrefix) {
			name := strings.TrimPrefix(req.URL.Path, postsrewrite.AssetPathPrefix)
			asset, ok := rw.LookupAsset(name)
			if !ok {
				headers := http.Header{"Content-Type": {"text/plain; charset=utf-8"}}
				writeHTTPResponse(conn, req, http.StatusNotFound, headers, []byte("Not Found\n"), closeAfter, "")
				logf("%s -> 404 asset not found", logLine)
				if closeAfter {
					return
				}
				continue
			}
			headers := http.Header{
				"Content-Type":           {asset.MIME},
				"Cache-Control":          {"no-store, max-age=0"},
				"X-Content-Type-Options": {"nosniff"},
			}
			writeHTTPResponse(conn, req, http.StatusOK, headers, asset.Data, closeAfter, "")
			logf("%s -> 200 local asset (%d bytes)", logLine, len(asset.Data))
			if closeAfter {
				return
			}
			continue
		}

		if req.Method == http.MethodPost || req.Method == http.MethodDelete {
			if id, ok := rw.SyntheticFavoriteID(req.URL.Path); ok {
				favorited := req.Method != http.MethodDelete
				rw.SetSyntheticFavorite(id, favorited)
				writeJSONResponse(conn, req, http.StatusOK, postsrewrite.LocalFavoriteResponse(req.Method), closeAfter)
				logf("%s -> 200 local favorite (synthetic id %s favorited=%t)", logLine, id, favorited)
				if closeAfter {
					return
				}
				continue
			}
		}

		if req.Method == http.MethodPost && req.URL.Path == postsrewrite.MarkReadPath {
			newBody, shortCircuit, changed := rw.RewriteMarkRead(body)
			if shortCircuit {
				writeJSONResponse(conn, req, http.StatusOK, []byte(`{"code":0,"msg":"","data":null}`), closeAfter)
				logf("%s -> 200 local mark-read (no official id known yet)", logLine)
				if closeAfter {
					return
				}
				continue
			}
			if changed {
				body = newBody
				req.Body = io.NopCloser(bytes.NewReader(body))
				req.ContentLength = int64(len(body))
				logf("%s mark-read rewritten to official first post id", logLine)
			}
		}

		freshAPI := rw.Active() && postsrewrite.IsUncachedAPIGet(req.Method, req.URL.Path)
		if freshAPI {
			postsrewrite.StripConditionalRequestHeaders(req.Header)
		}
		resp, respBody, err := forwardRequest(a.transport, req, body, sni)
		if err != nil {
			logf("%s: upstream request failed: %v", logLine, err)
			writeSimpleResponse(conn, http.StatusBadGateway, "Bad Gateway", "upstream request failed\n")
			return
		}

		rewritten := false
		if freshAPI && req.URL.Path == postsrewrite.FeedPath && resp.StatusCode == http.StatusOK {
			feedBody := respBody
			canPatch := true
			if ce := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Encoding"))); ce != "" && ce != "identity" {
				if ce == "gzip" {
					if decoded, err := gunzip(respBody); err == nil {
						feedBody = decoded
						resp.Header.Del("Content-Encoding")
					} else {
						canPatch = false
					}
				} else {
					canPatch = false
				}
			}
			if canPatch {
				out, changed, patchErr := rw.PatchFeed(feedBody, req.URL.Query())
				if patchErr != nil {
					logf("%s: feed patch skipped: %v", logLine, patchErr)
					respBody = feedBody
				} else if changed {
					respBody = out
					rewritten = true
				} else {
					respBody = feedBody
				}
				postsrewrite.NormalizeAPIResponseHeaders(resp.Header)
				resp.Header.Set("Content-Type", "application/json; charset=utf-8")
			} else {
				logf("%s: feed response has unsupported Content-Encoding %q; forwarding unchanged", logLine, resp.Header.Get("Content-Encoding"))
			}
		} else if freshAPI && resp.StatusCode == http.StatusOK {
			postsrewrite.NormalizeAPIResponseHeaders(resp.Header)
			resp.Header.Set("Content-Type", "application/json; charset=utf-8")
		}

		writeHTTPResponse(conn, req, resp.StatusCode, resp.Header, respBody, closeAfter, resp.Status)
		if rewritten {
			logf("%s -> %d [feed rewritten]", logLine, resp.StatusCode)
		} else {
			logf("%s -> %d", logLine, resp.StatusCode)
		}
		if closeAfter {
			return
		}
	}
}

func forwardRequest(transport *http.Transport, req *http.Request, body []byte, sni string) (*http.Response, []byte, error) {
	out := req.Clone(context.Background())
	out.RequestURI = ""
	out.URL.Scheme = "https"
	host := req.Host
	if host == "" {
		host = sni
	}
	out.Host = host
	out.URL.Host = host
	out.Close = false
	if len(body) == 0 {
		out.Body = http.NoBody
		out.ContentLength = 0
	} else {
		out.Body = io.NopCloser(bytes.NewReader(body))
		out.ContentLength = int64(len(body))
	}
	removeHopHeaders(out.Header)
	out.Header.Del("Accept-Encoding")
	out.Header.Set("Accept-Encoding", "identity")
	out.Header.Del("Content-Length")

	resp, err := transport.RoundTrip(out)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return nil, nil, fmt.Errorf("read upstream response: %w", err)
	}
	return resp, respBody, nil
}

func writeHTTPResponse(w io.Writer, req *http.Request, status int, headers http.Header, body []byte, closeAfter bool, statusLine string) {
	if statusLine == "" {
		statusLine = fmt.Sprintf("%d %s", status, http.StatusText(status))
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, "HTTP/1.1 %s\r\n", statusLine)

	noBody := status == http.StatusNoContent || status == http.StatusNotModified || (status >= 100 && status < 200)
	headRequest := req.Method == http.MethodHead
	contentLength := ""
	if headRequest {
		contentLength = headers.Get("Content-Length")
	}

	keys := make([]string, 0, len(headers))
	for k := range headers {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		lower := strings.ToLower(k)
		switch lower {
		case "content-length", "connection", "keep-alive", "proxy-authenticate",
			"proxy-authorization", "proxy-connection", "te", "trailer", "transfer-encoding", "upgrade":
			continue
		}
		for _, v := range headers.Values(k) {
			fmt.Fprintf(&b, "%s: %s\r\n", k, v)
		}
	}
	if headRequest {
		if contentLength != "" {
			fmt.Fprintf(&b, "Content-Length: %s\r\n", contentLength)
		}
	} else if !noBody {
		fmt.Fprintf(&b, "Content-Length: %d\r\n", len(body))
	}
	if closeAfter {
		b.WriteString("Connection: close\r\n")
	}
	b.WriteString("\r\n")
	if !headRequest && !noBody {
		b.Write(body)
	}
	_, _ = w.Write(b.Bytes())
}

func writeJSONResponse(w io.Writer, req *http.Request, status int, body []byte, closeAfter bool) {
	headers := http.Header{
		"Content-Type":  {"application/json; charset=utf-8"},
		"Cache-Control": {"no-store, max-age=0"},
	}
	writeHTTPResponse(w, req, status, headers, body, closeAfter, "")
}

func writeSimpleResponse(w io.Writer, status int, statusText, body string) {
	resp := fmt.Sprintf("HTTP/1.1 %d %s\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s",
		status, statusText, len(body), body)
	_, _ = io.WriteString(w, resp)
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
	for _, name := range []string{
		"Connection", "Proxy-Connection", "Keep-Alive", "Proxy-Authenticate", "Proxy-Authorization",
		"Te", "Trailer", "Transfer-Encoding", "Upgrade",
	} {
		header.Del(name)
	}
	for _, name := range connectionTokens {
		header.Del(name)
	}
}

func clientWantsClose(req *http.Request) bool {
	if req.Close {
		return true
	}
	for _, value := range req.Header.Values("Connection") {
		for _, token := range strings.Split(value, ",") {
			if strings.EqualFold(strings.TrimSpace(token), "close") {
				return true
			}
		}
	}
	return false
}

func gunzip(data []byte) ([]byte, error) {
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	return io.ReadAll(io.LimitReader(zr, 64<<20))
}

func isTimeoutError(err error) bool {
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}
