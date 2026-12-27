//go:build linux

package main

import (
	"bufio"
	"crypto/tls"
	"encoding/binary"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"syscall"
	"testing"
	"time"

	"rhodes.local/iosproxy"
)

func makeOriginalDstBuffer(port uint16, address [4]byte) []byte {
	raw := make([]byte, 16)
	binary.NativeEndian.PutUint16(raw[0:2], uint16(syscall.AF_INET))
	binary.BigEndian.PutUint16(raw[2:4], port)
	copy(raw[4:8], address[:])
	return raw
}

func TestParseOriginalDst(t *testing.T) {
	raw := makeOriginalDstBuffer(443, netip.MustParseAddr("198.51.100.23").As4())
	got, err := parseOriginalDst(raw)
	if err != nil {
		t.Fatalf("parseOriginalDst: %v", err)
	}
	if got.Addr().String() != "198.51.100.23" || got.Port() != 443 {
		t.Fatalf("parseOriginalDst = %s, want 198.51.100.23:443", got)
	}

	badFamily := makeOriginalDstBuffer(443, netip.MustParseAddr("198.51.100.23").As4())
	binary.NativeEndian.PutUint16(badFamily[0:2], uint16(syscall.AF_INET6))
	if _, err := parseOriginalDst(badFamily); err == nil {
		t.Fatal("non-AF_INET family should fail")
	}
	if _, err := parseOriginalDst([]byte{1, 2, 3, 4}); err == nil {
		t.Fatal("short sockaddr should fail")
	}
	if _, err := parseOriginalDst(makeOriginalDstBuffer(0, netip.MustParseAddr("198.51.100.23").As4())); err == nil {
		t.Fatal("port 0 should fail")
	}
	if _, err := parseOriginalDst(makeOriginalDstBuffer(443, [4]byte{0, 0, 0, 0})); err == nil {
		t.Fatal("unspecified address should fail")
	}
	if _, err := parseOriginalDst(makeOriginalDstBuffer(443, [4]byte{224, 0, 0, 1})); err == nil {
		t.Fatal("multicast address should fail")
	}
}

func TestParseIPv4Strict(t *testing.T) {
	if got, err := parseIPv4Strict(" 198.51.100.23 "); err != nil || got.String() != "198.51.100.23" {
		t.Fatalf("valid IPv4 = %v, %v", got, err)
	}
	for _, value := range []string{"", "127.0.0.1", "0.0.0.0", "224.0.0.1", "255.255.255.255", "2001:db8::1", "not-an-ip"} {
		if _, err := parseIPv4Strict(value); err == nil {
			t.Fatalf("parseIPv4Strict(%q) should fail", value)
		}
	}
}

func TestValidateTargetHostAndBroadcast(t *testing.T) {
	prefix := netip.MustParsePrefix("198.51.100.0/24")
	local := netip.MustParseAddr("198.51.100.10")
	if err := validateTargetHost(netip.MustParseAddr("198.51.100.23"), local, prefix); err != nil {
		t.Fatalf("valid target rejected: %v", err)
	}
	for _, addr := range []string{"198.51.100.10", "198.51.100.0", "198.51.100.255", "203.0.113.5"} {
		if err := validateTargetHost(netip.MustParseAddr(addr), local, prefix); err == nil {
			t.Fatalf("target %s should be rejected", addr)
		}
	}
	if got := broadcastAddr(netip.MustParsePrefix("198.51.100.16/28")); got.String() != "198.51.100.31" {
		t.Fatalf("broadcast(/28) = %s", got)
	}
	if got := broadcastAddr(netip.MustParsePrefix("198.51.100.0/24")); got.String() != "198.51.100.255" {
		t.Fatalf("broadcast(/24) = %s", got)
	}
	if err := validateTargetHost(netip.MustParseAddr("198.51.100.23"), local, netip.MustParsePrefix("198.51.100.23/32")); err == nil {
		t.Fatal("/32 should have no room for another host")
	}
}

func TestValidateGatewayIP(t *testing.T) {
	prefix := netip.MustParsePrefix("198.51.100.0/24")
	local := netip.MustParseAddr("198.51.100.10")
	targets := []netip.Addr{netip.MustParseAddr("198.51.100.23"), netip.MustParseAddr("198.51.100.24")}
	if err := validateGatewayIP(netip.MustParseAddr("198.51.100.1"), local, prefix, targets); err != nil {
		t.Fatalf("valid gateway rejected: %v", err)
	}
	for _, addr := range []string{"198.51.100.10", "198.51.100.0", "198.51.100.255", "198.51.100.23", "203.0.113.1"} {
		if err := validateGatewayIP(netip.MustParseAddr(addr), local, prefix, targets); err == nil {
			t.Fatalf("gateway %s should be rejected", addr)
		}
	}
}

func TestSelectInterfaceIPv4(t *testing.T) {
	first := interfaceIPv4Address{
		ip:     netip.MustParseAddr("198.51.100.10"),
		prefix: netip.MustParsePrefix("198.51.100.0/24"),
	}
	second := interfaceIPv4Address{
		ip:     netip.MustParseAddr("203.0.113.10"),
		prefix: netip.MustParsePrefix("203.0.113.0/24"),
	}
	candidates := []interfaceIPv4Address{first, second}

	if got, err := selectInterfaceIPv4("eth0", []interfaceIPv4Address{first}, nil); err != nil || got != first {
		t.Fatalf("single subnet selection = %+v, %v", got, err)
	}
	if got, err := selectInterfaceIPv4("eth0", candidates, []netip.Addr{
		netip.MustParseAddr("198.51.100.23"),
		netip.MustParseAddr("198.51.100.24"),
	}); err != nil || got != first {
		t.Fatalf("target subnet selection = %+v, %v", got, err)
	}
	if _, err := selectInterfaceIPv4("eth0", candidates, nil); err == nil {
		t.Fatal("multiple IPv4 addresses without explicit targets should fail")
	}
	if _, err := selectInterfaceIPv4("eth0", candidates, []netip.Addr{
		netip.MustParseAddr("198.51.100.23"),
		netip.MustParseAddr("203.0.113.24"),
	}); err == nil {
		t.Fatal("targets split across subnets should fail")
	}
	if _, err := selectInterfaceIPv4("eth0", candidates, []netip.Addr{netip.MustParseAddr("192.0.2.5")}); err == nil {
		t.Fatal("target outside every subnet should fail")
	}
	if _, err := selectInterfaceIPv4("eth0", nil, nil); err == nil {
		t.Fatal("interface without IPv4 should fail")
	}
}

func TestParseListenAddr(t *testing.T) {
	ifaceIP := netip.MustParseAddr("198.51.100.10")
	host, port, err := parseListenAddr("0.0.0.0:8463", ifaceIP)
	if err != nil || host != "0.0.0.0" || port != 8463 {
		t.Fatalf("parseListenAddr = %q %d %v", host, port, err)
	}
	host, port, err = parseListenAddr("198.51.100.10:9000", ifaceIP)
	if err != nil || host != "198.51.100.10" || port != 9000 {
		t.Fatalf("parseListenAddr iface = %q %d %v", host, port, err)
	}
	for _, raw := range []string{"[::]:8463", "198.51.100.99:8463", "0.0.0.0:0", "0.0.0.0:70000", "no-port"} {
		if _, _, err := parseListenAddr(raw, ifaceIP); err == nil {
			t.Fatalf("parseListenAddr(%q) should fail", raw)
		}
	}
}

func TestParseListenAddrForMultipleInterfaces(t *testing.T) {
	ips := []netip.Addr{
		netip.MustParseAddr("198.51.100.10"),
		netip.MustParseAddr("203.0.113.10"),
	}
	host, port, err := parseListenAddrForInterfaces("0.0.0.0:8463", ips)
	if err != nil || host != "0.0.0.0" || port != 8463 {
		t.Fatalf("multi-interface wildcard listen = %q %d %v", host, port, err)
	}
	if _, _, err := parseListenAddrForInterfaces("198.51.100.10:8463", ips); err == nil {
		t.Fatal("specific interface host must be rejected with multiple interfaces")
	}
	if _, _, err := parseListenAddrForInterfaces("0.0.0.0:8463", []netip.Addr{ips[0]}); err != nil {
		t.Fatalf("single-interface wildcard listen rejected: %v", err)
	}
}

func TestValidateDistinctTargetInterfaces(t *testing.T) {
	eth := interfaceSelection{
		iface: net.Interface{Name: "eth0", Index: 2},
		ipv4: interfaceIPv4Address{
			ip:     netip.MustParseAddr("198.51.100.10"),
			prefix: netip.MustParsePrefix("198.51.100.0/24"),
		},
	}
	wlan := interfaceSelection{
		iface: net.Interface{Name: "wlan0", Index: 3},
		ipv4: interfaceIPv4Address{
			ip:     netip.MustParseAddr("203.0.113.10"),
			prefix: netip.MustParsePrefix("203.0.113.0/24"),
		},
	}
	valid := []resolvedInterfacePlan{
		{
			selection: eth,
			targets:   []arpTarget{{IP: netip.MustParseAddr("198.51.100.23")}},
		},
		{
			selection: wlan,
			targets:   []arpTarget{{IP: netip.MustParseAddr("203.0.113.23")}},
		},
	}
	if err := validateDistinctTargetInterfaces(valid); err != nil {
		t.Fatalf("distinct targets rejected: %v", err)
	}
	duplicate := []resolvedInterfacePlan{
		{
			selection: eth,
			targets:   []arpTarget{{IP: netip.MustParseAddr("198.51.100.23")}},
		},
		{
			selection: wlan,
			targets:   []arpTarget{{IP: netip.MustParseAddr("198.51.100.23")}},
		},
	}
	err := validateDistinctTargetInterfaces(duplicate)
	if err == nil {
		t.Fatal("duplicate target across interfaces should be rejected")
	}
	if !strings.Contains(err.Error(), "eth0") || !strings.Contains(err.Error(), "wlan0") {
		t.Fatalf("duplicate target error lacks interface context: %v", err)
	}
}

func TestIsInterceptTarget(t *testing.T) {
	server := &iosproxy.Server{Targets: map[string]struct{}{"ak-webview.example": {}}}
	if !isInterceptTarget(server, "ak-webview.example") {
		t.Fatal("configured target should be intercepted")
	}
	if isInterceptTarget(server, "other.example") {
		t.Fatal("unlisted SNI must not be intercepted")
	}
	if isInterceptTarget(server, "") {
		t.Fatal("empty SNI must not be intercepted")
	}
	if isInterceptTarget(nil, "ak-webview.example") {
		t.Fatal("nil server must not intercept")
	}
}

func TestHandleTransparentStreamPassthrough(t *testing.T) {
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "relayed")
	}))
	defer upstream.Close()
	addr := upstream.Listener.Addr().(*net.TCPAddr)
	orig := netip.AddrPortFrom(netip.MustParseAddr("127.0.0.1"), uint16(addr.Port))
	server := &iosproxy.Server{
		Targets: map[string]struct{}{"target.invalid": {}},
		Logger:  log.New(io.Discard, "", 0),
	}

	clientConn, proxyConn := net.Pipe()
	defer clientConn.Close()
	go handleTransparentStream(server, proxyConn, orig)
	_ = clientConn.SetDeadline(time.Now().Add(10 * time.Second))

	client := tls.Client(clientConn, &tls.Config{ServerName: "unlisted.invalid", InsecureSkipVerify: true})
	if err := client.Handshake(); err != nil {
		t.Fatalf("client handshake: %v", err)
	}
	if _, err := io.WriteString(client, "GET / HTTP/1.1\r\nHost: unlisted.invalid\r\nConnection: close\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(client), nil)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != "relayed" {
		t.Fatalf("relayed body = %q", body)
	}
}

func TestHandleTransparentStreamRawRelaysNonTLS(t *testing.T) {
	cases := []struct {
		name    string
		payload []byte
	}{
		{name: "non-tls", payload: []byte{0x01, 'h', 'e', 'l', 'l', 'o'}},
		{name: "malformed-tls", payload: []byte{0x16, 0x03, 0x01, 0x00, 0x04, 0x02, 0x00, 0x00, 0x00}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			backend, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer backend.Close()
			seen := make(chan string, 1)
			go func() {
				conn, err := backend.Accept()
				if err != nil {
					seen <- ""
					return
				}
				defer conn.Close()
				buf := make([]byte, len(tc.payload))
				if _, err := io.ReadFull(conn, buf); err != nil {
					seen <- ""
					return
				}
				_, _ = conn.Write([]byte("ok"))
				seen <- string(buf)
			}()

			addr := backend.Addr().(*net.TCPAddr)
			orig := netip.AddrPortFrom(netip.MustParseAddr("127.0.0.1"), uint16(addr.Port))
			server := &iosproxy.Server{
				Targets: map[string]struct{}{"target.invalid": {}},
				Logger:  log.New(io.Discard, "", 0),
			}
			clientConn, proxyConn := net.Pipe()
			go handleTransparentStream(server, proxyConn, orig)
			_ = clientConn.SetDeadline(time.Now().Add(5 * time.Second))
			if _, err := clientConn.Write(tc.payload); err != nil {
				t.Fatal(err)
			}
			reply := make([]byte, 2)
			if _, err := io.ReadFull(clientConn, reply); err != nil {
				t.Fatalf("read reply: %v", err)
			}
			_ = clientConn.Close()
			if string(reply) != "ok" {
				t.Fatalf("reply = %q", reply)
			}
			select {
			case got := <-seen:
				if got != string(tc.payload) {
					t.Fatalf("backend saw %q, want %q", got, tc.payload)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("backend did not receive stream")
			}
		})
	}
}
