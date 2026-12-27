//go:build linux

package main

import (
	"bufio"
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

type transparentInterfacePlan struct {
	ifaceName             string
	ifaceIndex            int
	ifaceMAC              net.HardwareAddr
	ifaceIP               netip.Addr
	ifacePrefix           netip.Prefix
	targets               []arpTarget
	gatewayIP             netip.Addr
	gatewayMAC            net.HardwareAddr
	oldIfaceSendRedirects string
	firewallInput         []firewallRule
	firewallForward       []firewallRule
}

type transparentPlan struct {
	interfaces          []transparentInterfacePlan
	listenAddr          string
	listenPort          int
	stateFile           string
	nftRules            string
	oldIPForward        string
	oldAllSendRedirects string
}

type resolvedInterfacePlan struct {
	selection  interfaceSelection
	gatewayIP  netip.Addr
	gatewayMAC net.HardwareAddr
	targets    []arpTarget
}

func resolveTransparentPlan(opts transparentOptions) (*transparentPlan, error) {
	return resolveTransparentPlanWithIO(opts, os.Stdin, os.Stdout)
}

func resolveTransparentPlanWithIO(opts transparentOptions, in io.Reader, out io.Writer) (*transparentPlan, error) {
	reader := bufio.NewReader(in)

	explicitTargets := strings.TrimSpace(opts.PhoneIPs) != ""
	var requestedTargets []netip.Addr
	if explicitTargets {
		var err error
		requestedTargets, err = parseIPv4List(opts.PhoneIPs)
		if err != nil {
			return nil, fmt.Errorf("invalid -phone-ip: %w", err)
		}
	}

	explicitGateway := netip.Addr{}
	if strings.TrimSpace(opts.GatewayIP) != "" {
		var err error
		explicitGateway, err = parseIPv4Strict(opts.GatewayIP)
		if err != nil {
			return nil, fmt.Errorf("invalid -gateway: %w", err)
		}
	}

	selections, err := resolveInterfaceSelections(opts, requestedTargets, explicitGateway, reader, out)
	if err != nil {
		return nil, err
	}

	var resolved []resolvedInterfacePlan
	if explicitTargets {
		resolved, err = resolveExplicitTargetInterfaces(opts, selections, explicitGateway, reader, out)
	} else {
		resolved, err = scanAndResolveInterfaces(opts, selections, explicitGateway, reader, out)
	}
	if err != nil {
		return nil, err
	}
	if len(resolved) == 0 {
		return nil, errors.New("no target devices selected")
	}
	if err := validateDistinctTargetInterfaces(resolved); err != nil {
		return nil, err
	}

	ifaceIPs := make([]netip.Addr, len(resolved))
	for i, item := range resolved {
		ifaceIPs[i] = item.selection.ipv4.ip
	}
	listenHost, listenPort, err := parseListenAddrForInterfaces(opts.ListenAddr, ifaceIPs)
	if err != nil {
		return nil, err
	}
	listenAddr := net.JoinHostPort(listenHost, strconv.Itoa(listenPort))

	oldIPForward, err := readSysctl(sysctlIPForwardPath())
	if err != nil {
		return nil, fmt.Errorf("read net.ipv4.ip_forward: %w", err)
	}
	oldAllSendRedirects, err := readSysctl(sysctlAllSendRedirectsPath())
	if err != nil {
		return nil, fmt.Errorf("read net.ipv4.conf.all.send_redirects: %w", err)
	}

	interfaces := make([]transparentInterfacePlan, 0, len(resolved))
	ruleTargets := make([]interfaceRuleTargets, 0, len(resolved))
	for _, item := range resolved {
		oldIfaceSendRedirects, err := readSysctl(sysctlIfaceSendRedirectsPath(item.selection.iface.Name))
		if err != nil {
			return nil, fmt.Errorf("read net.ipv4.conf.%s.send_redirects: %w", item.selection.iface.Name, err)
		}
		targetIPStrings := make([]string, len(item.targets))
		for i, target := range item.targets {
			targetIPStrings[i] = target.IP.String()
		}
		firewallInput, firewallForward := buildFirewallRules(item.selection.iface.Name, targetIPStrings, listenPort)
		interfaces = append(interfaces, transparentInterfacePlan{
			ifaceName:             item.selection.iface.Name,
			ifaceIndex:            item.selection.iface.Index,
			ifaceMAC:              append(net.HardwareAddr(nil), item.selection.iface.HardwareAddr...),
			ifaceIP:               item.selection.ipv4.ip,
			ifacePrefix:           item.selection.ipv4.prefix,
			targets:               item.targets,
			gatewayIP:             item.gatewayIP,
			gatewayMAC:            item.gatewayMAC,
			oldIfaceSendRedirects: oldIfaceSendRedirects,
			firewallInput:         firewallInput,
			firewallForward:       firewallForward,
		})
		ruleTargets = append(ruleTargets, interfaceRuleTargets{
			iface:   item.selection.iface.Name,
			targets: targetIPStrings,
		})
	}

	return &transparentPlan{
		interfaces:          interfaces,
		listenAddr:          listenAddr,
		listenPort:          listenPort,
		stateFile:           opts.StateFile,
		nftRules:            buildNFTRulesForInterfaces(ruleTargets, listenPort),
		oldIPForward:        oldIPForward,
		oldAllSendRedirects: oldAllSendRedirects,
	}, nil
}

func resolveExplicitTargetInterfaces(
	opts transparentOptions,
	selections []interfaceSelection,
	explicitGateway netip.Addr,
	reader *bufio.Reader,
	out io.Writer,
) ([]resolvedInterfacePlan, error) {
	resolved := make([]resolvedInterfacePlan, 0, len(selections))
	for _, selection := range selections {
		gatewayIP, err := resolveGatewayForSelection(opts, selection, true, explicitGateway, reader, out)
		if err != nil {
			return nil, err
		}
		var gatewayMAC net.HardwareAddr
		if !opts.NoARP {
			gatewayMAC, err = resolveNeighborMAC(selection.iface.Name, gatewayIP)
			if err != nil {
				return nil, fmt.Errorf("interface %s: resolve gateway MAC: %w", selection.iface.Name, err)
			}
			if err := validateGatewayMAC(selection.iface.HardwareAddr, gatewayMAC); err != nil {
				return nil, fmt.Errorf("interface %s: %w", selection.iface.Name, err)
			}
		}
		targets := make([]arpTarget, 0, len(selection.targets))
		for _, targetIP := range selection.targets {
			if err := validateTargetHost(targetIP, selection.ipv4.ip, selection.ipv4.prefix); err != nil {
				return nil, fmt.Errorf("interface %s: %w", selection.iface.Name, err)
			}
			if gatewayIP.IsValid() && targetIP == gatewayIP {
				return nil, fmt.Errorf("interface %s: target %s equals gateway address %s",
					selection.iface.Name, targetIP, gatewayIP)
			}
			var targetMAC net.HardwareAddr
			if !opts.NoARP {
				targetMAC, err = resolveNeighborMAC(selection.iface.Name, targetIP)
				if err != nil {
					return nil, fmt.Errorf("interface %s: resolve target %s MAC: %w", selection.iface.Name, targetIP, err)
				}
			}
			targets = append(targets, arpTarget{IP: targetIP, MAC: targetMAC})
		}
		if !opts.NoARP {
			if err := validateSpoofTargets(selection.iface.HardwareAddr, gatewayMAC, gatewayIP, targets); err != nil {
				return nil, fmt.Errorf("interface %s: %w", selection.iface.Name, err)
			}
		}
		resolved = append(resolved, resolvedInterfacePlan{
			selection:  selection,
			gatewayIP:  gatewayIP,
			gatewayMAC: gatewayMAC,
			targets:    targets,
		})
	}
	return resolved, nil
}

func scanAndResolveInterfaces(
	opts transparentOptions,
	selections []interfaceSelection,
	explicitGateway netip.Addr,
	reader *bufio.Reader,
	out io.Writer,
) ([]resolvedInterfacePlan, error) {
	type scannedSelection struct {
		selection interfaceSelection
		gatewayIP netip.Addr
	}
	scanned := make([]scannedSelection, 0, len(selections))
	var allDevices []scannedDevice
	for _, selection := range selections {
		gatewayIP, err := resolveGatewayForSelection(opts, selection, false, explicitGateway, reader, out)
		if err != nil {
			return nil, err
		}
		fmt.Fprintf(out, "正在扫描 %s 的 IPv4 子网 %s（读取邻居表并发送 UDP/9 探测）...\n",
			selection.iface.Name, selection.ipv4.prefix)
		devices, err := scanLANDevices(
			selection.iface.Name,
			selection.ipv4.prefix,
			selection.ipv4.ip,
			gatewayIP,
			selection.iface.HardwareAddr,
			nil,
		)
		if err != nil {
			return nil, fmt.Errorf("scan LAN on %s: %w", selection.iface.Name, err)
		}
		scanned = append(scanned, scannedSelection{
			selection: selection,
			gatewayIP: gatewayIP,
		})
		for _, device := range devices {
			allDevices = append(allDevices, scannedDevice{
				interfaceName: selection.iface.Name,
				target:        device,
			})
		}
	}
	if len(allDevices) == 0 {
		return nil, errors.New(
			"no LAN devices discovered on the selected interfaces; pass -phone-ip with one or more IPv4 addresses",
		)
	}
	selected, err := promptSelectScannedDevices(allDevices, reader, out)
	if err != nil {
		return nil, err
	}
	grouped := make(map[string][]arpTarget, len(scanned))
	for _, device := range selected {
		grouped[device.interfaceName] = append(grouped[device.interfaceName], device.target)
	}
	resolved := make([]resolvedInterfacePlan, 0, len(scanned))
	for _, item := range scanned {
		selectedTargets := grouped[item.selection.iface.Name]
		if len(selectedTargets) == 0 {
			fmt.Fprintf(out, "接口 %s 未选择任何目标设备，已跳过。\n", item.selection.iface.Name)
			continue
		}
		for _, target := range selectedTargets {
			if err := validateTargetHost(target.IP, item.selection.ipv4.ip, item.selection.ipv4.prefix); err != nil {
				return nil, fmt.Errorf("interface %s: %w", item.selection.iface.Name, err)
			}
			if target.IP == item.gatewayIP {
				return nil, fmt.Errorf("interface %s: target %s equals gateway address %s",
					item.selection.iface.Name, target.IP, item.gatewayIP)
			}
		}
		var targets []arpTarget
		var gatewayMAC net.HardwareAddr
		if opts.NoARP {
			targets = make([]arpTarget, 0, len(selectedTargets))
			for _, target := range selectedTargets {
				targets = append(targets, arpTarget{IP: target.IP})
			}
		} else {
			gatewayMAC, err = resolveNeighborMAC(item.selection.iface.Name, item.gatewayIP)
			if err != nil {
				return nil, fmt.Errorf("interface %s: resolve gateway MAC: %w", item.selection.iface.Name, err)
			}
			if err := validateGatewayMAC(item.selection.iface.HardwareAddr, gatewayMAC); err != nil {
				return nil, fmt.Errorf("interface %s: %w", item.selection.iface.Name, err)
			}
			targets = append([]arpTarget(nil), selectedTargets...)
			if err := validateSpoofTargets(item.selection.iface.HardwareAddr, gatewayMAC, item.gatewayIP, targets); err != nil {
				return nil, fmt.Errorf("interface %s: %w", item.selection.iface.Name, err)
			}
		}
		resolved = append(resolved, resolvedInterfacePlan{
			selection:  item.selection,
			gatewayIP:  item.gatewayIP,
			gatewayMAC: gatewayMAC,
			targets:    targets,
		})
	}
	return resolved, nil
}

func validateDistinctTargetInterfaces(resolved []resolvedInterfacePlan) error {
	seen := make(map[netip.Addr]string)
	for _, item := range resolved {
		for _, target := range item.targets {
			if previous, exists := seen[target.IP]; exists {
				return fmt.Errorf(
					"target %s was selected on multiple interfaces (%s, %s); keep only one interface attached to that subnet",
					target.IP, previous, item.selection.iface.Name,
				)
			}
			seen[target.IP] = item.selection.iface.Name
		}
	}
	return nil
}

func safeInterfaceName(name string) bool {
	if name == "" || name == "." || name == ".." || len(name) > 15 {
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

type interfaceIPv4Address struct {
	ip     netip.Addr
	prefix netip.Prefix
}

func interfaceIPv4Candidates(iface *net.Interface) ([]interfaceIPv4Address, error) {
	addrs, err := iface.Addrs()
	if err != nil {
		return nil, fmt.Errorf("list addresses on %s: %w", iface.Name, err)
	}
	seen := make(map[string]struct{}, len(addrs))
	candidates := make([]interfaceIPv4Address, 0, len(addrs))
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
		var octets [4]byte
		copy(octets[:], ip4)
		ip := netip.AddrFrom4(octets)
		prefix := netip.PrefixFrom(ip, ones).Masked()
		key := prefix.String() + "|" + ip.String()
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		candidates = append(candidates, interfaceIPv4Address{ip: ip, prefix: prefix})
	}
	return candidates, nil
}

func selectInterfaceIPv4(ifaceName string, candidates []interfaceIPv4Address, targets []netip.Addr) (interfaceIPv4Address, error) {
	if len(candidates) == 0 {
		return interfaceIPv4Address{}, fmt.Errorf("interface %s has no IPv4 address", ifaceName)
	}
	if len(targets) == 0 {
		if len(candidates) != 1 {
			return interfaceIPv4Address{}, fmt.Errorf(
				"interface %s has %d IPv4 addresses; pass -phone-ip to choose targets explicitly",
				ifaceName,
				len(candidates),
			)
		}
		return candidates[0], nil
	}
	var matches []interfaceIPv4Address
	for _, candidate := range candidates {
		containsAll := true
		for _, target := range targets {
			if !candidate.prefix.Contains(target) {
				containsAll = false
				break
			}
		}
		if containsAll {
			matches = append(matches, candidate)
		}
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	if len(matches) > 1 {
		return interfaceIPv4Address{}, fmt.Errorf("targets match multiple IPv4 subnets on %s", ifaceName)
	}
	for _, target := range targets {
		contained := false
		for _, candidate := range candidates {
			if candidate.prefix.Contains(target) {
				contained = true
				break
			}
		}
		if !contained {
			return interfaceIPv4Address{}, fmt.Errorf("target %s is not in any IPv4 subnet on %s", target, ifaceName)
		}
	}
	return interfaceIPv4Address{}, fmt.Errorf("targets are not all in the same IPv4 subnet on %s", ifaceName)
}

func validateTargetHost(target, local netip.Addr, prefix netip.Prefix) error {
	if !prefix.Contains(target) {
		return fmt.Errorf("target %s is outside interface subnet %s", target, prefix)
	}
	if target == local {
		return fmt.Errorf("target %s matches the Linux interface address", target)
	}
	if prefix.Bits() >= 32 {
		return fmt.Errorf("interface subnet %s has no room for another host", prefix)
	}
	if prefix.Bits() < 31 {
		if target == prefix.Addr() || target == broadcastAddr(prefix) {
			return fmt.Errorf("target %s is the network or broadcast address of %s", target, prefix)
		}
	}
	return nil
}

func validateGatewayIP(gatewayIP, localIP netip.Addr, prefix netip.Prefix, targets []netip.Addr) error {
	if gatewayIP == localIP {
		return fmt.Errorf("gateway %s equals local interface address %s", gatewayIP, localIP)
	}
	if !prefix.Contains(gatewayIP) {
		return fmt.Errorf("gateway %s is outside interface subnet %s", gatewayIP, prefix)
	}
	if prefix.Bits() < 31 && (gatewayIP == prefix.Addr() || gatewayIP == broadcastAddr(prefix)) {
		return fmt.Errorf("gateway %s is the network or broadcast address of %s", gatewayIP, prefix)
	}
	for _, target := range targets {
		if gatewayIP == target {
			return fmt.Errorf("gateway %s equals target address %s", gatewayIP, target)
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
	return parseListenAddrForInterfaces(raw, []netip.Addr{ifaceIP})
}

func parseListenAddrForInterfaces(raw string, ifaceIPs []netip.Addr) (string, int, error) {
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
		if len(ifaceIPs) > 1 {
			return "", 0, fmt.Errorf("-addr host %s cannot be used with multiple interfaces; use 0.0.0.0", ip)
		}
		if len(ifaceIPs) == 0 {
			return "", 0, errors.New("no interface addresses available for -addr validation")
		}
		if ip != ifaceIPs[0] {
			return "", 0, fmt.Errorf("-addr host %s must be 0.0.0.0 or interface address %s", ip, ifaceIPs[0])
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
	var firewallInput, firewallForward []firewallRule
	for _, ifacePlan := range plan.interfaces {
		firewallInput = append(firewallInput, ifacePlan.firewallInput...)
		firewallForward = append(firewallForward, ifacePlan.firewallForward...)
	}
	if err := applyFirewallRules(firewallInput, firewallForward); err != nil {
		return fmt.Errorf("install scoped firewall accepts: %w", err)
	}
	if err := applySysctls(plan); err != nil {
		return fmt.Errorf("apply sysctls: %w", err)
	}
	var spoofers []*arpSpoofer
	if !opts.NoARP {
		for _, ifacePlan := range plan.interfaces {
			spoofer, err := startARPSpoofer(ifacePlan.ifaceIndex, ifacePlan.ifaceMAC, ifacePlan.gatewayIP, ifacePlan.targets)
			if err != nil {
				for _, started := range spoofers {
					started.Stop()
				}
				return fmt.Errorf("start ARP spoofer on %s: %w", ifacePlan.ifaceName, err)
			}
			spoofers = append(spoofers, spoofer)
		}
	}

	acceptDone := make(chan struct{})
	go func() {
		defer close(acceptDone)
		acceptTransparent(listener, server)
	}()

	rw := server.Rewriter.Get()
	logf("transparent listener on %s (redirect tcp/443 -> %d) across %d interface(s)",
		plan.listenAddr, plan.listenPort, len(plan.interfaces))
	for _, ifacePlan := range plan.interfaces {
		gatewayText := "-"
		if ifacePlan.gatewayIP.IsValid() {
			gatewayText = ifacePlan.gatewayIP.String()
		}
		logf("interface=%s targets=%s gateway=%s arp=%t",
			ifacePlan.ifaceName, targetIPList(ifacePlan.targets), gatewayText, !opts.NoARP)
	}
	logf("rewriter: %s", rw.Summary())
	logf("intercept targets: %s (all other TLS traffic is raw-tunneled)", strings.Join(server.TargetOrder, ", "))
	for _, assetURL := range rw.AssetURLs() {
		logf("local asset: %s", assetURL)
	}
	logf("network state armed; Ctrl+C restores ARP, firewall, nft, and sysctl")

	sig := <-sigCh
	logf("received %s; restoring network state", sig)
	for _, spoofer := range spoofers {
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

func targetIPList(targets []arpTarget) string {
	ips := make([]string, 0, len(targets))
	for _, target := range targets {
		ips = append(ips, target.IP.String())
	}
	return strings.Join(ips, ",")
}

func printDryRun(plan *transparentPlan, opts transparentOptions, server *iosproxy.Server) {
	fmt.Println("dry-run: no system state will be changed")
	fmt.Printf("  interfaces (%d):\n", len(plan.interfaces))
	for _, ifacePlan := range plan.interfaces {
		fmt.Printf("    - %s (index %d, MAC %s, IPv4 %s, subnet %s)\n",
			ifacePlan.ifaceName, ifacePlan.ifaceIndex, ifacePlan.ifaceMAC, ifacePlan.ifaceIP, ifacePlan.ifacePrefix)
		fmt.Printf("      targets (%d):\n", len(ifacePlan.targets))
		for _, target := range ifacePlan.targets {
			if len(target.MAC) > 0 {
				fmt.Printf("        - %s (MAC %s)\n", target.IP, target.MAC)
			} else {
				fmt.Printf("        - %s\n", target.IP)
			}
		}
		if ifacePlan.gatewayIP.IsValid() {
			fmt.Printf("      gateway: %s", ifacePlan.gatewayIP)
			if len(ifacePlan.gatewayMAC) > 0 {
				fmt.Printf(" (MAC %s)", ifacePlan.gatewayMAC)
			}
			fmt.Println()
		}
		fmt.Printf("      sysctl: net.ipv4.conf.%s.send_redirects %s -> 0\n",
			ifacePlan.ifaceName, ifacePlan.oldIfaceSendRedirects)
		for _, rule := range ifacePlan.firewallInput {
			fmt.Printf("      firewall: iptables %s\n", strings.Join(rule.insertArgs(), " "))
		}
		for _, rule := range ifacePlan.firewallForward {
			fmt.Printf("      firewall: iptables %s\n", strings.Join(rule.insertArgs(), " "))
		}
		if opts.NoARP {
			fmt.Println("      ARP spoofing: disabled (-no-arp)")
		} else {
			fmt.Printf("      ARP spoofing: unicast reply every %s to %d target(s), telling each that gateway %s is at %s; restore frames on exit\n",
				arpSpoofInterval, len(ifacePlan.targets), ifacePlan.gatewayIP, ifacePlan.ifaceMAC)
		}
	}
	fmt.Printf("  listener: %s (port %d, tcp/443 redirect target)\n", plan.listenAddr, plan.listenPort)
	fmt.Printf("  sysctl: net.ipv4.ip_forward %s -> 1\n", plan.oldIPForward)
	fmt.Printf("  sysctl: net.ipv4.conf.all.send_redirects %s -> 0\n", plan.oldAllSendRedirects)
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
