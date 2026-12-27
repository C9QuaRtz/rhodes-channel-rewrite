//go:build linux

package main

import (
	"bytes"
	"net"
	"net/netip"
	"strings"
	"testing"
)

func TestParseIPv4List(t *testing.T) {
	got, err := parseIPv4List("198.51.100.24, 198.51.100.23 198.51.100.24")
	if err != nil {
		t.Fatalf("parseIPv4List: %v", err)
	}
	want := []string{"198.51.100.23", "198.51.100.24"}
	if len(got) != len(want) {
		t.Fatalf("addresses = %v, want %v", got, want)
	}
	for i := range want {
		if got[i].String() != want[i] {
			t.Fatalf("addresses[%d] = %s, want %s", i, got[i], want[i])
		}
	}
	for _, raw := range []string{"", " , ", "198.51.100.23, bad", "2001:db8::1", "127.0.0.1"} {
		if _, err := parseIPv4List(raw); err == nil {
			t.Fatalf("parseIPv4List(%q) should fail", raw)
		}
	}
}

func TestHostAddressesForAutoScan(t *testing.T) {
	small, err := hostAddressesForAutoScan(
		netip.MustParsePrefix("198.51.100.0/29"),
		netip.MustParseAddr("198.51.100.1"),
		netip.MustParseAddr("198.51.100.2"),
	)
	if err != nil {
		t.Fatalf("hostAddressesForAutoScan /29: %v", err)
	}
	wantSmall := []string{"198.51.100.3", "198.51.100.4", "198.51.100.5", "198.51.100.6"}
	if len(small) != len(wantSmall) {
		t.Fatalf("/29 addresses = %v, want %v", small, wantSmall)
	}
	for i := range wantSmall {
		if small[i].String() != wantSmall[i] {
			t.Fatalf("/29 address[%d] = %s, want %s", i, small[i], wantSmall[i])
		}
	}

	medium, err := hostAddressesForAutoScan(
		netip.MustParsePrefix("198.51.100.0/24"),
		netip.MustParseAddr("198.51.100.10"),
		netip.MustParseAddr("198.51.100.1"),
	)
	if err != nil {
		t.Fatalf("hostAddressesForAutoScan /24: %v", err)
	}
	if len(medium) != 252 {
		t.Fatalf("/24 host count = %d, want 252", len(medium))
	}
	for _, excluded := range []string{"198.51.100.0", "198.51.100.1", "198.51.100.10", "198.51.100.255"} {
		if containsAddr(medium, netip.MustParseAddr(excluded)) {
			t.Fatalf("/24 scan should exclude %s", excluded)
		}
	}

	large, err := hostAddressesForAutoScan(
		netip.MustParsePrefix("198.51.100.0/23"),
		netip.MustParseAddr("198.51.100.10"),
		netip.MustParseAddr("198.51.100.1"),
	)
	if err != nil {
		t.Fatalf("hostAddressesForAutoScan /23: %v", err)
	}
	if len(large) != 508 {
		t.Fatalf("/23 host count = %d, want 508", len(large))
	}
	if large[0].String() != "198.51.100.2" || large[len(large)-1].String() != "198.51.101.254" {
		t.Fatalf("/23 bounds = %s .. %s", large[0], large[len(large)-1])
	}

	if _, err := hostAddressesForAutoScan(
		netip.MustParsePrefix("198.51.100.0/22"),
		netip.MustParseAddr("198.51.100.10"),
		netip.MustParseAddr("198.51.100.1"),
	); err == nil {
		t.Fatal("/22 scan should be rejected")
	}
	if _, err := hostAddressesForAutoScan(
		netip.MustParsePrefix("198.51.100.10/32"),
		netip.MustParseAddr("198.51.100.10"),
		netip.Addr{},
	); err == nil {
		t.Fatal("/32 scan should be rejected")
	}
}

func containsAddr(addrs []netip.Addr, target netip.Addr) bool {
	for _, addr := range addrs {
		if addr == target {
			return true
		}
	}
	return false
}

func TestIsUsableHostAddress(t *testing.T) {
	prefix := netip.MustParsePrefix("198.51.100.0/24")
	for _, raw := range []string{"198.51.100.1", "198.51.100.23", "198.51.100.254"} {
		if !isUsableHostAddress(netip.MustParseAddr(raw), prefix) {
			t.Fatalf("%s should be usable", raw)
		}
	}
	for _, raw := range []string{
		"198.51.100.0",
		"198.51.100.255",
		"198.51.101.1",
		"127.0.0.1",
		"169.254.1.1",
		"224.0.0.1",
		"0.0.0.0",
	} {
		if isUsableHostAddress(netip.MustParseAddr(raw), prefix) {
			t.Fatalf("%s should not be usable", raw)
		}
	}
	if isUsableHostAddress(netip.MustParseAddr("198.51.100.10"), netip.MustParsePrefix("198.51.100.10/32")) {
		t.Fatal("/32 host should not be usable")
	}
}

func TestFilterScanCandidates(t *testing.T) {
	prefix := netip.MustParsePrefix("198.51.100.0/24")
	localIP := netip.MustParseAddr("198.51.100.10")
	gatewayIP := netip.MustParseAddr("198.51.100.1")
	ifaceMAC := net.HardwareAddr{0x02, 0x00, 0x00, 0x00, 0x00, 0x01}
	gatewayMAC := net.HardwareAddr{0x02, 0x00, 0x00, 0x00, 0x00, 0x03}
	entries := map[string]net.HardwareAddr{
		"198.51.100.24":  {0x02, 0x00, 0x00, 0x00, 0x00, 0x04},
		"198.51.100.23":  {0x02, 0x00, 0x00, 0x00, 0x00, 0x02},
		"198.51.100.2":   {0x02, 0x00, 0x00, 0x00, 0x00, 0x01},
		"198.51.100.3":   {0x02, 0x00, 0x00, 0x00, 0x00, 0x03},
		"198.51.100.4":   {0x00, 0x00, 0x00, 0x00, 0x00, 0x00},
		"198.51.100.5":   {0x01, 0x00, 0x5e, 0x00, 0x00, 0x01},
		"198.51.100.1":   {0x02, 0x00, 0x00, 0x00, 0x00, 0x06},
		"198.51.100.10":  {0x02, 0x00, 0x00, 0x00, 0x00, 0x07},
		"198.51.100.0":   {0x02, 0x00, 0x00, 0x00, 0x00, 0x08},
		"198.51.100.255": {0x02, 0x00, 0x00, 0x00, 0x00, 0x09},
		"198.51.101.5":   {0x02, 0x00, 0x00, 0x00, 0x00, 0x0a},
	}
	targets := filterScanCandidates(entries, prefix, ifaceMAC, gatewayMAC, localIP, gatewayIP)
	if len(targets) != 2 || targets[0].IP.String() != "198.51.100.23" || targets[1].IP.String() != "198.51.100.24" {
		t.Fatalf("filtered targets = %+v", targets)
	}
	if targets[0].MAC.String() != "02:00:00:00:00:02" || targets[1].MAC.String() != "02:00:00:00:00:04" {
		t.Fatalf("filtered MACs = %v / %v", targets[0].MAC, targets[1].MAC)
	}
}

func TestParseSelectionList(t *testing.T) {
	valid := map[string][]int{
		"1,3":     {1, 3},
		"1-3":     {1, 2, 3},
		"2 4, 2":  {2, 4},
		"1, 3-4":  {1, 3, 4},
		"5-5":     {5},
		" 1 , 5 ": {1, 5},
	}
	for raw, want := range valid {
		got, err := parseSelectionList(raw, 5)
		if err != nil {
			t.Fatalf("parseSelectionList(%q): %v", raw, err)
		}
		if len(got) != len(want) {
			t.Fatalf("parseSelectionList(%q) = %v, want %v", raw, got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("parseSelectionList(%q) = %v, want %v", raw, got, want)
			}
		}
	}
	if _, err := parseSelectionList("1", 0); err == nil {
		t.Fatal("zero device count should fail")
	}
	for _, raw := range []string{"", " ", "0", "6", "1-6", "3-2", "1-", "-1", "1--2", "1,a", "1-2-3"} {
		if _, err := parseSelectionList(raw, 5); err == nil {
			t.Fatalf("parseSelectionList(%q) should fail", raw)
		}
	}
}

func TestPromptSelectScannedDevices(t *testing.T) {
	devices := []scannedDevice{
		{
			interfaceName: "eth0",
			target: arpTarget{
				IP:  netip.MustParseAddr("198.51.100.23"),
				MAC: net.HardwareAddr{0x02, 0x00, 0x00, 0x00, 0x00, 0x02},
			},
		},
		{
			interfaceName: "wlan0",
			target: arpTarget{
				IP:  netip.MustParseAddr("203.0.113.23"),
				MAC: net.HardwareAddr{0x02, 0x00, 0x00, 0x00, 0x00, 0x03},
			},
		},
		{
			interfaceName: "wlan0",
			target: arpTarget{
				IP:  netip.MustParseAddr("203.0.113.24"),
				MAC: net.HardwareAddr{0x02, 0x00, 0x00, 0x00, 0x00, 0x04},
			},
		},
	}
	var out bytes.Buffer
	got, err := promptSelectScannedDevices(devices, bufioReaderForTest("3,1\n"), &out)
	if err != nil {
		t.Fatalf("promptSelectScannedDevices: %v", err)
	}
	if len(got) != 2 || got[0].interfaceName != "wlan0" ||
		got[0].target.IP.String() != "203.0.113.24" || got[1].interfaceName != "eth0" {
		t.Fatalf("selected = %+v", got)
	}
	for _, wanted := range []string{"eth0", "wlan0", "198.51.100.23", "203.0.113.23", "不会自动全选"} {
		if !strings.Contains(out.String(), wanted) {
			t.Fatalf("prompt output missing %q\n%s", wanted, out.String())
		}
	}

	out.Reset()
	got, err = promptSelectScannedDevices(devices, bufioReaderForTest("9\n2\n"), &out)
	if err != nil || len(got) != 1 || got[0].target.IP.String() != "203.0.113.23" {
		t.Fatalf("retry selection = %+v, %v", got, err)
	}
	if strings.Count(out.String(), "选择无效") != 1 {
		t.Fatalf("retry output = %s", out.String())
	}

	for _, input := range []string{"q\n", "quit\n", "", "\n"} {
		if _, err := promptSelectScannedDevices(devices, bufioReaderForTest(input), &bytes.Buffer{}); err == nil {
			t.Fatalf("input %q should cancel target selection", input)
		}
	}
	if _, err := promptSelectScannedDevices(nil, bufioReaderForTest("1\n"), &bytes.Buffer{}); err == nil {
		t.Fatal("empty scanned device list should fail")
	}
}

func TestScanLANDevicesRejectsOversizedSubnet(t *testing.T) {
	if _, err := scanLANDevices(
		"eth0",
		netip.MustParsePrefix("198.51.100.0/22"),
		netip.MustParseAddr("198.51.100.10"),
		netip.MustParseAddr("198.51.100.1"),
		nil,
		nil,
	); err == nil {
		t.Fatal("oversized subnet should not be probed")
	}
}
