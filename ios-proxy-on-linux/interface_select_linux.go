//go:build linux

package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"sort"
	"strings"
	"unicode"
)

type interfaceCandidate struct {
	iface          net.Interface
	ipv4s          []interfaceIPv4Address
	defaultGateway netip.Addr
}

type selectableInterface struct {
	iface          net.Interface
	ipv4s          []interfaceIPv4Address
	defaultGateway netip.Addr
}

type interfaceSelection struct {
	iface   net.Interface
	ipv4    interfaceIPv4Address
	targets []netip.Addr
}

func parseInterfaceList(raw string) ([]string, error) {
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || unicode.IsSpace(r)
	})
	if len(parts) == 0 {
		return nil, errors.New("empty interface list")
	}
	seen := make(map[string]struct{}, len(parts))
	names := make([]string, 0, len(parts))
	for _, part := range parts {
		if !safeInterfaceName(part) {
			return nil, fmt.Errorf("invalid interface name %q", part)
		}
		if _, ok := seen[part]; ok {
			continue
		}
		seen[part] = struct{}{}
		names = append(names, part)
	}
	return names, nil
}

func formatIPv4List(addrs []netip.Addr) string {
	parts := make([]string, len(addrs))
	for i, addr := range addrs {
		parts[i] = addr.String()
	}
	return strings.Join(parts, ",")
}

func canAutoScanPrefix(prefix netip.Prefix) bool {
	if !prefix.IsValid() || !prefix.Addr().Is4() {
		return false
	}
	bits := prefix.Bits()
	return bits >= maxAutoScanPrefixBits && bits <= 30
}

func validateInterfaceForProxy(name string) (net.Interface, error) {
	if !safeInterfaceName(name) {
		return net.Interface{}, fmt.Errorf("invalid interface name %q", name)
	}
	iface, err := net.InterfaceByName(name)
	if err != nil {
		return net.Interface{}, fmt.Errorf("lookup interface %q: %w", name, err)
	}
	if iface.Flags&net.FlagUp == 0 {
		return net.Interface{}, fmt.Errorf("interface %s is not up", iface.Name)
	}
	if iface.Flags&net.FlagLoopback != 0 {
		return net.Interface{}, fmt.Errorf("interface %s is loopback; use the LAN interface", iface.Name)
	}
	if len(iface.HardwareAddr) != 6 {
		return net.Interface{}, fmt.Errorf("interface %s has no 6-byte Ethernet address", iface.Name)
	}
	return *iface, nil
}

func listInterfaceCandidates() ([]interfaceCandidate, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, fmt.Errorf("list network interfaces: %w", err)
	}
	candidates := make([]interfaceCandidate, 0, len(ifaces))
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		if len(iface.HardwareAddr) != 6 || !safeInterfaceName(iface.Name) {
			continue
		}
		ipv4s, err := interfaceIPv4Candidates(&iface)
		if err != nil || len(ipv4s) == 0 {
			continue
		}
		gateway, _ := defaultGatewayForInterface(iface.Name)
		candidates = append(candidates, interfaceCandidate{
			iface:          iface,
			ipv4s:          ipv4s,
			defaultGateway: gateway,
		})
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].iface.Index != candidates[j].iface.Index {
			return candidates[i].iface.Index < candidates[j].iface.Index
		}
		return candidates[i].iface.Name < candidates[j].iface.Name
	})
	return candidates, nil
}

func scanInterfaceChoices(candidates []interfaceCandidate, explicitGateway netip.Addr) []selectableInterface {
	choices := make([]selectableInterface, 0, len(candidates))
	for _, candidate := range candidates {
		if len(candidate.ipv4s) != 1 {
			continue
		}
		ipv4 := candidate.ipv4s[0]
		if !canAutoScanPrefix(ipv4.prefix) {
			continue
		}
		if explicitGateway.IsValid() {
			if err := validateGatewayIP(explicitGateway, ipv4.ip, ipv4.prefix, nil); err != nil {
				continue
			}
		}
		choices = append(choices, selectableInterface{
			iface:          candidate.iface,
			ipv4s:          []interfaceIPv4Address{ipv4},
			defaultGateway: candidate.defaultGateway,
		})
	}
	return choices
}

func targetInterfaceChoices(candidates []interfaceCandidate, targets []netip.Addr, explicitGateway netip.Addr) []selectableInterface {
	choices := make([]selectableInterface, 0, len(candidates))
	for _, candidate := range candidates {
		var relevant []interfaceIPv4Address
		seen := make(map[string]struct{}, len(candidate.ipv4s))
		for _, ipv4 := range candidate.ipv4s {
			matchesTarget := false
			for _, target := range targets {
				if ipv4.prefix.Contains(target) {
					matchesTarget = true
					break
				}
			}
			if !matchesTarget {
				continue
			}
			if explicitGateway.IsValid() {
				if err := validateGatewayIP(explicitGateway, ipv4.ip, ipv4.prefix, nil); err != nil {
					continue
				}
			}
			key := ipv4.ip.String() + "/" + fmt.Sprint(ipv4.prefix.Bits())
			if _, exists := seen[key]; exists {
				continue
			}
			seen[key] = struct{}{}
			relevant = append(relevant, ipv4)
		}
		if len(relevant) == 0 {
			continue
		}
		choices = append(choices, selectableInterface{
			iface:          candidate.iface,
			ipv4s:          relevant,
			defaultGateway: candidate.defaultGateway,
		})
	}
	return choices
}

func promptSelectInterfaces(choices []selectableInterface, reader *bufio.Reader, out io.Writer) ([]selectableInterface, error) {
	if len(choices) == 0 {
		return nil, errors.New("no selectable network interfaces")
	}
	fmt.Fprintln(out, "请选择用于透明代理的网络接口（可多选）：")
	for i, choice := range choices {
		subnets := make([]string, 0, len(choice.ipv4s))
		for _, ipv4 := range choice.ipv4s {
			subnets = append(subnets, fmt.Sprintf("%s/%d", ipv4.ip, ipv4.prefix.Bits()))
		}
		gatewayText := "未检测到（选择后输入）"
		if choice.defaultGateway.IsValid() {
			gatewayText = choice.defaultGateway.String()
		}
		fmt.Fprintf(out, "  %d) %s  IPv4 %s  网关 %s  MAC %s\n",
			i+1, choice.iface.Name, strings.Join(subnets, ", "), gatewayText, choice.iface.HardwareAddr)
	}
	fmt.Fprintln(out, "未指定 --iface 时必须显式选择；不会自动全选。")
	indices, err := promptSelectIndices(
		len(choices),
		reader,
		out,
		"请输入网卡编号（可多选，如 1,3 或 1-3；留空或输入 q 取消）：",
		errors.New("no network interfaces selected"),
	)
	if err != nil {
		return nil, err
	}
	selected := make([]selectableInterface, 0, len(indices))
	for _, index := range indices {
		selected = append(selected, choices[index-1])
	}
	sort.Slice(selected, func(i, j int) bool {
		if selected[i].iface.Index != selected[j].iface.Index {
			return selected[i].iface.Index < selected[j].iface.Index
		}
		return selected[i].iface.Name < selected[j].iface.Name
	})
	return selected, nil
}

func promptGatewayIP(ifaceName string, ipv4 interfaceIPv4Address, targets []netip.Addr, reader *bufio.Reader, out io.Writer) (netip.Addr, error) {
	for {
		fmt.Fprintf(out, "接口 %s 未检测到可用的默认网关，请输入网关 IPv4（留空或输入 q 取消）：", ifaceName)
		line, err := reader.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return netip.Addr{}, err
		}
		atEOF := errors.Is(err, io.EOF)
		line = strings.TrimSpace(line)
		if line == "" || strings.EqualFold(line, "q") || strings.EqualFold(line, "quit") {
			return netip.Addr{}, fmt.Errorf("no gateway entered for interface %s", ifaceName)
		}
		gateway, parseErr := parseIPv4Strict(line)
		if parseErr == nil {
			parseErr = validateGatewayIP(gateway, ipv4.ip, ipv4.prefix, targets)
		}
		if parseErr != nil {
			fmt.Fprintf(out, "网关无效：%v\n", parseErr)
			if atEOF {
				return netip.Addr{}, parseErr
			}
			continue
		}
		return gateway, nil
	}
}

func resolveGatewayForSelection(
	opts transparentOptions,
	selection interfaceSelection,
	explicitTargets bool,
	explicitGateway netip.Addr,
	reader *bufio.Reader,
	out io.Writer,
) (netip.Addr, error) {
	if explicitGateway.IsValid() {
		if err := validateGatewayIP(explicitGateway, selection.ipv4.ip, selection.ipv4.prefix, selection.targets); err != nil {
			return netip.Addr{}, fmt.Errorf("interface %s: %w", selection.iface.Name, err)
		}
		return explicitGateway, nil
	}
	if opts.NoARP && explicitTargets {
		return netip.Addr{}, nil
	}
	gateway, err := defaultGatewayForInterface(selection.iface.Name)
	if err == nil {
		if validateErr := validateGatewayIP(gateway, selection.ipv4.ip, selection.ipv4.prefix, selection.targets); validateErr == nil {
			return gateway, nil
		} else {
			fmt.Fprintf(out, "警告: 接口 %s 的默认网关不可用：%v\n", selection.iface.Name, validateErr)
		}
	}
	return promptGatewayIP(selection.iface.Name, selection.ipv4, selection.targets, reader, out)
}

func assignInterfaceTargets(choices []selectableInterface, requestedTargets []netip.Addr) ([]interfaceSelection, error) {
	if len(requestedTargets) == 0 {
		selections := make([]interfaceSelection, 0, len(choices))
		for _, choice := range choices {
			ipv4, err := selectInterfaceIPv4(choice.iface.Name, choice.ipv4s, nil)
			if err != nil {
				return nil, err
			}
			selections = append(selections, interfaceSelection{iface: choice.iface, ipv4: ipv4})
		}
		return selections, nil
	}
	type targetMatch struct {
		choiceIndex int
	}
	assigned := make([][]netip.Addr, len(choices))
	for _, target := range requestedTargets {
		var matches []targetMatch
		for choiceIndex, choice := range choices {
			for _, ipv4 := range choice.ipv4s {
				if ipv4.prefix.Contains(target) {
					matches = append(matches, targetMatch{choiceIndex: choiceIndex})
				}
			}
		}
		if len(matches) == 0 {
			return nil, fmt.Errorf("target %s is not in any IPv4 subnet on the selected interfaces", target)
		}
		if len(matches) > 1 {
			return nil, fmt.Errorf(
				"target %s matches multiple IPv4 subnets on the selected interfaces; keep only the interface attached to that subnet",
				target,
			)
		}
		assigned[matches[0].choiceIndex] = append(assigned[matches[0].choiceIndex], target)
	}
	selections := make([]interfaceSelection, 0, len(choices))
	for i, choice := range choices {
		if len(assigned[i]) == 0 {
			return nil, fmt.Errorf("selected interface %s has no target in its IPv4 subnets", choice.iface.Name)
		}
		ipv4, err := selectInterfaceIPv4(choice.iface.Name, choice.ipv4s, assigned[i])
		if err != nil {
			return nil, err
		}
		for _, target := range assigned[i] {
			if err := validateTargetHost(target, ipv4.ip, ipv4.prefix); err != nil {
				return nil, fmt.Errorf("interface %s: %w", choice.iface.Name, err)
			}
		}
		selections = append(selections, interfaceSelection{
			iface:   choice.iface,
			ipv4:    ipv4,
			targets: assigned[i],
		})
	}
	return selections, nil
}

func sortInterfaceSelections(selections []interfaceSelection) {
	sort.Slice(selections, func(i, j int) bool {
		if selections[i].iface.Index != selections[j].iface.Index {
			return selections[i].iface.Index < selections[j].iface.Index
		}
		return selections[i].iface.Name < selections[j].iface.Name
	})
}

func finalizeInterfaceSelections(selections []interfaceSelection, explicitGateway netip.Addr) ([]interfaceSelection, error) {
	if len(selections) == 0 {
		return nil, errors.New("no network interfaces selected")
	}
	if explicitGateway.IsValid() && len(selections) > 1 {
		return nil, errors.New(
			"-gateway can only be used with a single selected interface; omit it to infer a gateway per interface",
		)
	}
	sortInterfaceSelections(selections)
	return selections, nil
}

func resolveInterfaceSelections(
	opts transparentOptions,
	requestedTargets []netip.Addr,
	explicitGateway netip.Addr,
	reader *bufio.Reader,
	out io.Writer,
) ([]interfaceSelection, error) {
	explicitTargets := len(requestedTargets) > 0
	if opts.Interfaces != "" {
		names, err := parseInterfaceList(opts.Interfaces)
		if err != nil {
			return nil, err
		}
		choices := make([]selectableInterface, 0, len(names))
		for _, name := range names {
			iface, err := validateInterfaceForProxy(name)
			if err != nil {
				return nil, err
			}
			ipv4s, err := interfaceIPv4Candidates(&iface)
			if err != nil {
				return nil, err
			}
			if len(ipv4s) == 0 {
				return nil, fmt.Errorf("interface %s has no IPv4 address", iface.Name)
			}
			gateway, _ := defaultGatewayForInterface(iface.Name)
			choices = append(choices, selectableInterface{
				iface:          iface,
				ipv4s:          ipv4s,
				defaultGateway: gateway,
			})
		}
		selections, err := assignInterfaceTargets(choices, requestedTargets)
		if err != nil {
			return nil, err
		}
		return finalizeInterfaceSelections(selections, explicitGateway)
	}

	candidates, err := listInterfaceCandidates()
	if err != nil {
		return nil, err
	}
	var choices []selectableInterface
	if explicitTargets {
		choices = targetInterfaceChoices(candidates, requestedTargets, explicitGateway)
	} else {
		choices = scanInterfaceChoices(candidates, explicitGateway)
	}
	if len(choices) == 0 {
		if explicitTargets {
			return nil, fmt.Errorf(
				"no active Ethernet interface subnet contains the requested targets %s; pass --iface or check `ip -4 addr`",
				formatIPv4List(requestedTargets),
			)
		}
		return nil, errors.New(
			"no scannable Ethernet interface found (need an up, non-loopback interface with one IPv4 /23-/30 subnet); pass --iface and --phone-ip explicitly",
		)
	}
	selected, err := promptSelectInterfaces(choices, reader, out)
	if err != nil {
		return nil, err
	}
	selections, err := assignInterfaceTargets(selected, requestedTargets)
	if err != nil {
		return nil, err
	}
	return finalizeInterfaceSelections(selections, explicitGateway)
}
