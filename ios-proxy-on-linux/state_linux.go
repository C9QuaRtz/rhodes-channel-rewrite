//go:build linux

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
)

const (
	transparentStateVersion       = 3
	legacyMultiTargetStateVersion = 2
	legacyTransparentStateVersion = 1
)

type transparentTarget struct {
	IP  string `json:"ip"`
	MAC string `json:"mac,omitempty"`
}

type transparentInterfaceState struct {
	Interface             string              `json:"interface"`
	InterfaceMAC          string              `json:"interfaceMac,omitempty"`
	Targets               []transparentTarget `json:"targets,omitempty"`
	GatewayIP             string              `json:"gatewayIp,omitempty"`
	GatewayMAC            string              `json:"gatewayMac,omitempty"`
	ARPActive             bool                `json:"arpActive"`
	FirewallInputRules    []firewallRule      `json:"firewallInputRules,omitempty"`
	FirewallForwardRules  []firewallRule      `json:"firewallForwardRules,omitempty"`
	OldIfaceSendRedirects string              `json:"oldIfaceSendRedirects,omitempty"`
}

type transparentState struct {
	Version             int                         `json:"version"`
	Interfaces          []transparentInterfaceState `json:"interfaces,omitempty"`
	ListenAddr          string                      `json:"listenAddr"`
	ListenPort          int                         `json:"listenPort"`
	TableName           string                      `json:"tableName"`
	OldIPForward        string                      `json:"oldIpForward,omitempty"`
	OldAllSendRedirects string                      `json:"oldAllSendRedirects,omitempty"`

	Interface             string              `json:"interface,omitempty"`
	InterfaceMAC          string              `json:"interfaceMac,omitempty"`
	Targets               []transparentTarget `json:"targets,omitempty"`
	PhoneIP               string              `json:"phoneIp,omitempty"`
	PhoneMAC              string              `json:"phoneMac,omitempty"`
	GatewayIP             string              `json:"gatewayIp,omitempty"`
	GatewayMAC            string              `json:"gatewayMac,omitempty"`
	ARPActive             bool                `json:"arpActive,omitempty"`
	FirewallInputRules    []firewallRule      `json:"firewallInputRules,omitempty"`
	FirewallForwardRules  []firewallRule      `json:"firewallForwardRules,omitempty"`
	FirewallInputRule     *firewallRule       `json:"firewallInputRule,omitempty"`
	FirewallForwardRule   *firewallRule       `json:"firewallForwardRule,omitempty"`
	OldIfaceSendRedirects string              `json:"oldIfaceSendRedirects,omitempty"`
}

func stateFromPlan(plan *transparentPlan) transparentState {
	interfaces := make([]transparentInterfaceState, 0, len(plan.interfaces))
	for _, ifacePlan := range plan.interfaces {
		targets := make([]transparentTarget, 0, len(ifacePlan.targets))
		arpActive := len(ifacePlan.targets) > 0 && len(ifacePlan.gatewayMAC) == 6
		for _, target := range ifacePlan.targets {
			mac := neighborMACString(target.MAC)
			if mac == "" {
				arpActive = false
			}
			targets = append(targets, transparentTarget{
				IP:  target.IP.String(),
				MAC: mac,
			})
		}
		interfaces = append(interfaces, transparentInterfaceState{
			Interface:             ifacePlan.ifaceName,
			InterfaceMAC:          ifacePlan.ifaceMAC.String(),
			Targets:               targets,
			GatewayIP:             optionalAddrString(ifacePlan.gatewayIP),
			GatewayMAC:            neighborMACString(ifacePlan.gatewayMAC),
			ARPActive:             arpActive,
			FirewallInputRules:    cloneFirewallRules(ifacePlan.firewallInput),
			FirewallForwardRules:  cloneFirewallRules(ifacePlan.firewallForward),
			OldIfaceSendRedirects: ifacePlan.oldIfaceSendRedirects,
		})
	}
	return transparentState{
		Version:             transparentStateVersion,
		Interfaces:          interfaces,
		ListenAddr:          plan.listenAddr,
		ListenPort:          plan.listenPort,
		TableName:           nftTableName,
		OldIPForward:        plan.oldIPForward,
		OldAllSendRedirects: plan.oldAllSendRedirects,
	}
}

func cloneFirewallRules(rules []firewallRule) []firewallRule {
	if len(rules) == 0 {
		return nil
	}
	out := make([]firewallRule, len(rules))
	for i, rule := range rules {
		out[i] = firewallRule{
			Chain: rule.Chain,
			Match: append([]string(nil), rule.Match...),
		}
	}
	return out
}

func legacyStateTargets(st transparentState) []transparentTarget {
	if len(st.Targets) > 0 {
		return st.Targets
	}
	if st.PhoneIP == "" {
		return nil
	}
	return []transparentTarget{{IP: st.PhoneIP, MAC: st.PhoneMAC}}
}

func legacyStateFirewallRules(st transparentState) (input, forward []firewallRule) {
	if len(st.FirewallInputRules) > 0 {
		input = st.FirewallInputRules
	} else if st.FirewallInputRule != nil && !st.FirewallInputRule.empty() {
		input = []firewallRule{*st.FirewallInputRule}
	}
	if len(st.FirewallForwardRules) > 0 {
		forward = st.FirewallForwardRules
	} else if st.FirewallForwardRule != nil && !st.FirewallForwardRule.empty() {
		forward = []firewallRule{*st.FirewallForwardRule}
	}
	return input, forward
}

func legacyInterfaceState(st transparentState) transparentInterfaceState {
	input, forward := legacyStateFirewallRules(st)
	return transparentInterfaceState{
		Interface:             st.Interface,
		InterfaceMAC:          st.InterfaceMAC,
		Targets:               legacyStateTargets(st),
		GatewayIP:             st.GatewayIP,
		GatewayMAC:            st.GatewayMAC,
		ARPActive:             st.ARPActive,
		FirewallInputRules:    input,
		FirewallForwardRules:  forward,
		OldIfaceSendRedirects: st.OldIfaceSendRedirects,
	}
}

func stateInterfaceStates(st transparentState) []transparentInterfaceState {
	if len(st.Interfaces) > 0 {
		return st.Interfaces
	}
	return []transparentInterfaceState{legacyInterfaceState(st)}
}

func stateAnyARPActive(st transparentState) bool {
	for _, link := range stateInterfaceStates(st) {
		if link.ARPActive {
			return true
		}
	}
	return false
}

func optionalAddrString(ip netip.Addr) string {
	if !ip.IsValid() {
		return ""
	}
	return ip.String()
}

func saveState(path string, st transparentState) error {
	if path == "" {
		return errors.New("state file path is empty")
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp := path + ".tmp"
	file, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func validateStateInterface(path string, link transparentInterfaceState) error {
	if link.Interface == "" {
		return fmt.Errorf("state file %s is missing interface", path)
	}
	if !safeInterfaceName(link.Interface) {
		return fmt.Errorf("state file %s has invalid interface name %q", path, link.Interface)
	}
	if len(link.Targets) == 0 {
		return fmt.Errorf("state file %s interface %s is missing target IPv4 addresses", path, link.Interface)
	}
	for _, target := range link.Targets {
		if _, err := parseIPv4Strict(target.IP); err != nil {
			return fmt.Errorf("state file %s has invalid target IP %q: %w", path, target.IP, err)
		}
	}
	if strings.TrimSpace(link.GatewayIP) != "" {
		if _, err := parseIPv4Strict(link.GatewayIP); err != nil {
			return fmt.Errorf("state file %s interface %s has invalid gateway IP %q: %w",
				path, link.Interface, link.GatewayIP, err)
		}
	}
	return nil
}

func loadState(path string) (transparentState, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return transparentState{}, err
	}
	var st transparentState
	if err := json.Unmarshal(data, &st); err != nil {
		return transparentState{}, fmt.Errorf("parse state %s: %w", path, err)
	}
	switch st.Version {
	case transparentStateVersion:
		if len(st.Interfaces) == 0 {
			return transparentState{}, fmt.Errorf("state file %s is missing interfaces", path)
		}
		seen := make(map[string]struct{}, len(st.Interfaces))
		for _, link := range st.Interfaces {
			if err := validateStateInterface(path, link); err != nil {
				return transparentState{}, err
			}
			if _, exists := seen[link.Interface]; exists {
				return transparentState{}, fmt.Errorf("state file %s has duplicate interface %q", path, link.Interface)
			}
			seen[link.Interface] = struct{}{}
		}
	case legacyMultiTargetStateVersion, legacyTransparentStateVersion:
		if err := validateStateInterface(path, legacyInterfaceState(st)); err != nil {
			return transparentState{}, err
		}
	default:
		return transparentState{}, fmt.Errorf("unsupported state version %d in %s", st.Version, path)
	}
	return st, nil
}

func ensureCleanStart(statePath string) error {
	if _, err := os.Stat(statePath); err == nil {
		return fmt.Errorf("state file %s already exists; run -cleanup first", statePath)
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("stat state file %s: %w", statePath, err)
	}
	exists, err := nftTableExists()
	if err != nil {
		return fmt.Errorf("check existing nft table: %w", err)
	}
	if exists {
		return fmt.Errorf("nft table ip %s already exists; run -cleanup first", nftTableName)
	}
	return nil
}

func cleanupTransparent(opts transparentOptions) error {
	if opts.StateFile == "" {
		opts.StateFile = defaultStateFile
	}
	if os.Geteuid() != 0 {
		return errors.New("cleanup requires root (CAP_NET_ADMIN + CAP_NET_RAW)")
	}
	st, err := loadState(opts.StateFile)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			logf("no state file at %s; removing owned nft table if present", opts.StateFile)
			if err := deleteNFTTable(); err != nil {
				return err
			}
			logf("cleanup complete (no state file)")
			return nil
		}
		return err
	}
	if err := cleanupTransparentState(st, opts.StateFile); err != nil {
		return err
	}
	logf("cleanup complete; state restored")
	return nil
}

func cleanupTransparentState(st transparentState, statePath string) error {
	var errs []error
	if stateAnyARPActive(st) {
		if err := restoreARP(st); err != nil {
			errs = append(errs, fmt.Errorf("restore ARP mapping: %w", err))
		}
	}
	var inputRules, forwardRules []firewallRule
	for _, link := range stateInterfaceStates(st) {
		inputRules = append(inputRules, link.FirewallInputRules...)
		forwardRules = append(forwardRules, link.FirewallForwardRules...)
	}
	if err := removeFirewallRules(inputRules, forwardRules); err != nil {
		errs = append(errs, err)
	}
	if err := deleteNFTTable(); err != nil {
		errs = append(errs, err)
	}
	if err := restoreSysctls(st); err != nil {
		errs = append(errs, err)
	}
	if err := errors.Join(errs...); err != nil {
		return err
	}
	if statePath != "" {
		if err := os.Remove(statePath); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove state file %s: %w", statePath, err)
		}
	}
	return nil
}
