//go:build linux

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
)

const transparentStateVersion = 1

type transparentState struct {
	Version               int          `json:"version"`
	Interface             string       `json:"interface"`
	InterfaceMAC          string       `json:"interfaceMac,omitempty"`
	PhoneIP               string       `json:"phoneIp"`
	PhoneMAC              string       `json:"phoneMac,omitempty"`
	GatewayIP             string       `json:"gatewayIp,omitempty"`
	GatewayMAC            string       `json:"gatewayMac,omitempty"`
	ListenAddr            string       `json:"listenAddr"`
	ListenPort            int          `json:"listenPort"`
	TableName             string       `json:"tableName"`
	ARPActive             bool         `json:"arpActive"`
	FirewallInputRule     firewallRule `json:"firewallInputRule"`
	FirewallForwardRule   firewallRule `json:"firewallForwardRule"`
	OldIPForward          string       `json:"oldIpForward,omitempty"`
	OldAllSendRedirects   string       `json:"oldAllSendRedirects,omitempty"`
	OldIfaceSendRedirects string       `json:"oldIfaceSendRedirects,omitempty"`
}

func stateFromPlan(plan *transparentPlan) transparentState {
	return transparentState{
		Version:               transparentStateVersion,
		Interface:             plan.ifaceName,
		InterfaceMAC:          plan.ifaceMAC.String(),
		PhoneIP:               plan.phoneIP.String(),
		PhoneMAC:              neighborMACString(plan.phoneMAC),
		GatewayIP:             optionalAddrString(plan.gatewayIP),
		GatewayMAC:            neighborMACString(plan.gatewayMAC),
		ListenAddr:            plan.listenAddr,
		ListenPort:            plan.listenPort,
		TableName:             nftTableName,
		ARPActive:             len(plan.phoneMAC) > 0 && len(plan.gatewayMAC) > 0,
		FirewallInputRule:     plan.firewallInput,
		FirewallForwardRule:   plan.firewallForward,
		OldIPForward:          plan.oldIPForward,
		OldAllSendRedirects:   plan.oldAllSendRedirects,
		OldIfaceSendRedirects: plan.oldIfaceSendRedirects,
	}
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

func loadState(path string) (transparentState, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return transparentState{}, err
	}
	var st transparentState
	if err := json.Unmarshal(data, &st); err != nil {
		return transparentState{}, fmt.Errorf("parse state %s: %w", path, err)
	}
	if st.Version != transparentStateVersion {
		return transparentState{}, fmt.Errorf("unsupported state version %d in %s", st.Version, path)
	}
	if st.Interface == "" || st.PhoneIP == "" {
		return transparentState{}, fmt.Errorf("state file %s is missing interface or phone IP", path)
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
	if st.ARPActive && st.Interface != "" && st.PhoneMAC != "" && st.GatewayMAC != "" {
		if err := restoreARP(st); err != nil {
			errs = append(errs, fmt.Errorf("restore ARP mapping: %w", err))
		}
	}
	if err := removeFirewallRules(st.FirewallInputRule, st.FirewallForwardRule); err != nil {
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
