package main

import (
	"bufio"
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

	"rhodes.local/iosproxy"
	"rhodes.local/postsrewrite"
)

var logger = log.New(os.Stdout, "[ios-proxy] ", log.LstdFlags|log.Lmicroseconds)

func logf(format string, args ...any) {
	logger.Printf(format, args...)
}

func main() {
	listenAddr := flag.String("addr", "0.0.0.0:8463", "listen address")
	targetsFlag := flag.String("targets", postsrewrite.DefaultTargetHost, "comma-separated SNI targets to intercept; other SNI values are passed through")
	configPath := flag.String("config", "rhodes-posts.json", "rhodes-posts.json path (required)")
	validateConfig := flag.String("validate-config", "", "validate a rhodes-posts config JSON and exit")
	control := flag.Bool("control", false, "emit a parseable test certificate instead of the malformed witness leaf (local testing only)")
	insecureUpstream := flag.Bool("insecure-upstream", false, "skip TLS verification on the proxy-to-origin leg")
	publicPort := flag.Int("public-port", 0, "port shown in the iPhone setup banner")
	showBanner := flag.Bool("banner", true, "print iPhone Wi-Fi proxy setup hints")
	flag.Parse()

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

	targets, targetOrder, err := iosproxy.ParseTargets(*targetsFlag)
	if err != nil {
		logf("invalid -targets: %v", err)
		os.Exit(2)
	}
	store, err := postsrewrite.NewRewriterStore(postsrewrite.RewriterOptions{
		TargetHost: targetOrder[0],
		ConfigPath: strings.TrimSpace(*configPath),
		Logger:     logger,
	})
	if err != nil {
		logf("load config: %v", err)
		os.Exit(1)
	}
	identity, err := iosproxy.NewWitnessIdentity(*control)
	if err != nil {
		logf("create witness identity: %v", err)
		os.Exit(1)
	}
	if *control {
		logf("WARNING: -control is for local testing only; the iPhone will reject this certificate")
	}

	app := &iosproxy.Server{
		Identity:    identity,
		Origins:     iosproxy.NewOriginChainCache(),
		Targets:     targets,
		TargetOrder: targetOrder,
		Rewriter:    store,
		Transport:   iosproxy.NewTransport(*insecureUpstream),
		Logger:      logger,
	}

	listener, err := net.Listen("tcp", *listenAddr)
	if err != nil {
		logf("listen %s: %v", *listenAddr, err)
		os.Exit(1)
	}
	defer listener.Close()

	rw := store.Get()
	logf("listening on %s", listener.Addr())
	logf("rewriter: %s", rw.Summary())
	logf("intercept targets: %s (all other TLS traffic is raw-tunneled)", strings.Join(targetOrder, ", "))
	for _, assetURL := range rw.AssetURLs() {
		logf("local asset: %s", assetURL)
	}
	if *showBanner {
		printProxyBanner(*publicPort, listener.Addr())
	}

	for {
		conn, err := listener.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			logf("accept: %v", err)
			continue
		}
		go handleConnection(app, conn)
	}
}

func printProxyBanner(publicPort int, actual net.Addr) {
	if publicPort <= 0 {
		_, portText, err := net.SplitHostPort(actual.String())
		if err != nil {
			return
		}
		parsed, err := strconv.Atoi(portText)
		if err != nil {
			return
		}
		publicPort = parsed
	}
	ip := firstLANIPv4()
	if ip == "" {
		ip = "<this-computer-lan-ip>"
	}
	fmt.Fprintf(os.Stderr,
		"\nOn the iPhone (own device/local network only):\n"+
			"  Wi-Fi -> (i) -> Configure Proxy -> Manual\n"+
			"  Server: %s   Port: %d   Authentication: Off\n"+
			"Only the configured target hosts are intercepted; other TLS traffic is passed through.\n"+
			"Turn Configure Proxy back to Off when finished.\n\n",
		ip, publicPort,
	)
}

func firstLANIPv4() string {
	if conn, err := net.DialTimeout("udp4", "192.0.2.1:80", time.Second); err == nil {
		defer conn.Close()
		if local, ok := conn.LocalAddr().(*net.UDPAddr); ok && local.IP.To4() != nil && !local.IP.IsLoopback() {
			return local.IP.String()
		}
	}
	addresses, err := net.InterfaceAddrs()
	if err != nil {
		return ""
	}
	for _, address := range addresses {
		network, ok := address.(*net.IPNet)
		if ok && network.IP.To4() != nil && !network.IP.IsLoopback() {
			return network.IP.String()
		}
	}
	return ""
}

func handleConnection(app *iosproxy.Server, conn net.Conn) {
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(30 * time.Second))
	reader := bufio.NewReader(conn)

	requestLine, err := reader.ReadString('\n')
	if err != nil {
		return
	}
	fields := strings.Fields(strings.TrimSpace(requestLine))
	if len(fields) < 2 {
		iosproxy.WritePlain(conn, http.StatusBadRequest, "Bad Request", "bad proxy request\n")
		return
	}
	if !strings.EqualFold(fields[0], http.MethodConnect) {
		iosproxy.WritePlain(conn, http.StatusBadRequest, "Bad Request",
			"HTTPS CONNECT proxy only. Configure this address as the iPhone Wi-Fi HTTP proxy.\n")
		return
	}
	if err := drainHeaderLines(reader); err != nil {
		return
	}

	targetHost, targetPort, err := splitTarget(fields[1])
	if err != nil {
		iosproxy.WritePlain(conn, http.StatusBadRequest, "Bad Request", "bad CONNECT target\n")
		return
	}
	if _, err := io.WriteString(conn, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		return
	}

	var first net.Conn = conn
	if buffered := reader.Buffered(); buffered > 0 {
		prefix := make([]byte, buffered)
		if _, err := io.ReadFull(reader, prefix); err != nil {
			return
		}
		first = iosproxy.NewPrefixedConn(conn, prefix)
	}

	clientHello, serverName, err := iosproxy.ReadClientHello(first)
	if err != nil {
		logf("CONNECT %s: read ClientHello: %v", fields[1], err)
		return
	}
	serverName = iosproxy.NormalizeHost(serverName)
	connectAddr := net.JoinHostPort(targetHost, targetPort)
	if serverName == "" {
		app.RelayRaw(first, clientHello, connectAddr, targetHost)
		return
	}
	if _, intercept := app.Targets[serverName]; !intercept {
		app.RelayRaw(first, clientHello, connectAddr, serverName)
		return
	}

	app.ServeMITM(first, clientHello, serverName)
}

func drainHeaderLines(reader *bufio.Reader) error {
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return err
		}
		if strings.TrimSpace(line) == "" {
			return nil
		}
	}
}

func splitTarget(value string) (string, string, error) {
	host, port, err := net.SplitHostPort(value)
	if err == nil {
		if host == "" {
			return "", "", errors.New("empty host")
		}
		if port == "" {
			port = "443"
		}
		return host, port, nil
	}
	host = strings.Trim(strings.TrimSpace(value), "[]")
	if host == "" {
		return "", "", errors.New("empty host")
	}
	return host, "443", nil
}
