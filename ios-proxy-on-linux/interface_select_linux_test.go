//go:build linux

package main

import (
	"bufio"
	"bytes"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func bufioReaderForTest(input string) *bufio.Reader {
	return bufio.NewReader(strings.NewReader(input))
}

func TestParseInterfaceList(t *testing.T) {
	got, err := parseInterfaceList("eth0, wlan0  eth0\teth0.100")
	if err != nil {
		t.Fatalf("parseInterfaceList: %v", err)
	}
	want := []string{"eth0", "wlan0", "eth0.100"}
	if len(got) != len(want) {
		t.Fatalf("interfaces = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("interfaces[%d] = %q, want %q", i, got[i], want[i])
		}
	}
	for _, raw := range []string{
		"",
		" , ",
		"eth0,bad!iface",
		"eth0;rm",
		"averyveryverylongname",
		"eth0/1",
		".",
		"..",
	} {
		if _, err := parseInterfaceList(raw); err == nil {
			t.Fatalf("parseInterfaceList(%q) should fail", raw)
		}
	}
}

func TestCanAutoScanPrefix(t *testing.T) {
	for _, raw := range []string{"198.51.100.0/23", "198.51.100.0/24", "198.51.100.0/30"} {
		if !canAutoScanPrefix(netip.MustParsePrefix(raw)) {
			t.Fatalf("%s should be auto-scannable", raw)
		}
	}
	for _, raw := range []string{
		"198.51.100.0/22",
		"198.51.100.0/31",
		"198.51.100.10/32",
		"2001:db8::/64",
	} {
		if canAutoScanPrefix(netip.MustParsePrefix(raw)) {
			t.Fatalf("%s should not be auto-scannable", raw)
		}
	}
	if canAutoScanPrefix(netip.Prefix{}) {
		t.Fatal("invalid prefix should not be auto-scannable")
	}
}

func TestScanInterfaceChoices(t *testing.T) {
	makeCandidate := func(name string, index int, prefixes ...string) interfaceCandidate {
		ipv4s := make([]interfaceIPv4Address, 0, len(prefixes))
		for _, raw := range prefixes {
			prefix := netip.MustParsePrefix(raw)
			ipv4s = append(ipv4s, interfaceIPv4Address{
				ip:     netip.MustParseAddr(strings.Split(raw, "/")[0]),
				prefix: prefix,
			})
		}
		return interfaceCandidate{
			iface: net.Interface{
				Name:         name,
				Index:        index,
				HardwareAddr: net.HardwareAddr{0x02, 0, 0, 0, 0, byte(index)},
			},
			ipv4s:          ipv4s,
			defaultGateway: netip.MustParseAddr("198.51.100.1"),
		}
	}
	candidates := []interfaceCandidate{
		makeCandidate("eth0", 2, "198.51.100.10/24"),
		makeCandidate("wlan0", 3, "203.0.113.10/23"),
		makeCandidate("multi", 4, "192.0.2.10/24", "203.0.113.10/24"),
		makeCandidate("large", 5, "198.51.100.10/22"),
		makeCandidate("host", 6, "192.0.2.10/32"),
	}
	choices := scanInterfaceChoices(candidates, netip.Addr{})
	if len(choices) != 2 || choices[0].iface.Name != "eth0" || choices[1].iface.Name != "wlan0" {
		t.Fatalf("choices = %+v", choices)
	}
	if choices[0].defaultGateway.String() != "198.51.100.1" {
		t.Fatalf("default gateway not preserved: %+v", choices[0])
	}
	filtered := scanInterfaceChoices(candidates, netip.MustParseAddr("198.51.100.1"))
	if len(filtered) != 1 || filtered[0].iface.Name != "eth0" {
		t.Fatalf("explicit gateway filter = %+v", filtered)
	}
	if none := scanInterfaceChoices(candidates, netip.MustParseAddr("192.0.2.1")); len(none) != 0 {
		t.Fatalf("explicit gateway should exclude ineligible candidates: %+v", none)
	}
}

func TestTargetInterfaceChoicesDeduplicatesCandidate(t *testing.T) {
	candidate := interfaceCandidate{
		iface: net.Interface{
			Name:         "eth0",
			Index:        2,
			HardwareAddr: net.HardwareAddr{0x02, 0, 0, 0, 0, 2},
		},
		ipv4s: []interfaceIPv4Address{
			{
				ip:     netip.MustParseAddr("198.51.100.10"),
				prefix: netip.MustParsePrefix("198.51.100.0/24"),
			},
			{
				ip:     netip.MustParseAddr("198.51.100.10"),
				prefix: netip.MustParsePrefix("198.51.100.0/23"),
			},
		},
	}
	unrelated := interfaceCandidate{
		iface: net.Interface{
			Name:         "wlan0",
			Index:        3,
			HardwareAddr: net.HardwareAddr{0x02, 0, 0, 0, 0, 3},
		},
		ipv4s: []interfaceIPv4Address{
			{
				ip:     netip.MustParseAddr("203.0.113.10"),
				prefix: netip.MustParsePrefix("203.0.113.0/24"),
			},
		},
	}
	targets := []netip.Addr{netip.MustParseAddr("198.51.100.23")}
	choices := targetInterfaceChoices([]interfaceCandidate{candidate, unrelated}, targets, netip.Addr{})
	if len(choices) != 1 || choices[0].iface.Name != "eth0" {
		t.Fatalf("choices = %+v", choices)
	}
	if len(choices[0].ipv4s) != 2 {
		t.Fatalf("relevant IPv4s = %+v, want deduplicated two prefixes", choices[0].ipv4s)
	}
	filtered := targetInterfaceChoices([]interfaceCandidate{candidate}, targets, netip.MustParseAddr("198.51.100.1"))
	if len(filtered) != 1 || len(filtered[0].ipv4s) != 2 {
		t.Fatalf("gateway-valid targets = %+v", filtered)
	}
	if excluded := targetInterfaceChoices([]interfaceCandidate{candidate}, targets, netip.MustParseAddr("203.0.113.1")); len(excluded) != 0 {
		t.Fatalf("candidate without gateway in subnet should be excluded: %+v", excluded)
	}
}

func makeSelectableInterface(name string, index int, ip string, bits int, gateway string) selectableInterface {
	prefix := netip.PrefixFrom(netip.MustParseAddr(ip), bits).Masked()
	gw := netip.Addr{}
	if gateway != "" {
		gw = netip.MustParseAddr(gateway)
	}
	return selectableInterface{
		iface: net.Interface{
			Name:         name,
			Index:        index,
			HardwareAddr: net.HardwareAddr{0x02, 0, 0, 0, 0, byte(index)},
		},
		ipv4s: []interfaceIPv4Address{
			{ip: netip.MustParseAddr(ip), prefix: prefix},
		},
		defaultGateway: gw,
	}
}

func TestPromptSelectInterfaces(t *testing.T) {
	choices := []selectableInterface{
		makeSelectableInterface("eth0", 2, "198.51.100.10", 24, "198.51.100.1"),
		makeSelectableInterface("wlan0", 3, "203.0.113.10", 24, ""),
	}
	var out bytes.Buffer
	got, err := promptSelectInterfaces(choices, bufioReaderForTest("2,1\n"), &out)
	if err != nil {
		t.Fatalf("multi-select: %v", err)
	}
	if len(got) != 2 || got[0].iface.Name != "eth0" || got[1].iface.Name != "wlan0" {
		t.Fatalf("selected = %+v", got)
	}
	text := out.String()
	for _, wanted := range []string{"可多选", "不会自动全选", "eth0", "wlan0", "198.51.100.10/24", "未检测到"} {
		if !strings.Contains(text, wanted) {
			t.Fatalf("prompt output missing %q\n%s", wanted, text)
		}
	}

	out.Reset()
	got, err = promptSelectInterfaces(choices, bufioReaderForTest("9\nq\n"), &out)
	if err == nil || got != nil {
		t.Fatalf("invalid selection then cancel = %+v, %v", got, err)
	}
	if !strings.Contains(out.String(), "选择无效") {
		t.Fatalf("invalid selection should re-prompt:\n%s", out.String())
	}

	got, err = promptSelectInterfaces(choices, bufioReaderForTest("1-2"), &bytes.Buffer{})
	if err != nil || len(got) != 2 {
		t.Fatalf("range selection at EOF = %+v, %v", got, err)
	}
	for _, input := range []string{"q\n", "quit\n", "", "\n"} {
		if _, err := promptSelectInterfaces(choices, bufioReaderForTest(input), &bytes.Buffer{}); err == nil {
			t.Fatalf("input %q should cancel interface selection", input)
		}
	}
	if _, err := promptSelectInterfaces(nil, bufioReaderForTest("1\n"), &bytes.Buffer{}); err == nil {
		t.Fatal("empty interface list should fail")
	}
}

func TestPromptGatewayIP(t *testing.T) {
	iface := makeSelectableInterface("eth0", 2, "198.51.100.10", 24, "")
	ipv4 := iface.ipv4s[0]
	targets := []netip.Addr{netip.MustParseAddr("198.51.100.23")}

	var out bytes.Buffer
	got, err := promptGatewayIP("eth0", ipv4, targets, bufioReaderForTest("bad\n198.51.100.23\n198.51.100.1\n"), &out)
	if err != nil {
		t.Fatalf("promptGatewayIP: %v", err)
	}
	if got.String() != "198.51.100.1" {
		t.Fatalf("gateway = %s", got)
	}
	if strings.Count(out.String(), "网关无效") != 2 {
		t.Fatalf("gateway retry output = %s", out.String())
	}
	if _, err := promptGatewayIP("eth0", ipv4, targets, bufioReaderForTest("q\n"), &bytes.Buffer{}); err == nil {
		t.Fatal("q should cancel gateway prompt")
	}
	if _, err := promptGatewayIP("eth0", ipv4, targets, bufioReaderForTest(""), &bytes.Buffer{}); err == nil {
		t.Fatal("empty input should cancel gateway prompt")
	}
	if _, err := promptGatewayIP("eth0", ipv4, targets, bufioReaderForTest("bad"), &bytes.Buffer{}); err == nil {
		t.Fatal("invalid gateway at EOF should fail")
	}
}

func TestResolveGatewayForSelection(t *testing.T) {
	selection := interfaceSelection{
		iface: net.Interface{
			Name:         "eth9",
			Index:        2,
			HardwareAddr: net.HardwareAddr{0x02, 0, 0, 0, 0, 2},
		},
		ipv4: interfaceIPv4Address{
			ip:     netip.MustParseAddr("198.51.100.10"),
			prefix: netip.MustParsePrefix("198.51.100.0/24"),
		},
		targets: []netip.Addr{netip.MustParseAddr("198.51.100.23")},
	}

	got, err := resolveGatewayForSelection(
		transparentOptions{}, selection, true, netip.MustParseAddr("198.51.100.1"),
		bufioReaderForTest(""), &bytes.Buffer{},
	)
	if err != nil || got.String() != "198.51.100.1" {
		t.Fatalf("explicit gateway = %s, %v", got, err)
	}
	if _, err := resolveGatewayForSelection(
		transparentOptions{}, selection, true, netip.MustParseAddr("198.51.100.23"),
		bufioReaderForTest(""), &bytes.Buffer{},
	); err == nil {
		t.Fatal("gateway equal to target should fail")
	}
	noARP, err := resolveGatewayForSelection(
		transparentOptions{NoARP: true}, selection, true, netip.Addr{},
		bufioReaderForTest(""), &bytes.Buffer{},
	)
	if err != nil || noARP.IsValid() {
		t.Fatalf("no-arp explicit targets without gateway = %s, %v", noARP, err)
	}

	oldRoot := procNetRoot
	procNetRoot = t.TempDir()
	defer func() { procNetRoot = oldRoot }()
	const routes = "Iface\tDestination\tGateway\tFlags\neth9\t00000000\t016433c6\t0003\n"
	if err := os.WriteFile(filepath.Join(procNetRoot, "route"), []byte(routes), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err = resolveGatewayForSelection(
		transparentOptions{}, selection, false, netip.Addr{},
		bufioReaderForTest(""), &bytes.Buffer{},
	)
	if err != nil || got.String() != "198.51.100.1" {
		t.Fatalf("inferred gateway = %s, %v", got, err)
	}

	if err := os.WriteFile(filepath.Join(procNetRoot, "route"), []byte("Iface\tDestination\tGateway\tFlags\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	got, err = resolveGatewayForSelection(
		transparentOptions{}, selection, false, netip.Addr{},
		bufioReaderForTest("198.51.100.2\n"), &out,
	)
	if err != nil || got.String() != "198.51.100.2" {
		t.Fatalf("prompted gateway = %s, %v", got, err)
	}
	if !strings.Contains(out.String(), "未检测到可用的默认网关") {
		t.Fatalf("gateway prompt output = %s", out.String())
	}
}

func TestAssignInterfaceTargets(t *testing.T) {
	eth := makeSelectableInterface("eth0", 2, "198.51.100.10", 24, "198.51.100.1")
	wlan := makeSelectableInterface("wlan0", 3, "203.0.113.10", 24, "203.0.113.1")
	choices := []selectableInterface{eth, wlan}

	noTargets, err := assignInterfaceTargets(choices, nil)
	if err != nil || len(noTargets) != 2 || len(noTargets[0].targets) != 0 {
		t.Fatalf("no explicit targets = %+v, %v", noTargets, err)
	}

	assigned, err := assignInterfaceTargets(choices, []netip.Addr{
		netip.MustParseAddr("203.0.113.24"),
		netip.MustParseAddr("198.51.100.23"),
	})
	if err != nil {
		t.Fatalf("assignInterfaceTargets: %v", err)
	}
	if len(assigned) != 2 || assigned[0].iface.Name != "eth0" || assigned[1].iface.Name != "wlan0" {
		t.Fatalf("assigned = %+v", assigned)
	}
	if len(assigned[0].targets) != 1 || assigned[0].targets[0].String() != "198.51.100.23" ||
		len(assigned[1].targets) != 1 || assigned[1].targets[0].String() != "203.0.113.24" {
		t.Fatalf("assigned targets = %+v / %+v", assigned[0].targets, assigned[1].targets)
	}

	if _, err := assignInterfaceTargets(choices, []netip.Addr{netip.MustParseAddr("192.0.2.5")}); err == nil {
		t.Fatal("target outside all subnets should fail")
	}
	if _, err := assignInterfaceTargets(choices, []netip.Addr{netip.MustParseAddr("198.51.100.23")}); err == nil {
		t.Fatal("selected interface without a target should fail")
	}
	if _, err := assignInterfaceTargets(choices, []netip.Addr{netip.MustParseAddr("198.51.100.10")}); err == nil {
		t.Fatal("target equal to local interface address should fail")
	}

	overlapping := []selectableInterface{
		makeSelectableInterface("eth0", 2, "198.51.100.10", 24, "198.51.100.1"),
		makeSelectableInterface("eth1", 3, "198.51.100.11", 24, "198.51.100.1"),
	}
	if _, err := assignInterfaceTargets(overlapping, []netip.Addr{netip.MustParseAddr("198.51.100.23")}); err == nil {
		t.Fatal("target matching multiple interfaces should fail")
	}

	multiIPv4 := selectableInterface{
		iface: eth.iface,
		ipv4s: []interfaceIPv4Address{
			{ip: netip.MustParseAddr("198.51.100.10"), prefix: netip.MustParsePrefix("198.51.100.0/24")},
			{ip: netip.MustParseAddr("203.0.113.10"), prefix: netip.MustParsePrefix("203.0.113.0/24")},
		},
	}
	if _, err := assignInterfaceTargets([]selectableInterface{multiIPv4}, nil); err == nil {
		t.Fatal("multi-IPv4 interface without explicit targets should fail")
	}
}

func TestFinalizeInterfaceSelections(t *testing.T) {
	eth := interfaceSelection{iface: net.Interface{Name: "eth0", Index: 3}}
	wlan := interfaceSelection{iface: net.Interface{Name: "wlan0", Index: 2}}
	if _, err := finalizeInterfaceSelections([]interfaceSelection{eth, wlan}, netip.MustParseAddr("198.51.100.1")); err == nil {
		t.Fatal("explicit gateway with multiple interfaces should fail")
	}
	sorted, err := finalizeInterfaceSelections([]interfaceSelection{eth, wlan}, netip.Addr{})
	if err != nil {
		t.Fatal(err)
	}
	if sorted[0].iface.Name != "wlan0" || sorted[1].iface.Name != "eth0" {
		t.Fatalf("selections not sorted by index: %+v", sorted)
	}
	single, err := finalizeInterfaceSelections([]interfaceSelection{eth}, netip.MustParseAddr("198.51.100.1"))
	if err != nil || len(single) != 1 {
		t.Fatalf("single interface with gateway = %+v, %v", single, err)
	}
	if _, err := finalizeInterfaceSelections(nil, netip.Addr{}); err == nil {
		t.Fatal("empty selection should fail")
	}
}

func TestResolveInterfaceSelectionsRejectsBadInterfaceNames(t *testing.T) {
	for _, raw := range []string{"bad iface", "eth0/1"} {
		if _, err := resolveInterfaceSelections(
			transparentOptions{Interfaces: raw}, nil, netip.Addr{},
			bufioReaderForTest(""), &bytes.Buffer{},
		); err == nil {
			t.Fatalf("invalid interface list %q should fail", raw)
		}
	}
	if _, err := resolveInterfaceSelections(
		transparentOptions{Interfaces: "definitely-not-an-interface"}, nil, netip.Addr{},
		bufioReaderForTest(""), &bytes.Buffer{},
	); err == nil {
		t.Fatal("missing interface should fail")
	}
}
