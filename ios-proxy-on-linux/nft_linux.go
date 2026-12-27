//go:build linux

package main

import (
	"bytes"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	nftTableName    = "rhodes_arp"
	firewallComment = "rhodes_arp_proxy"
)

type firewallRule struct {
	Chain string   `json:"chain"`
	Match []string `json:"match"`
}

type interfaceRuleTargets struct {
	iface   string
	targets []string
}

var (
	procSysRoot = "/proc/sys"
	procNetRoot = "/proc/net"
	lookPath    = exec.LookPath
	execCommand = runCommand
)

func runCommand(name string, stdin []byte, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var output bytes.Buffer
	cmd.Stdout = &output
	cmd.Stderr = &output
	err := cmd.Run()
	return strings.TrimSpace(output.String()), err
}

func sanitizeTargetIPs(targetIPs []string) []string {
	seen := make(map[string]struct{}, len(targetIPs))
	addrs := make([]netip.Addr, 0, len(targetIPs))
	for _, raw := range targetIPs {
		addr, err := parseIPv4Strict(raw)
		if err != nil {
			continue
		}
		key := addr.String()
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		addrs = append(addrs, addr)
	}
	sortIPv4Addrs(addrs)
	out := make([]string, len(addrs))
	for i, addr := range addrs {
		out[i] = addr.String()
	}
	return out
}

func nftAddrSet(targets []string) string {
	if len(targets) == 1 {
		return targets[0]
	}
	return "{ " + strings.Join(targets, ", ") + " }"
}

func normalizeInterfaceRuleTargets(interfaces []interfaceRuleTargets) []interfaceRuleTargets {
	normalized := make([]interfaceRuleTargets, 0, len(interfaces))
	for _, item := range interfaces {
		if !safeInterfaceName(item.iface) {
			continue
		}
		targets := sanitizeTargetIPs(item.targets)
		if len(targets) == 0 {
			continue
		}
		normalized = append(normalized, interfaceRuleTargets{
			iface:   item.iface,
			targets: targets,
		})
	}
	return normalized
}

func buildNFTRulesForInterfaces(interfaces []interfaceRuleTargets, listenPort int) string {
	normalized := normalizeInterfaceRuleTargets(interfaces)
	if len(normalized) == 0 {
		return fmt.Sprintf("table ip %s {}\n", nftTableName)
	}
	var prerouting, forward, input strings.Builder
	for _, item := range normalized {
		addrSet := nftAddrSet(item.targets)
		fmt.Fprintf(&prerouting, "\t\tiifname %q ip saddr %s tcp dport 443 redirect to :%d\n",
			item.iface, addrSet, listenPort)
		fmt.Fprintf(&forward, "\t\tiifname %q ip saddr %s udp dport 443 reject\n",
			item.iface, addrSet)
		fmt.Fprintf(&input, "\t\tiifname %q tcp dport %d ip saddr != %s drop\n",
			item.iface, listenPort, addrSet)
	}
	return fmt.Sprintf(`table ip %s {
	chain prerouting {
		type nat hook prerouting priority dstnat; policy accept;
%s	}
	chain forward {
		type filter hook forward priority filter; policy accept;
%s	}
	chain input {
		type filter hook input priority filter; policy accept;
%s	}
}
`, nftTableName, prerouting.String(), forward.String(), input.String())
}

func buildNFTRules(iface string, targetIPs []string, listenPort int) string {
	return buildNFTRulesForInterfaces([]interfaceRuleTargets{
		{iface: iface, targets: targetIPs},
	}, listenPort)
}

func validateNFTRules(rules string) error {
	out, err := execCommand("nft", []byte(rules), "-c", "-f", "-")
	if err != nil {
		return commandError("nft -c -f -", err, out)
	}
	return nil
}

func applyNFTRules(rules string) error {
	out, err := execCommand("nft", []byte(rules), "-f", "-")
	if err != nil {
		return commandError("nft -f -", err, out)
	}
	return nil
}

func nftTableExists() (bool, error) {
	out, err := execCommand("nft", nil, "list", "table", "ip", nftTableName)
	if err == nil {
		return true, nil
	}
	if strings.Contains(strings.ToLower(out), "no such file or directory") ||
		strings.Contains(strings.ToLower(out), "not found") {
		return false, nil
	}
	return false, commandError("nft list table ip "+nftTableName, err, out)
}

func deleteNFTTable() error {
	exists, err := nftTableExists()
	if err != nil {
		return err
	}
	if !exists {
		return nil
	}
	out, err := execCommand("nft", nil, "delete", "table", "ip", nftTableName)
	if err != nil {
		if strings.Contains(strings.ToLower(out), "no such file or directory") {
			return nil
		}
		return commandError("nft delete table ip "+nftTableName, err, out)
	}
	return nil
}

func commandError(action string, err error, output string) error {
	if strings.TrimSpace(output) == "" {
		return fmt.Errorf("%s: %w", action, err)
	}
	return fmt.Errorf("%s: %w: %s", action, err, output)
}

func buildFirewallRules(iface string, targetIPs []string, listenPort int) (input, forward []firewallRule) {
	targets := sanitizeTargetIPs(targetIPs)
	if !safeInterfaceName(iface) || len(targets) == 0 {
		return nil, nil
	}
	for _, targetIP := range targets {
		input = append(input, firewallRule{
			Chain: "INPUT",
			Match: []string{
				"-i", iface, "-s", targetIP, "-p", "tcp", "--dport", strconv.Itoa(listenPort),
				"-m", "comment", "--comment", firewallComment, "-j", "ACCEPT",
			},
		})
		forward = append(forward, firewallRule{
			Chain: "FORWARD",
			Match: []string{
				"-i", iface, "-s", targetIP,
				"-m", "comment", "--comment", firewallComment, "-j", "ACCEPT",
			},
		})
	}
	return input, forward
}

func (r firewallRule) empty() bool {
	return r.Chain == "" || len(r.Match) == 0
}

func (r firewallRule) insertArgs() []string {
	return append([]string{"-w", "-I", r.Chain, "1"}, r.Match...)
}

func (r firewallRule) checkArgs() []string {
	return append([]string{"-w", "-C", r.Chain}, r.Match...)
}

func (r firewallRule) deleteArgs() []string {
	return append([]string{"-w", "-D", r.Chain}, r.Match...)
}

func applyFirewallRule(rule firewallRule) error {
	if rule.empty() {
		return nil
	}
	if _, err := lookPath("iptables"); err != nil {
		logf("warning: iptables not found; skipping scoped firewall ACCEPT for %s", rule.Chain)
		return nil
	}
	if _, err := execCommand("iptables", nil, rule.checkArgs()...); err == nil {
		return nil
	}
	out, err := execCommand("iptables", nil, rule.insertArgs()...)
	if err != nil {
		return commandError("iptables "+strings.Join(rule.insertArgs(), " "), err, out)
	}
	return nil
}

func applyFirewallRules(input, forward []firewallRule) error {
	count := len(input)
	if len(forward) > count {
		count = len(forward)
	}
	if count > 0 {
		nonEmpty := 0
		for _, rules := range [][]firewallRule{input, forward} {
			for _, rule := range rules {
				if !rule.empty() {
					nonEmpty++
				}
			}
		}
		if nonEmpty > 0 {
			if _, err := lookPath("iptables"); err != nil {
				logf("warning: iptables not found; skipping %d scoped firewall ACCEPT rule(s)", nonEmpty)
				return nil
			}
		}
	}
	for i := 0; i < count; i++ {
		if i < len(input) {
			if err := applyFirewallRule(input[i]); err != nil {
				return err
			}
		}
		if i < len(forward) {
			if err := applyFirewallRule(forward[i]); err != nil {
				return err
			}
		}
	}
	return nil
}

func removeFirewallRule(rule firewallRule) error {
	if rule.empty() {
		return nil
	}
	if _, err := lookPath("iptables"); err != nil {
		return nil
	}
	out, err := execCommand("iptables", nil, rule.checkArgs()...)
	if err != nil {
		lower := strings.ToLower(out)
		if strings.Contains(lower, "bad rule") || strings.Contains(lower, "does not exist") ||
			strings.Contains(lower, "no chain") || strings.Contains(lower, "not found") {
			return nil
		}
		return commandError("iptables "+strings.Join(rule.checkArgs(), " "), err, out)
	}
	out, err = execCommand("iptables", nil, rule.deleteArgs()...)
	if err != nil {
		lower := strings.ToLower(out)
		if strings.Contains(lower, "bad rule") || strings.Contains(lower, "does not exist") {
			return nil
		}
		return commandError("iptables "+strings.Join(rule.deleteArgs(), " "), err, out)
	}
	return nil
}

func removeFirewallRules(input, forward []firewallRule) error {
	count := len(input)
	if len(forward) > count {
		count = len(forward)
	}
	var errs []error
	for i := 0; i < count; i++ {
		if i < len(input) {
			if err := removeFirewallRule(input[i]); err != nil {
				errs = append(errs, err)
			}
		}
		if i < len(forward) {
			if err := removeFirewallRule(forward[i]); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

func sysctlPath(parts ...string) string {
	all := append([]string{procSysRoot}, parts...)
	return filepath.Join(all...)
}

func sysctlIPForwardPath() string {
	return sysctlPath("net", "ipv4", "ip_forward")
}

func sysctlAllSendRedirectsPath() string {
	return sysctlPath("net", "ipv4", "conf", "all", "send_redirects")
}

func sysctlIfaceSendRedirectsPath(iface string) string {
	return sysctlPath("net", "ipv4", "conf", iface, "send_redirects")
}

func readSysctl(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(data)), nil
}

func writeSysctl(path, value string) error {
	return os.WriteFile(path, []byte(value+"\n"), 0o644)
}

func applySysctls(plan *transparentPlan) error {
	errs := []error{
		writeSysctl(sysctlIPForwardPath(), "1"),
		writeSysctl(sysctlAllSendRedirectsPath(), "0"),
	}
	seen := make(map[string]struct{}, len(plan.interfaces))
	for _, ifacePlan := range plan.interfaces {
		if _, ok := seen[ifacePlan.ifaceName]; ok {
			continue
		}
		seen[ifacePlan.ifaceName] = struct{}{}
		if err := writeSysctl(sysctlIfaceSendRedirectsPath(ifacePlan.ifaceName), "0"); err != nil {
			errs = append(errs, fmt.Errorf("net.ipv4.conf.%s.send_redirects: %w", ifacePlan.ifaceName, err))
		}
	}
	return errors.Join(errs...)
}

func restoreSysctls(st transparentState) error {
	var errs []error
	if st.OldIPForward != "" {
		if err := writeSysctl(sysctlIPForwardPath(), st.OldIPForward); err != nil {
			errs = append(errs, fmt.Errorf("net.ipv4.ip_forward: %w", err))
		}
	}
	if st.OldAllSendRedirects != "" {
		if err := writeSysctl(sysctlAllSendRedirectsPath(), st.OldAllSendRedirects); err != nil {
			errs = append(errs, fmt.Errorf("net.ipv4.conf.all.send_redirects: %w", err))
		}
	}
	seen := make(map[string]struct{})
	for _, link := range stateInterfaceStates(st) {
		if link.Interface == "" || link.OldIfaceSendRedirects == "" {
			continue
		}
		if _, ok := seen[link.Interface]; ok {
			continue
		}
		seen[link.Interface] = struct{}{}
		if err := writeSysctl(sysctlIfaceSendRedirectsPath(link.Interface), link.OldIfaceSendRedirects); err != nil {
			errs = append(errs, fmt.Errorf("net.ipv4.conf.%s.send_redirects: %w", link.Interface, err))
		}
	}
	return errors.Join(errs...)
}
