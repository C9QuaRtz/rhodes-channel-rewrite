//go:build linux

package main

import (
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const legacyV1StateJSON = `{
  "version": 1,
  "interface": "eth9",
  "interfaceMac": "02:00:00:00:00:01",
  "phoneIp": "198.51.100.23",
  "phoneMac": "02:00:00:00:00:02",
  "gatewayIp": "198.51.100.1",
  "gatewayMac": "02:00:00:00:00:03",
  "listenAddr": "0.0.0.0:8463",
  "listenPort": 8463,
  "tableName": "rhodes_arp",
  "arpActive": true,
  "firewallInputRule": {
    "chain": "INPUT",
    "match": ["-i", "eth9", "-s", "198.51.100.23", "-j", "ACCEPT"]
  },
  "firewallForwardRule": {
    "chain": "FORWARD",
    "match": ["-i", "eth9", "-s", "198.51.100.23", "-j", "ACCEPT"]
  },
  "oldIpForward": "1"
}`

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
		Targets: []transparentTarget{
			{IP: "198.51.100.23", MAC: "02:00:00:00:00:02"},
			{IP: "198.51.100.24", MAC: "02:00:00:00:00:04"},
		},
		GatewayIP:  "198.51.100.1",
		GatewayMAC: "02:00:00:00:00:03",
		ListenAddr: "0.0.0.0:8463",
		ListenPort: 8463,
		TableName:  nftTableName,
		ARPActive:  true,
		FirewallInputRules: []firewallRule{
			{Chain: "INPUT", Match: []string{"-i", "eth9", "-s", "198.51.100.23", "-j", "ACCEPT"}},
			{Chain: "INPUT", Match: []string{"-i", "eth9", "-s", "198.51.100.24", "-j", "ACCEPT"}},
		},
		FirewallForwardRules: []firewallRule{
			{Chain: "FORWARD", Match: []string{"-i", "eth9", "-s", "198.51.100.23", "-j", "ACCEPT"}},
			{Chain: "FORWARD", Match: []string{"-i", "eth9", "-s", "198.51.100.24", "-j", "ACCEPT"}},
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
	raw, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"phoneIp"`) || strings.Contains(string(raw), `"firewallInputRule"`) {
		t.Fatalf("v2 state unexpectedly contains legacy fields:\n%s", raw)
	}
	got, err := loadState(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if got.Interface != want.Interface || got.GatewayMAC != want.GatewayMAC ||
		got.ListenPort != want.ListenPort || len(got.Targets) != len(want.Targets) ||
		len(got.FirewallInputRules) != len(want.FirewallInputRules) ||
		len(got.FirewallForwardRules) != len(want.FirewallForwardRules) {
		t.Fatalf("loaded state = %+v", got)
	}
	for i := range want.Targets {
		if got.Targets[i] != want.Targets[i] {
			t.Fatalf("loaded target[%d] = %+v, want %+v", i, got.Targets[i], want.Targets[i])
		}
	}
	for i := range want.FirewallInputRules {
		if got.FirewallInputRules[i].Chain != want.FirewallInputRules[i].Chain ||
			strings.Join(got.FirewallInputRules[i].Match, " ") != strings.Join(want.FirewallInputRules[i].Match, " ") {
			t.Fatalf("loaded input rule[%d] = %+v", i, got.FirewallInputRules[i])
		}
	}
}

func TestLoadLegacyV1State(t *testing.T) {
	statePath := filepath.Join(t.TempDir(), "state.json")
	if err := os.WriteFile(statePath, []byte(legacyV1StateJSON+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := loadState(statePath)
	if err != nil {
		t.Fatalf("loadState v1: %v", err)
	}
	if got.Version != legacyTransparentStateVersion {
		t.Fatalf("version = %d", got.Version)
	}
	targets := stateTargets(got)
	if len(targets) != 1 || targets[0].IP != "198.51.100.23" || targets[0].MAC != "02:00:00:00:00:02" {
		t.Fatalf("legacy targets = %+v", targets)
	}
	inputRules, forwardRules := stateFirewallRules(got)
	if len(inputRules) != 1 || len(forwardRules) != 1 {
		t.Fatalf("legacy firewall rules = %d input, %d forward", len(inputRules), len(forwardRules))
	}
	if inputRules[0].Chain != "INPUT" || forwardRules[0].Chain != "FORWARD" {
		t.Fatalf("legacy chains = %+v / %+v", inputRules[0], forwardRules[0])
	}
}

func TestLoadStateRejectsInvalidStates(t *testing.T) {
	cases := map[string]string{
		"unsupported version": `{"version":3,"interface":"eth9","targets":[{"ip":"198.51.100.23"}]}`,
		"v2 missing targets":  `{"version":2,"interface":"eth9"}`,
		"v1 missing phone":    `{"version":1,"interface":"eth9"}`,
		"missing interface":   `{"version":2,"targets":[{"ip":"198.51.100.23"}]}`,
		"invalid target ip":   `{"version":2,"interface":"eth9","targets":[{"ip":"not-an-ip"}]}`,
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			statePath := filepath.Join(t.TempDir(), "state.json")
			if err := os.WriteFile(statePath, []byte(raw), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := loadState(statePath); err == nil {
				t.Fatalf("loadState(%s) should fail", raw)
			}
		})
	}
}

func TestStateFromPlanMultiTarget(t *testing.T) {
	plan := &transparentPlan{
		ifaceName: "eth9",
		ifaceMAC:  []byte{0x02, 0x00, 0x00, 0x00, 0x00, 0x01},
		targets: []arpTarget{
			{IP: netip.MustParseAddr("198.51.100.23"), MAC: []byte{0x02, 0x00, 0x00, 0x00, 0x00, 0x02}},
			{IP: netip.MustParseAddr("198.51.100.24"), MAC: []byte{0x02, 0x00, 0x00, 0x00, 0x00, 0x04}},
		},
		gatewayIP:  netip.MustParseAddr("198.51.100.1"),
		gatewayMAC: []byte{0x02, 0x00, 0x00, 0x00, 0x00, 0x03},
		listenAddr: "0.0.0.0:8463",
		listenPort: 8463,
		firewallInput: []firewallRule{
			{Chain: "INPUT", Match: []string{"-s", "198.51.100.23"}},
		},
		firewallForward: []firewallRule{
			{Chain: "FORWARD", Match: []string{"-s", "198.51.100.23"}},
		},
	}
	state := stateFromPlan(plan)
	if state.Version != transparentStateVersion || len(state.Targets) != 2 || !state.ARPActive {
		t.Fatalf("stateFromPlan = %+v", state)
	}
	if state.PhoneIP != "" || state.FirewallInputRule != nil || state.FirewallForwardRule != nil {
		t.Fatalf("stateFromPlan leaked legacy fields: %+v", state)
	}
	if len(state.FirewallInputRules) != 1 || len(state.FirewallForwardRules) != 1 {
		t.Fatalf("stateFromPlan firewall rules = %+v / %+v", state.FirewallInputRules, state.FirewallForwardRules)
	}

	noARP := stateFromPlan(&transparentPlan{
		ifaceName:  "eth9",
		ifaceMAC:   plan.ifaceMAC,
		targets:    []arpTarget{{IP: plan.targets[0].IP}},
		gatewayIP:  plan.gatewayIP,
		listenAddr: plan.listenAddr,
		listenPort: plan.listenPort,
	})
	if noARP.ARPActive {
		t.Fatalf("no-ARP state should not activate ARP: %+v", noARP)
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
	restoreTargetCount := 0
	restoreARP = func(st transparentState) error {
		restoreCalls++
		restoreTargetCount = len(stateTargets(st))
		return nil
	}
	inputRules, forwardRules := buildFirewallRules("eth9", []string{"198.51.100.23", "198.51.100.24"}, 8463)
	allRules := append(append([]firewallRule{}, inputRules...), forwardRules...)
	rulesPresent := make(map[string]bool, len(allRules))
	for _, rule := range allRules {
		rulesPresent[rule.Chain+" "+strings.Join(rule.Match, " ")] = true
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
		Version:      transparentStateVersion,
		Interface:    "eth9",
		InterfaceMAC: "02:00:00:00:00:01",
		Targets: []transparentTarget{
			{IP: "198.51.100.23", MAC: "02:00:00:00:00:02"},
			{IP: "198.51.100.24", MAC: "02:00:00:00:00:04"},
		},
		GatewayIP:             "198.51.100.1",
		GatewayMAC:            "02:00:00:00:00:03",
		ListenAddr:            "0.0.0.0:8463",
		ListenPort:            8463,
		TableName:             nftTableName,
		ARPActive:             true,
		FirewallInputRules:    inputRules,
		FirewallForwardRules:  forwardRules,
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
	if restoreTargetCount != 2 {
		t.Fatalf("restoreARP targets = %d, want 2", restoreTargetCount)
	}
	if len(rulesPresent) != 0 || iptablesDeletes != 4 {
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
	if iptablesDeletes != 4 {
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
	inputRules, forwardRules := buildFirewallRules("eth9", []string{"198.51.100.23", "198.51.100.24"}, 8463)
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
		Version:      transparentStateVersion,
		Interface:    "eth9",
		InterfaceMAC: "02:00:00:00:00:01",
		Targets: []transparentTarget{
			{IP: "198.51.100.23", MAC: "02:00:00:00:00:02"},
			{IP: "198.51.100.24", MAC: "02:00:00:00:00:04"},
		},
		GatewayIP:             "198.51.100.1",
		GatewayMAC:            "02:00:00:00:00:03",
		ListenAddr:            "0.0.0.0:8463",
		ListenPort:            8463,
		TableName:             nftTableName,
		ARPActive:             true,
		FirewallInputRules:    inputRules,
		FirewallForwardRules:  forwardRules,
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

func TestCleanupLegacyV1State(t *testing.T) {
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
	restoreTargetCount := 0
	restoreARP = func(st transparentState) error {
		restoreTargetCount = len(stateTargets(st))
		return nil
	}
	var deleted []string
	execCommand = func(name string, stdin []byte, args ...string) (string, error) {
		switch name {
		case "iptables":
			if len(args) >= 2 && args[1] == "-C" {
				return "", nil
			}
			if len(args) >= 2 && args[1] == "-D" {
				deleted = append(deleted, strings.Join(args, " "))
				return "", nil
			}
			t.Fatalf("unexpected iptables args: %v", args)
		case "nft":
			return "Error: Could not process rule: No such file or directory", errors.New("exit status 1")
		default:
			t.Fatalf("unexpected command: %s", name)
		}
		return "", nil
	}

	statePath := filepath.Join(t.TempDir(), "state.json")
	if err := os.WriteFile(statePath, []byte(legacyV1StateJSON+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	state, err := loadState(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := cleanupTransparentState(state, statePath); err != nil {
		t.Fatalf("cleanup legacy state: %v", err)
	}
	if restoreTargetCount != 1 {
		t.Fatalf("legacy restore targets = %d, want 1", restoreTargetCount)
	}
	if len(deleted) != 2 {
		t.Fatalf("legacy firewall deletes = %d, want 2: %v", len(deleted), deleted)
	}
	for _, command := range deleted {
		if !strings.Contains(command, "-s 198.51.100.23") {
			t.Fatalf("legacy firewall delete lost target scope: %s", command)
		}
	}
	if _, err := os.Stat(statePath); !os.IsNotExist(err) {
		t.Fatalf("legacy state file should be removed, stat err = %v", err)
	}
}
