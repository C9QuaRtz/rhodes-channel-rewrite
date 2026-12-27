//go:build linux

package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeSysctlFixture(t *testing.T, values map[string]string) {
	t.Helper()
	for path, value := range values {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(value+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSaveLoadStatePermissions(t *testing.T) {
	dir := t.TempDir()
	stateDir := filepath.Join(dir, "nested")
	statePath := filepath.Join(stateDir, "state.json")
	want := transparentState{
		Version:      transparentStateVersion,
		Interface:    "eth9",
		InterfaceMAC: "02:00:00:00:00:01",
		PhoneIP:      "198.51.100.23",
		PhoneMAC:     "02:00:00:00:00:02",
		GatewayIP:    "198.51.100.1",
		GatewayMAC:   "02:00:00:00:00:03",
		ListenAddr:   "0.0.0.0:8463",
		ListenPort:   8463,
		TableName:    nftTableName,
		ARPActive:    true,
		FirewallInputRule: firewallRule{
			Chain: "INPUT",
			Match: []string{"-i", "eth9", "-j", "ACCEPT"},
		},
		OldIPForward: "1",
	}
	if err := saveState(statePath, want); err != nil {
		t.Fatal(err)
	}
	fileInfo, err := os.Stat(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if perm := fileInfo.Mode().Perm(); perm != 0o600 {
		t.Fatalf("state file mode = %o, want 600", perm)
	}
	dirInfo, err := os.Stat(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if perm := dirInfo.Mode().Perm(); perm != 0o700 {
		t.Fatalf("state dir mode = %o, want 700", perm)
	}
	got, err := loadState(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if got.Interface != want.Interface || got.PhoneIP != want.PhoneIP || got.GatewayMAC != want.GatewayMAC ||
		got.ListenPort != want.ListenPort || len(got.FirewallInputRule.Match) != len(want.FirewallInputRule.Match) {
		t.Fatalf("loaded state = %+v", got)
	}
}

func TestCleanupTransparentStateRestoresAndIsIdempotent(t *testing.T) {
	oldRoot := procSysRoot
	oldExec := execCommand
	oldLook := lookPath
	oldRestore := restoreARP
	defer func() {
		procSysRoot = oldRoot
		execCommand = oldExec
		lookPath = oldLook
		restoreARP = oldRestore
	}()
	procSysRoot = t.TempDir()
	writeSysctlFixture(t, map[string]string{
		sysctlIPForwardPath():                "0",
		sysctlAllSendRedirectsPath():         "1",
		sysctlIfaceSendRedirectsPath("eth9"): "1",
	})
	lookPath = func(name string) (string, error) { return "/usr/sbin/" + name, nil }
	restoreCalls := 0
	restoreARP = func(st transparentState) error {
		restoreCalls++
		return nil
	}
	inputRule, forwardRule := buildFirewallRules("eth9", "198.51.100.23", 8463)
	rulesPresent := map[string]bool{
		"INPUT " + strings.Join(inputRule.Match, " "):     true,
		"FORWARD " + strings.Join(forwardRule.Match, " "): true,
	}
	nftPresent := true
	iptablesDeletes := 0
	execCommand = func(name string, stdin []byte, args ...string) (string, error) {
		switch name {
		case "iptables":
			if len(args) < 3 {
				t.Fatalf("iptables args too short: %v", args)
			}
			key := args[2] + " " + strings.Join(args[3:], " ")
			switch args[1] {
			case "-C":
				if rulesPresent[key] {
					return "", nil
				}
				return "iptables: Bad rule (does a matching rule exist in that chain?).", errors.New("exit status 1")
			case "-D":
				iptablesDeletes++
				if rulesPresent[key] {
					delete(rulesPresent, key)
					return "", nil
				}
				return "iptables: Bad rule (does a matching rule exist in that chain?).", errors.New("exit status 1")
			default:
				t.Fatalf("unexpected iptables action: %v", args)
			}
		case "nft":
			switch strings.Join(args, " ") {
			case "list table ip rhodes_arp":
				if nftPresent {
					return "", nil
				}
				return "Error: Could not process rule: No such file or directory", errors.New("exit status 1")
			case "delete table ip rhodes_arp":
				if nftPresent {
					nftPresent = false
					return "", nil
				}
				return "Error: Could not process rule: No such file or directory", errors.New("exit status 1")
			default:
				t.Fatalf("unexpected nft args: %v", args)
			}
		default:
			t.Fatalf("unexpected command: %s %v", name, args)
		}
		return "", nil
	}

	statePath := filepath.Join(t.TempDir(), "state.json")
	state := transparentState{
		Version:               transparentStateVersion,
		Interface:             "eth9",
		InterfaceMAC:          "02:00:00:00:00:01",
		PhoneIP:               "198.51.100.23",
		PhoneMAC:              "02:00:00:00:00:02",
		GatewayIP:             "198.51.100.1",
		GatewayMAC:            "02:00:00:00:00:03",
		ListenAddr:            "0.0.0.0:8463",
		ListenPort:            8463,
		TableName:             nftTableName,
		ARPActive:             true,
		FirewallInputRule:     inputRule,
		FirewallForwardRule:   forwardRule,
		OldIPForward:          "0",
		OldAllSendRedirects:   "1",
		OldIfaceSendRedirects: "1",
	}
	if err := saveState(statePath, state); err != nil {
		t.Fatal(err)
	}
	// Simulate the values applied while the proxy was running.
	writeSysctlFixture(t, map[string]string{
		sysctlIPForwardPath():                "1",
		sysctlAllSendRedirectsPath():         "0",
		sysctlIfaceSendRedirectsPath("eth9"): "0",
	})

	if err := cleanupTransparentState(state, statePath); err != nil {
		t.Fatalf("first cleanup: %v", err)
	}
	if restoreCalls != 1 {
		t.Fatalf("restoreARP calls = %d, want 1", restoreCalls)
	}
	if len(rulesPresent) != 0 || iptablesDeletes != 2 {
		t.Fatalf("firewall rules remaining=%v deletes=%d", rulesPresent, iptablesDeletes)
	}
	if nftPresent {
		t.Fatal("nft table still present after cleanup")
	}
	for path, want := range map[string]string{
		sysctlIPForwardPath():                "0",
		sysctlAllSendRedirectsPath():         "1",
		sysctlIfaceSendRedirectsPath("eth9"): "1",
	} {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.TrimSpace(string(data)); got != want {
			t.Fatalf("%s = %q, want %q", path, got, want)
		}
	}
	if _, err := os.Stat(statePath); !os.IsNotExist(err) {
		t.Fatalf("state file should be removed, stat err = %v", err)
	}

	if err := cleanupTransparentState(state, statePath); err != nil {
		t.Fatalf("second cleanup should be idempotent: %v", err)
	}
	if iptablesDeletes != 2 {
		t.Fatalf("second cleanup deleted extra rules: %d", iptablesDeletes)
	}
}

func TestCleanupKeepsStateOnError(t *testing.T) {
	oldRoot := procSysRoot
	oldExec := execCommand
	oldLook := lookPath
	oldRestore := restoreARP
	defer func() {
		procSysRoot = oldRoot
		execCommand = oldExec
		lookPath = oldLook
		restoreARP = oldRestore
	}()
	procSysRoot = t.TempDir()
	writeSysctlFixture(t, map[string]string{
		sysctlIPForwardPath():                "1",
		sysctlAllSendRedirectsPath():         "0",
		sysctlIfaceSendRedirectsPath("eth9"): "0",
	})
	lookPath = func(name string) (string, error) { return "/usr/sbin/" + name, nil }
	restoreARP = func(st transparentState) error { return nil }
	inputRule, forwardRule := buildFirewallRules("eth9", "198.51.100.23", 8463)
	execCommand = func(name string, stdin []byte, args ...string) (string, error) {
		switch name {
		case "iptables":
			if len(args) >= 2 && args[1] == "-C" {
				return "", nil
			}
			return "iptables: Permission denied", errors.New("exit status 4")
		case "nft":
			return "Error: Could not process rule: No such file or directory", errors.New("exit status 1")
		default:
			t.Fatalf("unexpected command: %s", name)
		}
		return "", nil
	}
	statePath := filepath.Join(t.TempDir(), "state.json")
	state := transparentState{
		Version:               transparentStateVersion,
		Interface:             "eth9",
		InterfaceMAC:          "02:00:00:00:00:01",
		PhoneIP:               "198.51.100.23",
		PhoneMAC:              "02:00:00:00:00:02",
		GatewayIP:             "198.51.100.1",
		GatewayMAC:            "02:00:00:00:00:03",
		ListenAddr:            "0.0.0.0:8463",
		ListenPort:            8463,
		TableName:             nftTableName,
		ARPActive:             true,
		FirewallInputRule:     inputRule,
		FirewallForwardRule:   forwardRule,
		OldIPForward:          "0",
		OldAllSendRedirects:   "1",
		OldIfaceSendRedirects: "1",
	}
	if err := saveState(statePath, state); err != nil {
		t.Fatal(err)
	}
	if err := cleanupTransparentState(state, statePath); err == nil {
		t.Fatal("cleanup should report firewall removal failure")
	}
	if _, err := os.Stat(statePath); err != nil {
		t.Fatalf("state file should be kept on cleanup error: %v", err)
	}
}
