//go:build linux

package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	ethernetHeaderLen = 14
	arpPacketLen      = 28
	arpFrameLen       = ethernetHeaderLen + arpPacketLen
	arpEtherType      = 0x0806
	arpProtocolIPv4   = 0x0800
	arpHardwareEth    = 1
	arpOpRequest      = 1
	arpOpReply        = 2
	arpSpoofInterval  = time.Second
	arpRestoreCount   = 5
	arpRestoreGap     = 200 * time.Millisecond
	arpFlagComplete   = 0x2
)

// restoreARP is a variable so cleanup tests can avoid raw sockets.
var restoreARP = restoreARPMapping

func htons(value uint16) uint16 {
	var raw [2]byte
	binary.BigEndian.PutUint16(raw[:], value)
	return binary.NativeEndian.Uint16(raw[:])
}

func buildARPFrame(ethSrc, ethDst net.HardwareAddr, op uint16, senderMAC net.HardwareAddr, senderIP netip.Addr, targetMAC net.HardwareAddr, targetIP netip.Addr) ([]byte, error) {
	if len(ethSrc) != 6 || len(ethDst) != 6 || len(senderMAC) != 6 || len(targetMAC) != 6 {
		return nil, errors.New("ARP frame requires 6-byte Ethernet addresses")
	}
	if !senderIP.Is4() || !targetIP.Is4() {
		return nil, errors.New("ARP frame requires IPv4 addresses")
	}
	frame := make([]byte, arpFrameLen)
	copy(frame[0:6], ethDst)
	copy(frame[6:12], ethSrc)
	binary.BigEndian.PutUint16(frame[12:14], arpEtherType)
	binary.BigEndian.PutUint16(frame[14:16], arpHardwareEth)
	binary.BigEndian.PutUint16(frame[16:18], arpProtocolIPv4)
	frame[18] = 6
	frame[19] = 4
	binary.BigEndian.PutUint16(frame[20:22], op)
	copy(frame[22:28], senderMAC)
	sender := senderIP.As4()
	copy(frame[28:32], sender[:])
	copy(frame[32:38], targetMAC)
	target := targetIP.As4()
	copy(frame[38:42], target[:])
	return frame, nil
}

func buildPoisonFrame(ifaceMAC, phoneMAC net.HardwareAddr, gatewayIP, phoneIP netip.Addr) ([]byte, error) {
	return buildARPFrame(ifaceMAC, phoneMAC, arpOpReply, ifaceMAC, gatewayIP, phoneMAC, phoneIP)
}

func buildRestoreFrame(ifaceMAC, phoneMAC, gatewayMAC net.HardwareAddr, gatewayIP, phoneIP netip.Addr) ([]byte, error) {
	return buildARPFrame(ifaceMAC, phoneMAC, arpOpReply, gatewayMAC, gatewayIP, phoneMAC, phoneIP)
}

type arpSpoofer struct {
	fd         int
	poison     []byte
	done       chan struct{}
	wg         sync.WaitGroup
	stopOnce   sync.Once
	errLogOnce sync.Once
}

func openARPSocket(ifaceIndex int) (int, error) {
	protocol := int(htons(arpEtherType))
	fd, err := syscall.Socket(syscall.AF_PACKET, syscall.SOCK_RAW, protocol)
	if err != nil {
		return -1, fmt.Errorf("socket(AF_PACKET, SOCK_RAW): %w", err)
	}
	syscall.CloseOnExec(fd)
	if err := syscall.Bind(fd, &syscall.SockaddrLinklayer{
		Protocol: htons(arpEtherType),
		Ifindex:  ifaceIndex,
	}); err != nil {
		_ = syscall.Close(fd)
		return -1, fmt.Errorf("bind AF_PACKET to ifindex %d: %w", ifaceIndex, err)
	}
	return fd, nil
}

func sendRawFrame(fd int, frame []byte) error {
	for {
		_, err := syscall.Write(fd, frame)
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		return err
	}
}

func startARPSpoofer(ifaceIndex int, ifaceMAC, phoneMAC, gatewayMAC net.HardwareAddr, phoneIP, gatewayIP netip.Addr) (*arpSpoofer, error) {
	poison, err := buildPoisonFrame(ifaceMAC, phoneMAC, gatewayIP, phoneIP)
	if err != nil {
		return nil, err
	}
	fd, err := openARPSocket(ifaceIndex)
	if err != nil {
		return nil, err
	}
	if err := sendRawFrame(fd, poison); err != nil {
		_ = syscall.Close(fd)
		return nil, fmt.Errorf("send initial ARP reply: %w", err)
	}
	spoofer := &arpSpoofer{
		fd:     fd,
		poison: poison,
		done:   make(chan struct{}),
	}
	spoofer.wg.Add(1)
	go func() {
		defer spoofer.wg.Done()
		ticker := time.NewTicker(arpSpoofInterval)
		defer ticker.Stop()
		for {
			select {
			case <-spoofer.done:
				return
			case <-ticker.C:
				if err := sendRawFrame(fd, poison); err != nil {
					spoofer.errLogOnce.Do(func() {
						logf("ARP spoof send error: %v", err)
					})
				}
			}
		}
	}()
	return spoofer, nil
}

// Stop halts periodic poisoning; restoration frames are sent by cleanup.
func (s *arpSpoofer) Stop() {
	if s == nil {
		return
	}
	s.stopOnce.Do(func() {
		close(s.done)
		s.wg.Wait()
		_ = syscall.Close(s.fd)
	})
}

func restoreARPMapping(st transparentState) error {
	if st.Interface == "" || st.InterfaceMAC == "" || st.PhoneMAC == "" || st.GatewayMAC == "" || st.GatewayIP == "" || st.PhoneIP == "" {
		return errors.New("state is missing ARP fields")
	}
	ifaceMAC, err := net.ParseMAC(st.InterfaceMAC)
	if err != nil {
		return fmt.Errorf("parse interface MAC: %w", err)
	}
	phoneMAC, err := net.ParseMAC(st.PhoneMAC)
	if err != nil {
		return fmt.Errorf("parse phone MAC: %w", err)
	}
	gatewayMAC, err := net.ParseMAC(st.GatewayMAC)
	if err != nil {
		return fmt.Errorf("parse gateway MAC: %w", err)
	}
	phoneIP, err := netip.ParseAddr(st.PhoneIP)
	if err != nil || !phoneIP.Is4() {
		return fmt.Errorf("parse phone IP %q", st.PhoneIP)
	}
	gatewayIP, err := netip.ParseAddr(st.GatewayIP)
	if err != nil || !gatewayIP.Is4() {
		return fmt.Errorf("parse gateway IP %q", st.GatewayIP)
	}
	iface, err := net.InterfaceByName(st.Interface)
	if err != nil {
		return fmt.Errorf("lookup interface %q: %w", st.Interface, err)
	}
	frame, err := buildRestoreFrame(ifaceMAC, phoneMAC, gatewayMAC, gatewayIP, phoneIP)
	if err != nil {
		return err
	}
	fd, err := openARPSocket(iface.Index)
	if err != nil {
		return err
	}
	defer syscall.Close(fd)
	for i := 0; i < arpRestoreCount; i++ {
		if err := sendRawFrame(fd, frame); err != nil {
			return fmt.Errorf("send ARP restore frame: %w", err)
		}
		if i < arpRestoreCount-1 {
			time.Sleep(arpRestoreGap)
		}
	}
	return nil
}

func parseARPTable(data, ifaceName string) map[string]net.HardwareAddr {
	entries := make(map[string]net.HardwareAddr)
	for _, line := range strings.Split(data, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 6 || fields[0] == "IP" || fields[5] != ifaceName {
			continue
		}
		hwType, err := strconv.ParseUint(fields[1], 0, 16)
		if err != nil || hwType != arpHardwareEth {
			continue
		}
		flags, err := strconv.ParseUint(fields[2], 0, 32)
		if err != nil || flags&arpFlagComplete == 0 {
			continue
		}
		mac, err := net.ParseMAC(fields[3])
		if err != nil || len(mac) != 6 || isZeroMAC(mac) || isMulticastMAC(mac) {
			continue
		}
		entries[fields[0]] = mac
	}
	return entries
}

func isZeroMAC(mac net.HardwareAddr) bool {
	for _, b := range mac {
		if b != 0 {
			return false
		}
	}
	return true
}

func isMulticastMAC(mac net.HardwareAddr) bool {
	return len(mac) == 6 && mac[0]&1 == 1
}

func validateNeighborMACs(ifaceMAC, phoneMAC, gatewayMAC net.HardwareAddr) error {
	if bytes.Equal(ifaceMAC, phoneMAC) {
		return errors.New("phone MAC equals the Linux interface MAC; refusing to spoof")
	}
	if bytes.Equal(ifaceMAC, gatewayMAC) {
		return errors.New("gateway MAC equals the Linux interface MAC; refusing to spoof")
	}
	if bytes.Equal(phoneMAC, gatewayMAC) {
		return errors.New("phone MAC equals gateway MAC; refusing to spoof")
	}
	for _, item := range []struct {
		name string
		mac  net.HardwareAddr
	}{
		{name: "phone", mac: phoneMAC},
		{name: "gateway", mac: gatewayMAC},
	} {
		if len(item.mac) != 6 || isZeroMAC(item.mac) || isMulticastMAC(item.mac) {
			return fmt.Errorf("%s MAC %s is not a valid unicast Ethernet address", item.name, item.mac)
		}
	}
	return nil
}

func resolveNeighborMAC(ifaceName string, ip netip.Addr) (net.HardwareAddr, error) {
	arpPath := filepath.Join(procNetRoot, "arp")
	if mac, ok, err := lookupARPEntry(arpPath, ifaceName, ip); err != nil {
		return nil, err
	} else if ok {
		return mac, nil
	}
	if err := sendNeighborProbe(ip); err != nil {
		return nil, fmt.Errorf("probe neighbor %s: %w", ip, err)
	}
	deadline := time.Now().Add(3 * time.Second)
	pinged := false
	for time.Now().Before(deadline) {
		time.Sleep(100 * time.Millisecond)
		if mac, ok, err := lookupARPEntry(arpPath, ifaceName, ip); err != nil {
			return nil, err
		} else if ok {
			return mac, nil
		}
		if !pinged && time.Until(deadline) < 1500*time.Millisecond {
			pinged = true
			pingProbe(ip)
		}
	}
	return nil, fmt.Errorf("could not resolve MAC for %s on %s (check `ip -4 neigh show dev %s %s` and retry)", ip, ifaceName, ifaceName, ip)
}

func lookupARPEntry(path, ifaceName string, ip netip.Addr) (net.HardwareAddr, bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, false, err
	}
	mac, ok := parseARPTable(string(data), ifaceName)[ip.String()]
	return mac, ok, nil
}

func sendNeighborProbe(ip netip.Addr) error {
	conn, err := net.DialTimeout("udp4", net.JoinHostPort(ip.String(), "9"), 500*time.Millisecond)
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(250 * time.Millisecond))
	_, err = conn.Write([]byte{0})
	return err
}

func pingProbe(ip netip.Addr) {
	if path, err := lookPath("ping"); err == nil {
		_, _ = execCommand(path, nil, "-c", "1", "-W", "1", ip.String())
	}
}

func defaultGatewayForInterface(ifaceName string) (netip.Addr, error) {
	data, err := os.ReadFile(filepath.Join(procNetRoot, "route"))
	if err != nil {
		return netip.Addr{}, fmt.Errorf("read /proc/net/route: %w", err)
	}
	return parseProcNetRoute(string(data), ifaceName)
}

func parseProcNetRoute(data, ifaceName string) (netip.Addr, error) {
	for _, line := range strings.Split(data, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 4 || fields[0] != ifaceName || fields[1] != "00000000" {
			continue
		}
		flags, err := strconv.ParseUint(fields[3], 16, 32)
		if err != nil || flags&0x2 == 0 {
			continue
		}
		gateway, err := parseProcNetRouteAddr(fields[2])
		if err != nil {
			return netip.Addr{}, fmt.Errorf("parse gateway %q: %w", fields[2], err)
		}
		return gateway, nil
	}
	return netip.Addr{}, fmt.Errorf("no IPv4 default gateway for %s in /proc/net/route", ifaceName)
}

func parseProcNetRouteAddr(hexAddr string) (netip.Addr, error) {
	value, err := strconv.ParseUint(hexAddr, 16, 32)
	if err != nil {
		return netip.Addr{}, err
	}
	return netip.AddrFrom4([4]byte{byte(value), byte(value >> 8), byte(value >> 16), byte(value >> 24)}), nil
}

func neighborMACString(mac net.HardwareAddr) string {
	if len(mac) == 0 {
		return ""
	}
	return mac.String()
}
