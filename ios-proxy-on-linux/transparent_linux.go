//go:build linux

package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"rhodes.local/iosproxy"
)

const (
	defaultStateFile       = "/run/rhodes-arp-proxy/state.json"
	transparentReadTimeout = 30 * time.Second
	soOriginalDst          = 80
)

type transparentPlan struct {
	ifaceName             string
	ifaceIndex            int
	ifaceMAC              net.HardwareAddr
	ifaceIP               netip.Addr
	ifacePrefix           netip.Prefix
	phoneIP               netip.Addr
	gatewayIP             netip.Addr
	phoneMAC              net.HardwareAddr
	gatewayMAC            net.HardwareAddr
	listenAddr            string
	listenPort            int
	stateFile             string
	nftRules              string
	firewallInput         firewallRule
	firewallForward       firewallRule
	oldIPForward          string
	oldAllSendRedirects   string
	oldIfaceSendRedirects string
}

func resolveTransparentPlan(opts transparentOptions) (*transparentPlan, error) {
	if opts.Interface == "" {
		return nil, errors.New("-iface is required")
	}
	if !safeInterfaceName(opts.Interface) {
		return nil, fmt.Errorf("invalid interface name %q", opts.Interface)
	}
	if opts.PhoneIP == "" {
		return nil, errors.New("-phone-ip is required")
	}
	phoneIP, err := parseIPv4Strict(opts.PhoneIP)
	if err != nil {
		return nil, fmt.Errorf("invalid -phone-ip: %w", err)
	}
	iface, err := net.InterfaceByName(opts.Interface)
	if err != nil {
		return nil, fmt.Errorf("lookup interface %q: %w", opts.Interface, err)
	}
	if iface.Flags&net.FlagUp == 0 {
		return nil, fmt.Errorf("interface %s is not up", iface.Name)
	}
	if iface.Flags&net.FlagLoopback != 0 {
		return nil, fmt.Errorf("interface %s is loopback; use the LAN interface", iface.Name)
	}
	if len(iface.HardwareAddr) != 6 {
		return nil, fmt.Errorf("interface %s has no 6-byte Ethernet address", iface.Name)
	}
	ifaceMAC := append(net.HardwareAddr(nil), iface.HardwareAddr...)
	ifaceIP, ifacePrefix, err := interfaceIPv4For(iface, phoneIP)
	if err != nil {
		return nil, err
	}
	if err := validatePhoneHost(phoneIP, ifaceIP, ifacePrefix); err != nil {
		return nil, err
	}

	gatewayIP := netip.Addr{}
	gatewayProvided := opts.GatewayIP != ""
	if gatewayProvided {
		gatewayIP, err = parseIPv4Strict(opts.GatewayIP)
		if err != nil {
			return nil, fmt.Errorf("invalid -gateway: %w", err)
		}
	} else if !opts.NoARP {
		gatewayIP, err = defaultGatewayForInterface(iface.Name)
		if err != nil {
			return nil, fmt.Errorf("resolve default gateway: %w", err)
		}
	}
	if gatewayProvided || !opts.NoARP {
		if gatewayIP == ifaceIP {
			return nil, fmt.Errorf("gateway %s equals local interface address %s", gatewayIP, ifaceIP)
		}
		if gatewayIP == phoneIP {
			return nil, fmt.Errorf("gateway %s equals phone address %s", gatewayIP, phoneIP)
		}
		if !ifacePrefix.Contains(gatewayIP) {
			return nil, fmt.Errorf("gateway %s is outside interface subnet %s", gatewayIP, ifacePrefix)
		}
	}

	listenHost, listenPort, err := parseListenAddr(opts.ListenAddr, ifaceIP)
	if err != nil {
		return nil, err
	}
	listenAddr := net.JoinHostPort(listenHost, strconv.Itoa(listenPort))

	var phoneMAC, gatewayMAC net.HardwareAddr
	if !opts.NoARP {
		phoneMAC, err = resolveNeighborMAC(iface.Name, phoneIP)
		if err != nil {
			return nil, fmt.Errorf("resolve iPhone MAC: %w", err)
		}
		gatewayMAC, err = resolveNeighborMAC(iface.Name, gatewayIP)
		if err != nil {
			return nil, fmt.Errorf("resolve gateway MAC: %w", err)
		}
		if err := validateNeighborMACs(ifaceMAC, phoneMAC, gatewayMAC); err != nil {
			return nil, err
		}
	}

	oldIPForward, err := readSysctl(sysctlIPForwardPath())
	if err != nil {
		return nil, fmt.Errorf("read net.ipv4.ip_forward: %w", err)
	}
	oldAllSendRedirects, err := readSysctl(sysctlAllSendRedirectsPath())
	if err != nil {
		return nil, fmt.Errorf("read net.ipv4.conf.all.send_redirects: %w", err)
	}
	oldIfaceSendRedirects, err := readSysctl(sysctlIfaceSendRedirectsPath(iface.Name))
	if err != nil {
		return nil, fmt.Errorf("read net.ipv4.conf.%s.send_redirects: %w", iface.Name, err)
	}

	firewallInput, firewallForward := buildFirewallRules(iface.Name, phoneIP.String(), listenPort)
	return &transparentPlan{
		ifaceName:             iface.Name,
		ifaceIndex:            iface.Index,
		ifaceMAC:              ifaceMAC,
		ifaceIP:               ifaceIP,
		ifacePrefix:           ifacePrefix,
		phoneIP:               phoneIP,
		gatewayIP:             gatewayIP,
		phoneMAC:              phoneMAC,
		gatewayMAC:            gatewayMAC,
		listenAddr:            listenAddr,
		listenPort:            listenPort,
		stateFile:             opts.StateFile,
		nftRules:              buildNFTRules(iface.Name, phoneIP.String(), listenPort),
		firewallInput:         firewallInput,
		firewallForward:       firewallForward,
		oldIPForward:          oldIPForward,
		oldAllSendRedirects:   oldAllSendRedirects,
		oldIfaceSendRedirects: oldIfaceSendRedirects,
	}, nil
}

func safeInterfaceName(name string) bool {
	if name == "" || len(name) > 15 {
		return false
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
		default:
			return false
		}
	}
	return true
}

func parseIPv4Strict(raw string) (netip.Addr, error) {
	addr, err := netip.ParseAddr(strings.TrimSpace(raw))
	if err != nil {
		return netip.Addr{}, err
	}
	if !addr.Is4() {
		return netip.Addr{}, fmt.Errorf("%q is not an IPv4 address", raw)
	}
	if addr.IsUnspecified() || addr.IsLoopback() || addr.IsMulticast() || addr.IsLinkLocalUnicast() ||
		addr == netip.AddrFrom4([4]byte{255, 255, 255, 255}) {
		return netip.Addr{}, fmt.Errorf("%q is not a usable unicast IPv4 address", raw)
	}
	return addr, nil
}

func interfaceIPv4For(iface *net.Interface, phone netip.Addr) (netip.Addr, netip.Prefix, error) {
	addrs, err := iface.Addrs()
	if err != nil {
		return netip.Addr{}, netip.Prefix{}, fmt.Errorf("list addresses on %s: %w", iface.Name, err)
	}
	type match struct {
		ip     netip.Addr
		prefix netip.Prefix
	}
	var matches []match
	for _, raw := range addrs {
		ipNet, ok := raw.(*net.IPNet)
		if !ok {
			continue
		}
		ip4 := ipNet.IP.To4()
		if ip4 == nil {
			continue
		}
		ones, bits := ipNet.Mask.Size()
		if bits != 32 {
			continue
		}
		ip := netip.AddrFrom4([4]byte(ip4))
		prefix := netip.PrefixFrom(ip, ones).Masked()
		if prefix.Contains(phone) {
			matches = append(matches, match{ip: ip, prefix: prefix})
		}
	}
	if len(matches) == 0 {
		return netip.Addr{}, netip.Prefix{}, fmt.Errorf("phone %s is not in any IPv4 subnet on %s", phone, iface.Name)
	}
	if len(matches) > 1 {
		return netip.Addr{}, netip.Prefix{}, fmt.Errorf("phone %s matches multiple IPv4 subnets on %s", phone, iface.Name)
	}
	return matches[0].ip, matches[0].prefix, nil
}

func validatePhoneHost(phone, local netip.Addr, prefix netip.Prefix) error {
	if phone == local {
		return fmt.Errorf("phone-ip %s matches the Linux interface address", phone)
	}
	if prefix.Bits() >= 32 {
		return fmt.Errorf("interface subnet %s has no room for another host", prefix)
	}
	if prefix.Bits() < 31 {
		if phone == prefix.Addr() || phone == broadcastAddr(prefix) {
			return fmt.Errorf("phone-ip %s is the network or broadcast address of %s", phone, prefix)
		}
	}
	return nil
}

func broadcastAddr(prefix netip.Prefix) netip.Addr {
	bytes := prefix.Addr().As4()
	bits := prefix.Bits()
	for i := 0; i < 4; i++ {
		bitStart := i * 8
		switch {
		case bitStart >= bits:
			bytes[i] = 0xff
		case bits < bitStart+8:
			hostBits := bitStart + 8 - bits
			bytes[i] |= byte((1 << hostBits) - 1)
		}
	}
	return netip.AddrFrom4(bytes)
}

func parseListenAddr(raw string, ifaceIP netip.Addr) (string, int, error) {
	host, portText, err := net.SplitHostPort(strings.TrimSpace(raw))
	if err != nil {
		return "", 0, fmt.Errorf("invalid -addr %q: %w", raw, err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return "", 0, fmt.Errorf("invalid -addr port %q", portText)
	}
	switch host {
	case "", "0.0.0.0":
		return "0.0.0.0", port, nil
	default:
		ip, err := parseIPv4Strict(host)
		if err != nil {
			return "", 0, fmt.Errorf("invalid -addr host %q: only IPv4 is supported", host)
		}
		if ip != ifaceIP {
			return "", 0, fmt.Errorf("-addr host %s must be 0.0.0.0 or interface address %s", ip, ifaceIP)
		}
		return ip.String(), port, nil
	}
}

func runTransparent(server *iosproxy.Server, opts transparentOptions) error {
	if opts.StateFile == "" {
		opts.StateFile = defaultStateFile
	}
	plan, err := resolveTransparentPlan(opts)
	if err != nil {
		return err
	}
	if opts.DryRun {
		printDryRun(plan, opts, server)
		if os.Geteuid() == 0 {
			if _, err := lookPath("nft"); err == nil {
				if err := validateNFTRules(plan.nftRules); err != nil {
					return fmt.Errorf("nft syntax check: %w", err)
				}
			} else {
				fmt.Println("dry-run: nft syntax check skipped (nft not found)")
			}
		} else {
			fmt.Println("dry-run: nft syntax check skipped (requires root)")
		}
		return nil
	}
	if os.Geteuid() != 0 {
		return errors.New("transparent mode requires root (CAP_NET_ADMIN + CAP_NET_RAW)")
	}
	if _, err := lookPath("nft"); err != nil {
		return fmt.Errorf("nft not found in PATH: %w", err)
	}
	if err := ensureCleanStart(opts.StateFile); err != nil {
		return err
	}
	if err := validateNFTRules(plan.nftRules); err != nil {
		return fmt.Errorf("nft syntax check: %w", err)
	}

	listener, err := net.Listen("tcp4", plan.listenAddr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", plan.listenAddr, err)
	}
	defer listener.Close()
	tcpAddr, ok := listener.Addr().(*net.TCPAddr)
	if !ok || tcpAddr.Port != plan.listenPort {
		return fmt.Errorf("listener bound to unexpected address %s", listener.Addr())
	}

	state := stateFromPlan(plan)
	if err := saveState(opts.StateFile, state); err != nil {
		return fmt.Errorf("write state %s: %w", opts.StateFile, err)
	}
	cleaned := false
	cleanup := func() error {
		if cleaned {
			return nil
		}
		cleaned = true
		return cleanupTransparentState(state, opts.StateFile)
	}
	defer func() {
		if !cleaned {
			_ = cleanup()
		}
	}()

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	if err := applyNFTRules(plan.nftRules); err != nil {
		return fmt.Errorf("install nft rules: %w", err)
	}
	if err := applyFirewallRules(plan.firewallInput, plan.firewallForward); err != nil {
		return fmt.Errorf("install scoped firewall accepts: %w", err)
	}
	if err := applySysctls(plan); err != nil {
		return fmt.Errorf("apply sysctls: %w", err)
	}
	var spoofer *arpSpoofer
	if !opts.NoARP {
		spoofer, err = startARPSpoofer(plan.ifaceIndex, plan.ifaceMAC, plan.phoneMAC, plan.gatewayMAC, plan.phoneIP, plan.gatewayIP)
		if err != nil {
			return fmt.Errorf("start ARP spoofer: %w", err)
		}
	}

	acceptDone := make(chan struct{})
	go func() {
		defer close(acceptDone)
		acceptTransparent(listener, server)
	}()

	rw := server.Rewriter.Get()
	gatewayText := "-"
	if plan.gatewayIP.IsValid() {
		gatewayText = plan.gatewayIP.String()
	}
	logf("transparent listener on %s (redirect tcp/443 -> %d)", plan.listenAddr, plan.listenPort)
	logf("interface=%s phone=%s gateway=%s arp=%t", plan.ifaceName, plan.phoneIP, gatewayText, !opts.NoARP)
	logf("rewriter: %s", rw.Summary())
	logf("intercept targets: %s (all other TLS traffic is raw-tunneled)", strings.Join(server.TargetOrder, ", "))
	for _, assetURL := range rw.AssetURLs() {
		logf("local asset: %s", assetURL)
	}
	logf("network state armed; Ctrl+C restores ARP, firewall, nft, and sysctl")

	sig := <-sigCh
	logf("received %s; restoring network state", sig)
	if spoofer != nil {
		spoofer.Stop()
	}
	cleanupErr := cleanup()
	listener.Close()
	<-acceptDone
	if cleanupErr != nil {
		logf("restore errors: %v", cleanupErr)
		return cleanupErr
	}
	logf("stopped; nft table removed, sysctl restored, ARP mapping restored")
	return nil
}

func printDryRun(plan *transparentPlan, opts transparentOptions, server *iosproxy.Server) {
	fmt.Println("dry-run: no system state will be changed")
	fmt.Printf("  interface: %s (index %d, MAC %s, IPv4 %s)\n", plan.ifaceName, plan.ifaceIndex, plan.ifaceMAC, plan.ifaceIP)
	fmt.Printf("  phone: %s", plan.phoneIP)
	if len(plan.phoneMAC) > 0 {
		fmt.Printf(" (MAC %s)", plan.phoneMAC)
	}
	fmt.Println()
	if plan.gatewayIP.IsValid() {
		fmt.Printf("  gateway: %s", plan.gatewayIP)
		if len(plan.gatewayMAC) > 0 {
			fmt.Printf(" (MAC %s)", plan.gatewayMAC)
		}
		fmt.Println()
	}
	fmt.Printf("  listener: %s (port %d, tcp/443 redirect target)\n", plan.listenAddr, plan.listenPort)
	fmt.Printf("  sysctl: net.ipv4.ip_forward %s -> 1\n", plan.oldIPForward)
	fmt.Printf("  sysctl: net.ipv4.conf.all.send_redirects %s -> 0\n", plan.oldAllSendRedirects)
	fmt.Printf("  sysctl: net.ipv4.conf.%s.send_redirects %s -> 0\n", plan.ifaceName, plan.oldIfaceSendRedirects)
	fmt.Printf("  firewall: iptables %s\n", strings.Join(plan.firewallInput.insertArgs(), " "))
	fmt.Printf("  firewall: iptables %s\n", strings.Join(plan.firewallForward.insertArgs(), " "))
	if opts.NoARP {
		fmt.Println("  ARP spoofing: disabled (-no-arp)")
	} else {
		fmt.Printf("  ARP spoofing: unicast reply every %s telling %s that gateway %s is at %s; restore frames on exit\n",
			arpSpoofInterval, plan.phoneIP, plan.gatewayIP, plan.ifaceMAC)
	}
	fmt.Printf("  intercept targets: %s\n", strings.Join(server.TargetOrder, ", "))
	fmt.Printf("  nft rules:\n%s", plan.nftRules)
}

func acceptTransparent(listener net.Listener, server *iosproxy.Server) {
	for {
		conn, err := listener.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			logf("TRANSPARENT accept: %v", err)
			continue
		}
		go handleTransparentConn(server, conn)
	}
}

func handleTransparentConn(server *iosproxy.Server, conn net.Conn) {
	defer conn.Close()
	orig, err := getOriginalDestination(conn)
	if err != nil {
		logf("TRANSPARENT: original destination: %v", err)
		return
	}
	if orig.Port() != 443 {
		logf("TRANSPARENT: unexpected original destination %s (only tcp/443 is redirected); closing", orig)
		return
	}
	handleTransparentStream(server, conn, orig)
}

func handleTransparentStream(server *iosproxy.Server, conn net.Conn, orig netip.AddrPort) {
	conn.SetDeadline(time.Now().Add(transparentReadTimeout))
	var first [1]byte
	if _, err := io.ReadFull(conn, first[:]); err != nil {
		logf("TRANSPARENT %s: read initial byte: %v", orig, err)
		return
	}
	if first[0] != 0x16 {
		logf("TRANSPARENT %s: non-TLS stream (first byte 0x%02x); raw relay", orig, first[0])
		server.RelayRaw(conn, first[:], orig.String(), orig.String())
		return
	}
	recorder := &recordingConn{Conn: iosproxy.NewPrefixedConn(conn, first[:])}
	clientHello, serverName, err := iosproxy.ReadClientHello(recorder)
	if err != nil {
		consumed := recorder.stopAndBytes()
		logf("TRANSPARENT %s: unparseable TLS stream (%v); raw relay", orig, err)
		server.RelayRaw(conn, consumed, orig.String(), orig.String())
		return
	}
	serverName = iosproxy.NormalizeHost(serverName)
	if isInterceptTarget(server, serverName) {
		logf("TRANSPARENT %s: intercept SNI %s", orig, serverName)
		server.ServeMITM(conn, clientHello, serverName)
		return
	}
	logHost := serverName
	if logHost == "" {
		logHost = orig.String()
	}
	logf("TRANSPARENT %s: passthrough SNI %q", orig, serverName)
	server.RelayRaw(conn, clientHello, orig.String(), logHost)
}

type recordingConn struct {
	net.Conn
	mu      sync.Mutex
	buf     bytes.Buffer
	stopped bool
}

func (c *recordingConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if n > 0 {
		c.mu.Lock()
		if !c.stopped {
			_, _ = c.buf.Write(p[:n])
		}
		c.mu.Unlock()
	}
	return n, err
}

func (c *recordingConn) stopAndBytes() []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stopped = true
	out := append([]byte(nil), c.buf.Bytes()...)
	c.buf.Reset()
	return out
}

func isInterceptTarget(server *iosproxy.Server, serverName string) bool {
	if server == nil || serverName == "" {
		return false
	}
	_, ok := server.Targets[serverName]
	return ok
}

func getOriginalDestination(conn net.Conn) (netip.AddrPort, error) {
	tcpConn, ok := conn.(*net.TCPConn)
	if !ok {
		return netip.AddrPort{}, fmt.Errorf("expected *net.TCPConn, got %T", conn)
	}
	rawConn, err := tcpConn.SyscallConn()
	if err != nil {
		return netip.AddrPort{}, err
	}
	var raw [16]byte
	valueLen := uint32(len(raw))
	var sockErr syscall.Errno
	controlErr := rawConn.Control(func(fd uintptr) {
		_, _, errno := syscall.Syscall6(
			syscall.SYS_GETSOCKOPT,
			fd,
			syscall.IPPROTO_IP,
			soOriginalDst,
			uintptr(unsafe.Pointer(&raw[0])),
			uintptr(unsafe.Pointer(&valueLen)),
			0,
		)
		if errno != 0 {
			sockErr = errno
		}
	})
	if controlErr != nil {
		return netip.AddrPort{}, controlErr
	}
	if sockErr != 0 {
		return netip.AddrPort{}, fmt.Errorf("getsockopt(SO_ORIGINAL_DST): %w", sockErr)
	}
	return parseOriginalDst(raw[:valueLen])
}

func parseOriginalDst(raw []byte) (netip.AddrPort, error) {
	if len(raw) < 8 {
		return netip.AddrPort{}, fmt.Errorf("SO_ORIGINAL_DST returned %d bytes", len(raw))
	}
	family := binary.NativeEndian.Uint16(raw[:2])
	if family != uint16(syscall.AF_INET) {
		return netip.AddrPort{}, fmt.Errorf("SO_ORIGINAL_DST family = %d, want AF_INET", family)
	}
	port := binary.BigEndian.Uint16(raw[2:4])
	if port == 0 {
		return netip.AddrPort{}, errors.New("SO_ORIGINAL_DST returned port 0")
	}
	addr := netip.AddrFrom4([4]byte{raw[4], raw[5], raw[6], raw[7]})
	if addr.IsUnspecified() || addr.IsMulticast() {
		return netip.AddrPort{}, fmt.Errorf("SO_ORIGINAL_DST returned unusable address %s", addr)
	}
	return netip.AddrPortFrom(addr, port), nil
}
