//go:build linux

package main

import (
	"bytes"
	"encoding/binary"
	"net"
	"net/netip"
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
