//go:build linux

package main

import (
	"bytes"
	"encoding/binary"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
)

func TestBuildARPFrames(t *testing.T) {
	ifaceMAC := net.HardwareAddr{0x02, 0x00, 0x00, 0x00, 0x00, 0x01}
	phoneMAC := net.HardwareAddr{0x02, 0x00, 0x00, 0x00, 0x00, 0x02}
	gatewayMAC := net.HardwareAddr{0x02, 0x00, 0x00, 0x00, 0x00, 0x03}
	phoneIP := netip.MustParseAddr("198.51.100.23")
	gatewayIP := netip.MustParseAddr("198.51.100.1")

	poison, err := buildPoisonFrame(ifaceMAC, phoneMAC, gatewayIP, phoneIP)
	if err != nil {
		t.Fatal(err)
	}
	if len(poison) != arpFrameLen {
		t.Fatalf("frame length = %d, want %d", len(poison), arpFrameLen)
	}
	if !bytes.Equal(poison[0:6], phoneMAC) {
		t.Fatalf("ethernet dst = %v", poison[0:6])
	}
	if !bytes.Equal(poison[6:12], ifaceMAC) {
		t.Fatalf("ethernet src = %v", poison[6:12])
	}
	if binary.BigEndian.Uint16(poison[12:14]) != arpEtherType {
		t.Fatalf("ethertype = 0x%04x", binary.BigEndian.Uint16(poison[12:14]))
	}
	if binary.BigEndian.Uint16(poison[14:16]) != arpHardwareEth {
		t.Fatalf("htype = 0x%04x", binary.BigEndian.Uint16(poison[14:16]))
	}
	if binary.BigEndian.Uint16(poison[16:18]) != arpProtocolIPv4 {
		t.Fatalf("ptype = 0x%04x", binary.BigEndian.Uint16(poison[16:18]))
	}
	if poison[18] != 6 || poison[19] != 4 {
		t.Fatalf("hlen/plen = %d/%d", poison[18], poison[19])
	}
	if op := binary.BigEndian.Uint16(poison[20:22]); op != arpOpReply {
		t.Fatalf("op = %d, want reply", op)
	}
	if !bytes.Equal(poison[22:28], ifaceMAC) {
		t.Fatalf("poison sender MAC = %v, want interface MAC", poison[22:28])
	}
	if !bytes.Equal(poison[28:32], gatewayIP.AsSlice()) {
		t.Fatalf("poison sender IP = %v, want gateway", poison[28:32])
	}
	if !bytes.Equal(poison[32:38], phoneMAC) {
		t.Fatalf("poison target MAC = %v", poison[32:38])
	}
	if !bytes.Equal(poison[38:42], phoneIP.AsSlice()) {
		t.Fatalf("poison target IP = %v, want phone", poison[38:42])
	}

	restore, err := buildRestoreFrame(ifaceMAC, phoneMAC, gatewayMAC, gatewayIP, phoneIP)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(restore[22:28], gatewayMAC) {
		t.Fatalf("restore sender MAC = %v, want real gateway MAC", restore[22:28])
	}
	if bytes.Equal(restore[22:28], poison[22:28]) {
		t.Fatal("restore frame must not claim the interface MAC")
	}
	if !bytes.Equal(restore[6:12], ifaceMAC) || !bytes.Equal(restore[0:6], phoneMAC) {
		t.Fatal("restore frame ethernet addresses changed unexpectedly")
	}

	if _, err := buildARPFrame(ifaceMAC[:5], phoneMAC, arpOpReply, ifaceMAC, gatewayIP, phoneMAC, phoneIP); err == nil {
		t.Fatal("short MAC should fail")
	}
	if _, err := buildARPFrame(ifaceMAC, phoneMAC, arpOpReply, ifaceMAC, netip.MustParseAddr("2001:db8::1"), phoneMAC, phoneIP); err == nil {
		t.Fatal("IPv6 address should fail")
	}
}

func TestParseARPTable(t *testing.T) {
	const table = `IP address       HW type     Flags       HW address            Mask     Device
198.51.100.23    0x1         0x2         02:00:00:00:00:02     *        eth0
198.51.100.24    0x1         0x0         02:00:00:00:00:03     *        eth0
198.51.100.25    0x1         0x2         02:00:00:00:00:04     *        eth1
198.51.100.26    0x1         0x2         00:00:00:00:00:00     *        eth0
`
	entries := parseARPTable(table, "eth0")
	if len(entries) != 1 {
		t.Fatalf("entries = %v, want only one complete eth0 entry", entries)
	}
	mac, ok := entries["198.51.100.23"]
	if !ok || mac.String() != "02:00:00:00:00:02" {
		t.Fatalf("entry = %v, ok=%t", mac, ok)
	}
}

func TestValidateNeighborMACs(t *testing.T) {
	ifaceMAC := net.HardwareAddr{0x02, 0x00, 0x00, 0x00, 0x00, 0x01}
	phoneMAC := net.HardwareAddr{0x02, 0x00, 0x00, 0x00, 0x00, 0x02}
	gatewayMAC := net.HardwareAddr{0x02, 0x00, 0x00, 0x00, 0x00, 0x03}
	if err := validateNeighborMACs(ifaceMAC, phoneMAC, gatewayMAC); err != nil {
		t.Fatalf("valid MACs rejected: %v", err)
	}
	if err := validateNeighborMACs(ifaceMAC, ifaceMAC, gatewayMAC); err == nil {
		t.Fatal("phone MAC equal to interface MAC should fail")
	}
	if err := validateNeighborMACs(ifaceMAC, phoneMAC, phoneMAC); err == nil {
		t.Fatal("gateway MAC equal to phone MAC should fail")
	}
	if err := validateNeighborMACs(ifaceMAC, phoneMAC, net.HardwareAddr{0x01, 0x00, 0x5e, 0x00, 0x00, 0x01}); err == nil {
		t.Fatal("multicast gateway MAC should fail")
	}
	if err := validateNeighborMACs(ifaceMAC, net.HardwareAddr{0, 0, 0, 0, 0, 0}, gatewayMAC); err == nil {
		t.Fatal("zero phone MAC should fail")
	}
}

func TestBuildMultiTargetARPFrames(t *testing.T) {
	ifaceMAC := net.HardwareAddr{0x02, 0x00, 0x00, 0x00, 0x00, 0x01}
	gatewayMAC := net.HardwareAddr{0x02, 0x00, 0x00, 0x00, 0x00, 0x03}
	gatewayIP := netip.MustParseAddr("198.51.100.1")
	targets := []arpTarget{
		{IP: netip.MustParseAddr("198.51.100.23"), MAC: net.HardwareAddr{0x02, 0x00, 0x00, 0x00, 0x00, 0x02}},
		{IP: netip.MustParseAddr("198.51.100.24"), MAC: net.HardwareAddr{0x02, 0x00, 0x00, 0x00, 0x00, 0x04}},
	}

	poisonFrames, err := buildPoisonFrames(ifaceMAC, gatewayIP, targets)
	if err != nil {
		t.Fatalf("buildPoisonFrames: %v", err)
	}
	if len(poisonFrames) != len(targets) {
		t.Fatalf("poison frames = %d, want %d", len(poisonFrames), len(targets))
	}
	restoreFrames, err := buildRestoreFrames(ifaceMAC, gatewayMAC, gatewayIP, targets)
	if err != nil {
		t.Fatalf("buildRestoreFrames: %v", err)
	}
	if len(restoreFrames) != len(targets) {
		t.Fatalf("restore frames = %d, want %d", len(restoreFrames), len(targets))
	}
	for i, target := range targets {
		poison := poisonFrames[i]
		if !bytes.Equal(poison[0:6], target.MAC) || !bytes.Equal(poison[22:28], ifaceMAC) ||
			!bytes.Equal(poison[28:32], gatewayIP.AsSlice()) || !bytes.Equal(poison[38:42], target.IP.AsSlice()) {
			t.Fatalf("poison frame[%d] fields unexpected: %v", i, poison)
		}
		restore := restoreFrames[i]
		if !bytes.Equal(restore[0:6], target.MAC) || !bytes.Equal(restore[22:28], gatewayMAC) ||
			!bytes.Equal(restore[38:42], target.IP.AsSlice()) {
			t.Fatalf("restore frame[%d] fields unexpected: %v", i, restore)
		}
	}
	if _, err := buildPoisonFrames(ifaceMAC, gatewayIP, nil); err == nil {
		t.Fatal("empty target set should fail")
	}
	if _, err := buildRestoreFrames(ifaceMAC, gatewayMAC, gatewayIP, nil); err == nil {
		t.Fatal("empty restore target set should fail")
	}
}

func TestValidateSpoofTargets(t *testing.T) {
	ifaceMAC := net.HardwareAddr{0x02, 0x00, 0x00, 0x00, 0x00, 0x01}
	gatewayMAC := net.HardwareAddr{0x02, 0x00, 0x00, 0x00, 0x00, 0x03}
	gatewayIP := netip.MustParseAddr("198.51.100.1")
	validTargets := []arpTarget{
		{IP: netip.MustParseAddr("198.51.100.23"), MAC: net.HardwareAddr{0x02, 0x00, 0x00, 0x00, 0x00, 0x02}},
		{IP: netip.MustParseAddr("198.51.100.24"), MAC: net.HardwareAddr{0x02, 0x00, 0x00, 0x00, 0x00, 0x04}},
	}
	if err := validateSpoofTargets(ifaceMAC, gatewayMAC, gatewayIP, validTargets); err != nil {
		t.Fatalf("valid targets rejected: %v", err)
	}
	if err := validateSpoofTargets(ifaceMAC, gatewayMAC, gatewayIP, nil); err == nil {
		t.Fatal("empty target list should fail")
	}

	cases := map[string]func([]arpTarget){
		"interface mac": func(targets []arpTarget) { targets[0].MAC = append(net.HardwareAddr(nil), ifaceMAC...) },
		"gateway mac":   func(targets []arpTarget) { targets[0].MAC = append(net.HardwareAddr(nil), gatewayMAC...) },
		"zero mac":      func(targets []arpTarget) { targets[0].MAC = net.HardwareAddr{0, 0, 0, 0, 0, 0} },
		"multicast mac": func(targets []arpTarget) { targets[0].MAC = net.HardwareAddr{0x01, 0x00, 0x5e, 0, 0, 1} },
		"gateway ip":    func(targets []arpTarget) { targets[0].IP = gatewayIP },
		"duplicate ip":  func(targets []arpTarget) { targets[1].IP = targets[0].IP },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			targets := append([]arpTarget(nil), validTargets...)
			for i := range targets {
				targets[i].MAC = append(net.HardwareAddr(nil), targets[i].MAC...)
			}
			mutate(targets)
			if err := validateSpoofTargets(ifaceMAC, gatewayMAC, gatewayIP, targets); err == nil {
				t.Fatal("invalid target set should fail")
			}
		})
	}
}

func TestIsUsableNeighborMAC(t *testing.T) {
	ifaceMAC := net.HardwareAddr{0x02, 0x00, 0x00, 0x00, 0x00, 0x01}
	gatewayMAC := net.HardwareAddr{0x02, 0x00, 0x00, 0x00, 0x00, 0x03}
	valid := net.HardwareAddr{0x02, 0x00, 0x00, 0x00, 0x00, 0x02}
	if !isUsableNeighborMAC(valid, ifaceMAC, gatewayMAC) {
		t.Fatal("valid target MAC rejected")
	}
	if !isUsableNeighborMAC(valid, ifaceMAC, nil) {
		t.Fatal("valid target MAC rejected without gateway MAC")
	}
	for _, mac := range []net.HardwareAddr{
		nil,
		{0x02, 0x00, 0x00, 0x00, 0x00},
		{0, 0, 0, 0, 0, 0},
		{0x01, 0x00, 0x5e, 0x00, 0x00, 0x01},
		ifaceMAC,
		gatewayMAC,
	} {
		if isUsableNeighborMAC(mac, ifaceMAC, gatewayMAC) {
			t.Fatalf("MAC %v should be rejected", mac)
		}
	}
}

func TestReadInterfaceARPEntries(t *testing.T) {
	oldRoot := procNetRoot
	procNetRoot = t.TempDir()
	defer func() { procNetRoot = oldRoot }()

	const table = `IP address       HW type     Flags       HW address            Mask     Device
198.51.100.23    0x1         0x2         02:00:00:00:00:02     *        eth0
198.51.100.24    0x1         0x0         02:00:00:00:00:04     *        eth0
198.51.100.25    0x1         0x2         02:00:00:00:00:05     *        eth1
`
	if err := os.WriteFile(filepath.Join(procNetRoot, "arp"), []byte(table), 0o644); err != nil {
		t.Fatal(err)
	}
	entries, err := readInterfaceARPEntries("eth0")
	if err != nil {
		t.Fatalf("readInterfaceARPEntries: %v", err)
	}
	if len(entries) != 1 || entries["198.51.100.23"].String() != "02:00:00:00:00:02" {
		t.Fatalf("entries = %v", entries)
	}
	if err := os.Remove(filepath.Join(procNetRoot, "arp")); err != nil {
		t.Fatal(err)
	}
	if _, err := readInterfaceARPEntries("eth0"); err == nil {
		t.Fatal("missing arp table should fail")
	}
}

func TestParseInterfaceARPTargets(t *testing.T) {
	link := transparentInterfaceState{
		Interface: "eth9",
		Targets: []transparentTarget{
			{IP: "198.51.100.23", MAC: "02:00:00:00:00:02"},
			{IP: "198.51.100.24", MAC: "02:00:00:00:00:04"},
		},
	}
	targets, err := parseInterfaceARPTargets(link)
	if err != nil {
		t.Fatalf("parseInterfaceARPTargets: %v", err)
	}
	if len(targets) != 2 || targets[0].MAC.String() != "02:00:00:00:00:02" ||
		targets[1].IP.String() != "198.51.100.24" {
		t.Fatalf("targets = %+v", targets)
	}
	legacyV1 := transparentState{
		Version:  legacyTransparentStateVersion,
		PhoneIP:  "198.51.100.23",
		PhoneMAC: "02:00:00:00:00:02",
	}
	links := stateInterfaceStates(legacyV1)
	if len(links) != 1 || len(links[0].Targets) != 1 || links[0].Targets[0].IP != "198.51.100.23" {
		t.Fatalf("legacy v1 links = %+v", links)
	}
	legacyTargets, err := parseInterfaceARPTargets(links[0])
	if err != nil || len(legacyTargets) != 1 {
		t.Fatalf("legacy targets = %+v, %v", legacyTargets, err)
	}
	legacyV2 := transparentState{
		Version:   legacyMultiTargetStateVersion,
		Interface: "eth9",
		Targets:   link.Targets,
	}
	v2Links := stateInterfaceStates(legacyV2)
	if len(v2Links) != 1 || v2Links[0].Interface != "eth9" || len(v2Links[0].Targets) != 2 {
		t.Fatalf("legacy v2 links = %+v", v2Links)
	}
	if _, err := parseInterfaceARPTargets(transparentInterfaceState{}); err == nil {
		t.Fatal("state without targets should fail")
	}
	if _, err := parseInterfaceARPTargets(transparentInterfaceState{
		Targets: []transparentTarget{{IP: "198.51.100.23"}},
	}); err == nil {
		t.Fatal("target without MAC should fail")
	}
}

func TestRestoreARPMappingSkipsInactiveInterfaces(t *testing.T) {
	state := transparentState{
		Version: transparentStateVersion,
		Interfaces: []transparentInterfaceState{
			{Interface: "eth0", ARPActive: false},
			{Interface: "eth1", ARPActive: false},
		},
	}
	if err := restoreARPMapping(state); err != nil {
		t.Fatalf("inactive interfaces should be skipped: %v", err)
	}
}

func TestParseProcNetRoute(t *testing.T) {
	const routes = `Iface	Destination	Gateway 	Flags	RefCnt	Use	Metric	Mask		MTU	Window	IRTT
eth0	00000000	016433c6	0003	0	0	0	00000000	0	0	0
wlan0	00000000	017100cb	0003	0	0	0	00000000	0	0	0
eth0	006433c6	00000000	0001	0	0	0	00FFFFFF	0	0	0
`
	if got, err := parseProcNetRoute(routes, "eth0"); err != nil || got.String() != "198.51.100.1" {
		t.Fatalf("eth0 gateway = %s, %v", got, err)
	}
	if got, err := parseProcNetRoute(routes, "wlan0"); err != nil || got.String() != "203.0.113.1" {
		t.Fatalf("wlan0 gateway = %s, %v", got, err)
	}
	if _, err := parseProcNetRoute(routes, "eth9"); err == nil {
		t.Fatal("unknown interface should fail")
	}
	const noDefault = "Iface\tDestination\tGateway\tFlags\neth0\t006433c6\t00000000\t0001\n"
	if _, err := parseProcNetRoute(noDefault, "eth0"); err == nil {
		t.Fatal("route without default gateway should fail")
	}
}
