//go:build linux

package main

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

const (
	maxAutoScanPrefixBits = 23
	scanProbeWorkers      = 64
	scanProbeTimeout      = 80 * time.Millisecond
	scanPollInterval      = 100 * time.Millisecond
	scanQuietPeriod       = 400 * time.Millisecond
	scanSettleTimeout     = 2 * time.Second
)

func parseIPv4List(raw string) ([]netip.Addr, error) {
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || unicode.IsSpace(r)
	})
	if len(parts) == 0 {
		return nil, errors.New("empty IPv4 list")
	}
	seen := make(map[netip.Addr]struct{}, len(parts))
	addrs := make([]netip.Addr, 0, len(parts))
	for _, part := range parts {
		addr, err := parseIPv4Strict(part)
		if err != nil {
			return nil, err
		}
		if _, ok := seen[addr]; ok {
			continue
		}
		seen[addr] = struct{}{}
		addrs = append(addrs, addr)
	}
	sortIPv4Addrs(addrs)
	return addrs, nil
}

func sortIPv4Addrs(addrs []netip.Addr) {
	sort.Slice(addrs, func(i, j int) bool {
		return addrs[i].Compare(addrs[j]) < 0
	})
}

func hostAddressesForAutoScan(prefix netip.Prefix, localIP, gatewayIP netip.Addr) ([]netip.Addr, error) {
	if !prefix.IsValid() || !prefix.Addr().Is4() {
		return nil, errors.New("automatic scan requires an IPv4 subnet")
	}
	prefix = prefix.Masked()
	bits := prefix.Bits()
	if bits >= 32 {
		return nil, fmt.Errorf("subnet %s has no room to scan other hosts", prefix)
	}
	if bits < maxAutoScanPrefixBits {
		return nil, fmt.Errorf(
			"subnet %s is too large to scan automatically (limit /%d); pass -phone-ip with explicit targets",
			prefix,
			maxAutoScanPrefixBits,
		)
	}
	start := prefix.Addr().As4()
	hostCount := uint64(1) << uint(32-bits)
	if bits <= 30 {
		start = ipv4AddOffset(start, 1)
		hostCount -= 2
	}
	addrs := make([]netip.Addr, 0, hostCount)
	current := start
	for i := uint64(0); i < hostCount; i++ {
		addr := netip.AddrFrom4(current)
		if addr != localIP && (!gatewayIP.IsValid() || addr != gatewayIP) {
			addrs = append(addrs, addr)
		}
		current = ipv4AddOffset(current, 1)
	}
	return addrs, nil
}

func ipv4AddOffset(base [4]byte, offset uint64) [4]byte {
	value := binary.BigEndian.Uint32(base[:])
	value += uint32(offset)
	var out [4]byte
	binary.BigEndian.PutUint32(out[:], value)
	return out
}

func isUsableHostAddress(addr netip.Addr, prefix netip.Prefix) bool {
	if !addr.Is4() || !prefix.Contains(addr) {
		return false
	}
	if addr.IsUnspecified() || addr.IsLoopback() || addr.IsMulticast() || addr.IsLinkLocalUnicast() ||
		addr == netip.AddrFrom4([4]byte{255, 255, 255, 255}) {
		return false
	}
	bits := prefix.Bits()
	if bits >= 32 {
		return false
	}
	if bits < 31 && (addr == prefix.Masked().Addr() || addr == broadcastAddr(prefix)) {
		return false
	}
	return true
}

func filterScanCandidates(
	entries map[string]net.HardwareAddr,
	prefix netip.Prefix,
	ifaceMAC, gatewayMAC net.HardwareAddr,
	localIP, gatewayIP netip.Addr,
) []arpTarget {
	targets := make([]arpTarget, 0, len(entries))
	for rawIP, mac := range entries {
		addr, err := netip.ParseAddr(rawIP)
		if err != nil || !isUsableHostAddress(addr, prefix) {
			continue
		}
		if addr == localIP || (gatewayIP.IsValid() && addr == gatewayIP) {
			continue
		}
		if !isUsableNeighborMAC(mac, ifaceMAC, gatewayMAC) {
			continue
		}
		targets = append(targets, arpTarget{
			IP:  addr,
			MAC: append(net.HardwareAddr(nil), mac...),
		})
	}
	sort.Slice(targets, func(i, j int) bool {
		return targets[i].IP.Compare(targets[j].IP) < 0
	})
	return targets
}

func scanLANDevices(
	ifaceName string,
	prefix netip.Prefix,
	localIP, gatewayIP netip.Addr,
	ifaceMAC, gatewayMAC net.HardwareAddr,
) ([]arpTarget, error) {
	hosts, err := hostAddressesForAutoScan(prefix, localIP, gatewayIP)
	if err != nil {
		return nil, err
	}
	probeLANHosts(hosts)

	deadline := time.Now().Add(scanSettleTimeout)
	quietSince := time.Now()
	var best []arpTarget
	for {
		entries, err := readInterfaceARPEntries(ifaceName)
		if err != nil {
			return nil, err
		}
		found := filterScanCandidates(entries, prefix, ifaceMAC, gatewayMAC, localIP, gatewayIP)
		if len(found) > len(best) {
			best = found
			quietSince = time.Now()
		}
		if len(best) > 0 && time.Since(quietSince) >= scanQuietPeriod {
			break
		}
		if time.Now().After(deadline) {
			break
		}
		time.Sleep(scanPollInterval)
	}
	return best, nil
}

func probeLANHosts(hosts []netip.Addr) {
	if len(hosts) == 0 {
		return
	}
	workers := scanProbeWorkers
	if workers > len(hosts) {
		workers = len(hosts)
	}
	jobs := make(chan netip.Addr)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for addr := range jobs {
				probeLANHost(addr)
			}
		}()
	}
	for _, addr := range hosts {
		jobs <- addr
	}
	close(jobs)
	wg.Wait()
}

func probeLANHost(addr netip.Addr) {
	conn, err := net.DialTimeout("udp4", net.JoinHostPort(addr.String(), "9"), scanProbeTimeout)
	if err != nil {
		return
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(scanProbeTimeout))
	_, _ = conn.Write([]byte{0})
	var buf [1]byte
	_, _ = conn.Read(buf[:])
}

type scannedDevice struct {
	interfaceName string
	target        arpTarget
}

func promptSelectScannedDevices(devices []scannedDevice, reader *bufio.Reader, out io.Writer) ([]scannedDevice, error) {
	if len(devices) == 0 {
		return nil, errors.New("no LAN devices discovered; pass -phone-ip with one or more IPv4 addresses")
	}
	fmt.Fprintln(out, "扫描到以下局域网设备（已排除本机与网关）：")
	for i, device := range devices {
		fmt.Fprintf(out, "  %d) %-15s %s  MAC %s\n", i+1, device.interfaceName, device.target.IP, device.target.MAC)
	}
	fmt.Fprintln(out, "仅可选择你本人拥有或已获授权的设备；不会自动全选。")
	indices, err := promptSelectIndices(
		len(devices),
		reader,
		out,
		"请输入要接管的设备编号（可多选，如 1,3 或 1-3；留空或输入 q 取消）：",
		errors.New("no targets selected"),
	)
	if err != nil {
		return nil, err
	}
	selected := make([]scannedDevice, 0, len(indices))
	for _, index := range indices {
		selected = append(selected, devices[index-1])
	}
	return selected, nil
}

func promptSelectIndices(count int, reader *bufio.Reader, out io.Writer, prompt string, cancelErr error) ([]int, error) {
	if count < 1 {
		return nil, errors.New("no selectable items")
	}
	for {
		fmt.Fprint(out, prompt)
		line, err := reader.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		atEOF := errors.Is(err, io.EOF)
		line = strings.TrimSpace(line)
		if line == "" {
			return nil, cancelErr
		}
		if strings.EqualFold(line, "q") || strings.EqualFold(line, "quit") {
			return nil, cancelErr
		}
		indices, parseErr := parseSelectionList(line, count)
		if parseErr != nil {
			fmt.Fprintf(out, "选择无效：%v\n", parseErr)
			if atEOF {
				return nil, parseErr
			}
			continue
		}
		return indices, nil
	}
}

func parseSelectionList(raw string, count int) ([]int, error) {
	if count < 1 {
		return nil, errors.New("no selectable devices")
	}
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || unicode.IsSpace(r)
	})
	if len(parts) == 0 {
		return nil, errors.New("empty selection")
	}
	seen := make(map[int]struct{}, len(parts))
	var selected []int
	add := func(value int) {
		if _, ok := seen[value]; ok {
			return
		}
		seen[value] = struct{}{}
		selected = append(selected, value)
	}
	for _, part := range parts {
		if strings.Contains(part, "-") {
			bounds := strings.SplitN(part, "-", 2)
			if bounds[0] == "" || bounds[1] == "" || strings.Contains(bounds[1], "-") {
				return nil, fmt.Errorf("invalid selection %q", part)
			}
			start, startErr := strconv.Atoi(bounds[0])
			end, endErr := strconv.Atoi(bounds[1])
			if startErr != nil || endErr != nil {
				return nil, fmt.Errorf("invalid selection %q", part)
			}
			if start < 1 || end > count || start > end {
				return nil, fmt.Errorf("selection %q out of range (1-%d)", part, count)
			}
			for value := start; value <= end; value++ {
				add(value)
			}
			continue
		}
		value, err := strconv.Atoi(part)
		if err != nil || value < 1 || value > count {
			return nil, fmt.Errorf("invalid selection %q (expected 1-%d)", part, count)
		}
		add(value)
	}
	return selected, nil
}
