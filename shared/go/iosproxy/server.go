package iosproxy

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"sort"
	"strings"
	"time"

	"rhodes.local/postsrewrite"
)

const (
	maxRequestBodyBytes = 16 << 20
	maxUpstreamBody     = 64 << 20
)

// Server holds the witness identity, origin cache, rewrite store and HTTP
// transport shared by the CONNECT and transparent entries.
type Server struct {
	Identity    WitnessIdentity
	Origins     *OriginChainCache
	Targets     map[string]struct{}
	TargetOrder []string
	Rewriter    *postsrewrite.RewriterStore
	Transport   *http.Transport
	Logger      *log.Logger
}

// NewTransport returns the HTTP/1.1-only upstream transport used for all
// rewritten feeds. Proxy is disabled so it never inherits the host proxy.
func NewTransport(insecureUpstream bool) *http.Transport {
	return &http.Transport{
		Proxy:                 nil,
		ForceAttemptHTTP2:     false,
		DisableCompression:    true,
		TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: insecureUpstream},
		ResponseHeaderTimeout: 25 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		IdleConnTimeout:       60 * time.Second,
		MaxIdleConns:          32,
		MaxIdleConnsPerHost:   8,
		DialContext:           (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
	}
}

// Logf writes a summary log line if a logger was configured.
func (s *Server) Logf(format string, args ...any) {
	if s != nil && s.Logger != nil {
		s.Logger.Printf(format, args...)
	}
}

// ServeMITM terminates TLS with the malformed witness leaf followed by the
// real origin chain and serves rewritten HTTP/1.1 requests on conn.
func (s *Server) ServeMITM(conn net.Conn, clientHello []byte, serverName string) {
	originChain, err := s.Origins.Get(serverName)
	if err != nil {
		s.Logf("MITM %s: fetch origin chain: %v", serverName, err)
		return
	}
	chain := make([][]byte, 0, len(originChain)+1)
	chain = append(chain, s.Identity.leafDER)
	chain = append(chain, originChain...)
	served := tls.Certificate{Certificate: chain, PrivateKey: s.Identity.cert.PrivateKey}
	conn.SetDeadline(time.Time{})
	replayed := &prefixedConn{Conn: conn, prefix: clientHello}
	tlsConn := tls.Server(replayed, &tls.Config{
		Certificates: []tls.Certificate{served},
		GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
			return &served, nil
		},
		NextProtos: []string{"http/1.1"},
		MinVersion: tls.VersionTLS12,
	})
	if err := tlsConn.Handshake(); err != nil {
		s.Logf("MITM %s: TLS handshake failed: %v", serverName, err)
		return
	}
	state := tlsConn.ConnectionState()
	s.Logf("MITM %s: handshake ok version=%s alpn=%q", serverName, tls.VersionName(state.Version), state.NegotiatedProtocol)
	s.serveRequests(tlsConn, serverName)
}

// RelayRaw forwards the already-read ClientHello and all subsequent bytes to
// addr without terminating TLS, preserving half-close semantics.
func (s *Server) RelayRaw(conn net.Conn, initial []byte, addr, host string) {
	upstream, err := net.DialTimeout("tcp", addr, 10*time.Second)
	if err != nil {
		s.Logf("passthrough %s: dial: %v", host, err)
		return
	}
	defer upstream.Close()
	if _, err := upstream.Write(initial); err != nil {
		s.Logf("passthrough %s: write ClientHello: %v", host, err)
		return
	}
	conn.SetDeadline(time.Time{})
	upstream.SetDeadline(time.Time{})
	done := make(chan struct{}, 2)
	copySide := func(dst, src net.Conn) {
		_, _ = io.Copy(dst, src)
		if closeWriter, ok := dst.(interface{ CloseWrite() error }); ok {
			_ = closeWriter.CloseWrite()
		}
		done <- struct{}{}
	}
	go copySide(upstream, conn)
	go copySide(conn, upstream)
	<-done
	<-done
}

func (s *Server) serveRequests(conn *tls.Conn, serverName string) {
	defer conn.Close()
	reader := bufio.NewReader(conn)
	for {
		conn.SetReadDeadline(time.Now().Add(2 * time.Minute))
		req, err := http.ReadRequest(reader)
		if err != nil {
			if !errors.Is(err, io.EOF) && !isTimeout(err) {
				s.Logf("%s: read request: %v", serverName, err)
			}
			return
		}
		conn.SetReadDeadline(time.Now().Add(30 * time.Second))
		if strings.EqualFold(req.Header.Get("Expect"), "100-continue") {
			_, _ = io.WriteString(conn, "HTTP/1.1 100 Continue\r\n\r\n")
		}
		body, err := readRequestBody(req.Body)
		if err != nil {
			_ = req.Body.Close()
			writeJSON(conn, req, http.StatusRequestEntityTooLarge, []byte(`{"code":-1,"msg":"request body too large"}`), true)
			return
		}
		resetRequestBody(req, body)
		conn.SetReadDeadline(time.Time{})
		closeAfter := wantsClose(req)

		rw := s.Rewriter.Get()
		if rw.Active() && postsrewrite.IsUncachedAPIGet(req.Method, req.URL.Path) {
			req.Header.Del("Accept-Encoding")
			postsrewrite.StripConditionalRequestHeaders(req.Header)
		}

		if handled := s.handleLocalResource(conn, req, rw, closeAfter); handled {
			if closeAfter {
				return
			}
			continue
		}
		handled, nextBody := s.handleSyntheticWrites(conn, req, body, rw, closeAfter)
		if handled {
			if closeAfter {
				return
			}
			continue
		}
		body = nextBody

		resp, respBody, err := forwardUpstream(s.Transport, req, body, serverName)
		if err != nil {
			s.Logf("%s %s: upstream request failed: %v", req.Method, req.URL.Path, err)
			WritePlain(conn, http.StatusBadGateway, "Bad Gateway", "upstream request failed\n")
			return
		}
		rewritten := s.applyAPIResponseRules(req, resp, &respBody, rw)
		writeResponse(conn, req, resp.StatusCode, resp.Header, respBody, closeAfter, resp.Status)
		if rewritten {
			s.Logf("FEED rewritten bytes=%d", len(respBody))
		}
		if closeAfter {
			return
		}
	}
}

var errBodyTooLarge = errors.New("request body too large")

func readRequestBody(body io.ReadCloser) ([]byte, error) {
	if body == nil {
		return nil, nil
	}
	defer body.Close()
	raw, err := io.ReadAll(io.LimitReader(body, maxRequestBodyBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxRequestBodyBytes {
		return nil, errBodyTooLarge
	}
	return raw, nil
}

func resetRequestBody(req *http.Request, body []byte) {
	if len(body) == 0 {
		req.Body = http.NoBody
		req.ContentLength = 0
		return
	}
	req.Body = io.NopCloser(bytes.NewReader(body))
	req.ContentLength = int64(len(body))
}

func (s *Server) handleLocalResource(conn io.Writer, req *http.Request, rw *postsrewrite.PostsRewriter, closeAfter bool) bool {
	if (req.Method != http.MethodGet && req.Method != http.MethodHead) ||
		!strings.HasPrefix(req.URL.Path, postsrewrite.AssetPathPrefix) {
		return false
	}
	name := strings.TrimPrefix(req.URL.Path, postsrewrite.AssetPathPrefix)
	asset, ok := rw.LookupAsset(name)
	if !ok {
		writeResponse(conn, req, http.StatusNotFound, http.Header{"Content-Type": {"text/plain; charset=utf-8"}}, []byte("Not Found\n"), closeAfter, "")
		return true
	}
	headers := http.Header{
		"Content-Type":           {asset.MIME},
		"Cache-Control":          {"no-store, max-age=0"},
		"X-Content-Type-Options": {"nosniff"},
	}
	writeResponse(conn, req, http.StatusOK, headers, asset.Data, closeAfter, "")
	return true
}

func (s *Server) handleSyntheticWrites(conn io.Writer, req *http.Request, body []byte, rw *postsrewrite.PostsRewriter, closeAfter bool) (bool, []byte) {
	if req.Method == http.MethodPost || req.Method == http.MethodDelete {
		if id, ok := rw.SyntheticFavoriteID(req.URL.Path); ok {
			favorited := req.Method != http.MethodDelete
			rw.SetSyntheticFavorite(id, favorited)
			writeJSON(conn, req, http.StatusOK, postsrewrite.LocalFavoriteResponse(req.Method), closeAfter)
			s.Logf("FAVORITE local id=%s method=%s favorited=%t", id, req.Method, favorited)
			return true, body
		}
	}
	if req.Method == http.MethodPost && req.URL.Path == postsrewrite.MarkReadPath {
		rewritten, shortCircuit, changed := rw.RewriteMarkRead(body)
		if shortCircuit {
			writeJSON(conn, req, http.StatusOK, []byte(`{"code":0,"msg":"","data":null}`), closeAfter)
			return true, body
		}
		if changed {
			return false, rewritten
		}
	}
	return false, body
}

func forwardUpstream(transport *http.Transport, req *http.Request, body []byte, serverName string) (*http.Response, []byte, error) {
	out := req.Clone(context.Background())
	out.RequestURI = ""
	out.URL.Scheme = "https"
	host := req.Host
	if host == "" {
		host = serverName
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
	stripHopHeaders(out.Header)
	out.Header.Del("Accept-Encoding")
	out.Header.Set("Accept-Encoding", "identity")
	out.Header.Del("Content-Length")

	resp, err := transport.RoundTrip(out)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxUpstreamBody))
	if err != nil {
		return nil, nil, err
	}
	return resp, raw, nil
}

func (s *Server) applyAPIResponseRules(req *http.Request, resp *http.Response, body *[]byte, rw *postsrewrite.PostsRewriter) bool {
	if !rw.Active() || resp.StatusCode != http.StatusOK {
		return false
	}
	uncached := postsrewrite.IsUncachedAPIGet(req.Method, req.URL.Path)
	if req.Method == http.MethodGet && req.URL.Path == postsrewrite.FeedPath {
		decoded := *body
		if encoding := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Encoding"))); encoding != "" && encoding != "identity" {
			if encoding != "gzip" {
				s.Logf("FEED unsupported Content-Encoding %q; forwarding unchanged", encoding)
				return false
			}
			gunzipped, err := gunzip(decoded)
			if err != nil {
				s.Logf("FEED gzip decode failed: %v", err)
				return false
			}
			decoded = gunzipped
			resp.Header.Del("Content-Encoding")
		}
		patched, changed, err := rw.PatchFeed(decoded, req.URL.Query())
		if err != nil {
			s.Logf("FEED patch failed: %v", err)
			*body = decoded
		} else if changed {
			*body = patched
		} else {
			*body = decoded
		}
		postsrewrite.NormalizeAPIResponseHeaders(resp.Header)
		resp.Header.Set("Content-Type", "application/json; charset=utf-8")
		return err == nil && changed
	}
	if uncached {
		postsrewrite.NormalizeAPIResponseHeaders(resp.Header)
		resp.Header.Set("Content-Type", "application/json; charset=utf-8")
	}
	return false
}

func gunzip(data []byte) ([]byte, error) {
	reader, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	return io.ReadAll(io.LimitReader(reader, maxUpstreamBody))
}

func stripHopHeaders(header http.Header) {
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

func wantsClose(req *http.Request) bool {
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

func writeJSON(w io.Writer, req *http.Request, status int, body []byte, closeAfter bool) {
	writeResponse(w, req, status, http.Header{
		"Content-Type":  {"application/json; charset=utf-8"},
		"Cache-Control": {"no-store, max-age=0"},
	}, body, closeAfter, "")
}

// WritePlain writes a minimal HTTP/1.1 text/plain response with Connection:
// close. It is shared with the CONNECT entry for protocol error replies.
func WritePlain(w io.Writer, status int, statusText, body string) {
	fmt.Fprintf(w, "HTTP/1.1 %d %s\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s",
		status, statusText, len(body), body)
}

func writeResponse(w io.Writer, req *http.Request, status int, headers http.Header, body []byte, closeAfter bool, statusLine string) {
	if statusLine == "" {
		statusLine = fmt.Sprintf("%d %s", status, http.StatusText(status))
	}
	var out bytes.Buffer
	fmt.Fprintf(&out, "HTTP/1.1 %s\r\n", statusLine)
	noBody := status == http.StatusNoContent || status == http.StatusNotModified || (status >= 100 && status < 200)
	head := req.Method == http.MethodHead
	keys := make([]string, 0, len(headers))
	for key := range headers {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		switch strings.ToLower(key) {
		case "content-length", "connection", "keep-alive", "proxy-authenticate",
			"proxy-authorization", "proxy-connection", "te", "trailer", "transfer-encoding", "upgrade":
			continue
		}
		for _, value := range headers.Values(key) {
			fmt.Fprintf(&out, "%s: %s\r\n", key, value)
		}
	}
	if head {
		if length := headers.Get("Content-Length"); length != "" {
			fmt.Fprintf(&out, "Content-Length: %s\r\n", length)
		}
	} else if !noBody {
		fmt.Fprintf(&out, "Content-Length: %d\r\n", len(body))
	}
	if closeAfter {
		out.WriteString("Connection: close\r\n")
	}
	out.WriteString("\r\n")
	if !head && !noBody {
		out.Write(body)
	}
	_, _ = w.Write(out.Bytes())
}

func isTimeout(err error) bool {
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}
