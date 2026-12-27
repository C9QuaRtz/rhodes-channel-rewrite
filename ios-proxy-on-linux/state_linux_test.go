//go:build linux

package main

import (
	"encoding/json"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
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

const legacyV2StateJSON = `{
  "version": 2,
  "interface": "eth9",
  "interfaceMac": "02:00:00:00:00:01",
  "targets": [
    {"ip": "198.51.100.23", "mac": "02:00:00:00:00:02"},
    {"ip": "198.51.100.24", "mac": "02:00:00:00:00:04"}
  ],
  "gatewayIp": "198.51.100.1",
  "gatewayMac": "02:00:00:00:00:03",
  "listenAddr": "0.0.0.0:8463",
  "listenPort": 8463,
  "tableName": "rhodes_arp",
  "arpActive": true,
  "firewallInputRules": [
    {"chain": "INPUT", "match": ["-i", "eth9", "-s", "198.51.100.23", "-j", "ACCEPT"]},
    {"chain": "INPUT", "match": ["-i", "eth9", "-s", "198.51.100.24", "-j", "ACCEPT"]}
  ],
  "firewallForwardRules": [
    {"chain": "FORWARD", "match": ["-i", "eth9", "-s", "198.51.100.23", "-j", "ACCEPT"]},
    {"chain": "FORWARD", "match": ["-i", "eth9", "-s", "198.51.100.24", "-j", "ACCEPT"]}
  ],
  "oldIpForward": "1",
  "oldAllSendRedirects": "1",
  "oldIfaceSendRedirects": "1"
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

func TestSaveLoadMultiInterfaceStatePermissions(t *testing.T) {
	dir := t.TempDir()
	stateDir := filepath.Join(dir, "nested")
	statePath := filepath.Join(stateDir, "state.json")
	want := transparentState{
		Version: transparentStateVersion,
		Interfaces: []transparentInterfaceState{
			{
				Interface:    "eth9",
				InterfaceMAC: "02:00:00:00:00:01",
				Targets: []transparentTarget{
					{IP: "198.51.100.23", MAC: "02:00:00:00:00:02"},
					{IP: "198.51.100.24", MAC: "02:00:00:00:00:04"},
				},
				GatewayIP:  "198.51.100.1",
				GatewayMAC: "02:00:00:00:00:03",
				ARPActive:  true,
				FirewallInputRules: []firewallRule{
					{Chain: "INPUT", Match: []string{"-i", "eth9", "-s", "198.51.100.23", "-j", "ACCEPT"}},
					{Chain: "INPUT", Match: []string{"-i", "eth9", "-s", "198.51.100.24", "-j", "ACCEPT"}},
				},
				FirewallForwardRules: []firewallRule{
					{Chain: "FORWARD", Match: []string{"-i", "eth9", "-s", "198.51.100.23", "-j", "ACCEPT"}},
					{Chain: "FORWARD", Match: []string{"-i", "eth9", "-s", "198.51.100.24", "-j", "ACCEPT"}},
				},
				OldIfaceSendRedirects: "1",
			},
			{
				Interface:    "wlan0",
				InterfaceMAC: "02:00:00:00:00:11",
				Targets: []transparentTarget{
					{IP: "203.0.113.23", MAC: "02:00:00:00:00:12"},
				},
				GatewayIP:  "203.0.113.1",
				GatewayMAC: "02:00:00:00:00:13",
				ARPActive:  true,
				FirewallInputRules: []firewallRule{
					{Chain: "INPUT", Match: []string{"-i", "wlan0", "-s", "203.0.113.23", "-j", "ACCEPT"}},
				},
				FirewallForwardRules: []firewallRule{
					{Chain: "FORWARD", Match: []string{"-i", "wlan0", "-s", "203.0.113.23", "-j", "ACCEPT"}},
				},
				OldIfaceSendRedirects: "0",
			},
		},
		ListenAddr:          "0.0.0.0:8463",
		ListenPort:          8463,
		TableName:           nftTableName,
		OldIPForward:        "1",
		OldAllSendRedirects: "0",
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
	var document map[string]any
	if err := json.Unmarshal(raw, &document); err != nil {
		t.Fatalf("unmarshal raw state: %v", err)
	}
	for _, legacyKey := range []string{
		"interface", "interfaceMac", "targets", "phoneIp", "phoneMac",
		"gatewayIp", "gatewayMac", "arpActive",
		"firewallInputRules", "firewallForwardRules",
		"firewallInputRule", "firewallForwardRule", "oldIfaceSendRedirects",
	} {
		if _, exists := document[legacyKey]; exists {
			t.Fatalf("v3 state unexpectedly contains legacy top-level key %q\n%s", legacyKey, raw)
		}
	}
	if _, exists := document["interfaces"]; !exists {
		t.Fatalf("v3 state is missing interfaces:\n%s", raw)
	}

	got, err := loadState(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("loaded state = %+v\nwant = %+v", got, want)
	}
}

func TestLoadLegacyStates(t *testing.T) {
	cases := []struct {
		name        string
		raw         string
		version     int
		targetCount int
		inputCount  int
		forwardCnt  int
	}{
		{
			name:        "v1",
			raw:         legacyV1StateJSON,
			version:     legacyTransparentStateVersion,
			targetCount: 1,
			inputCount:  1,
			forwardCnt:  1,
		},
		{
			name:        "v2",
			raw:         legacyV2StateJSON,
			version:     legacyMultiTargetStateVersion,
			targetCount: 2,
			inputCount:  2,
			forwardCnt:  2,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			statePath := filepath.Join(t.TempDir(), "state.json")
			if err := os.WriteFile(statePath, []byte(tc.raw+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			got, err := loadState(statePath)
			if err != nil {
				t.Fatalf("loadState: %v", err)
			}
			if got.Version != tc.version {
				t.Fatalf("version = %d, want %d", got.Version, tc.version)
			}
			links := stateInterfaceStates(got)
			if len(links) != 1 || links[0].Interface != "eth9" {
				t.Fatalf("legacy links = %+v", links)
			}
			if len(links[0].Targets) != tc.targetCount {
				t.Fatalf("legacy targets = %+v", links[0].Targets)
			}
			if len(links[0].FirewallInputRules) != tc.inputCount ||
				len(links[0].FirewallForwardRules) != tc.forwardCnt {
				t.Fatalf("legacy firewall rules = %+v / %+v",
					links[0].FirewallInputRules, links[0].FirewallForwardRules)
			}
			if links[0].FirewallInputRules[0].Chain != "INPUT" ||
				links[0].FirewallForwardRules[0].Chain != "FORWARD" {
				t.Fatalf("legacy chains = %+v / %+v",
					links[0].FirewallInputRules[0], links[0].FirewallForwardRules[0])
			}
			if tc.version == legacyMultiTargetStateVersion {
				if links[0].OldIfaceSendRedirects != "1" || got.OldAllSendRedirects != "1" {
					t.Fatalf("legacy v2 redirects = %q / %q",
						links[0].OldIfaceSendRedirects, got.OldAllSendRedirects)
				}
			}
		})
	}
}

func TestLoadStateRejectsInvalidStates(t *testing.T) {
	cases := map[string]string{
		"unsupported version":  `{"version":4,"interfaces":[{"interface":"eth9","targets":[{"ip":"198.51.100.23"}]}]}`,
		"v3 missing ifaces":    `{"version":3,"listenAddr":"0.0.0.0:8463"}`,
		"v3 empty ifaces":      `{"version":3,"interfaces":[],"listenAddr":"0.0.0.0:8463"}`,
		"v3 missing iface":     `{"version":3,"interfaces":[{"targets":[{"ip":"198.51.100.23"}]}]}`,
		"v3 unsafe iface":      `{"version":3,"interfaces":[{"interface":"../etc","targets":[{"ip":"198.51.100.23"}]}]}`,
		"v3 missing targets":   `{"version":3,"interfaces":[{"interface":"eth9"}]}`,
		"v3 invalid target ip": `{"version":3,"interfaces":[{"interface":"eth9","targets":[{"ip":"not-an-ip"}]}]}`,
		"v3 invalid gateway":   `{"version":3,"interfaces":[{"interface":"eth9","gatewayIp":"bad","targets":[{"ip":"198.51.100.23"}]}]}`,
		"v3 duplicate iface":   `{"version":3,"interfaces":[{"interface":"eth9","targets":[{"ip":"198.51.100.23"}]},{"interface":"eth9","targets":[{"ip":"198.51.100.24"}]}]}`,
		"v2 missing targets":   `{"version":2,"interface":"eth9"}`,
		"v2 missing interface": `{"version":2,"targets":[{"ip":"198.51.100.23"}]}`,
		"v2 invalid target ip": `{"version":2,"interface":"eth9","targets":[{"ip":"not-an-ip"}]}`,
		"v1 missing phone":     `{"version":1,"interface":"eth9"}`,
		"v1 invalid phone":     `{"version":1,"interface":"eth9","phoneIp":"bad"}`,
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

func TestStateFromMultiInterfacePlan(t *testing.T) {
	plan := &transparentPlan{
		interfaces: []transparentInterfacePlan{
			{
				ifaceName: "eth9",
				ifaceMAC:  []byte{0x02, 0x00, 0x00, 0x00, 0x00, 0x01},
				targets: []arpTarget{
					{IP: netip.MustParseAddr("198.51.100.23"), MAC: []byte{0x02, 0x00, 0x00, 0x00, 0x00, 0x02}},
					{IP: netip.MustParseAddr("198.51.100.24"), MAC: []byte{0x02, 0x00, 0x00, 0x00, 0x00, 0x04}},
				},
				gatewayIP:             netip.MustParseAddr("198.51.100.1"),
				gatewayMAC:            []byte{0x02, 0x00, 0x00, 0x00, 0x00, 0x03},
				oldIfaceSendRedirects: "1",
				firewallInput: []firewallRule{
					{Chain: "INPUT", Match: []string{"-i", "eth9", "-s", "198.51.100.23"}},
				},
				firewallForward: []firewallRule{
					{Chain: "FORWARD", Match: []string{"-i", "eth9", "-s", "198.51.100.23"}},
				},
			},
			{
				ifaceName: "wlan0",
				ifaceMAC:  []byte{0x02, 0x00, 0x00, 0x00, 0x00, 0x11},
				targets: []arpTarget{
					{IP: netip.MustParseAddr("203.0.113.23"), MAC: []byte{0x02, 0x00, 0x00, 0x00, 0x00, 0x12}},
				},
				gatewayIP:             netip.MustParseAddr("203.0.113.1"),
				gatewayMAC:            []byte{0x02, 0x00, 0x00, 0x00, 0x00, 0x13},
				oldIfaceSendRedirects: "0",
				firewallInput: []firewallRule{
					{Chain: "INPUT", Match: []string{"-i", "wlan0", "-s", "203.0.113.23"}},
				},
				firewallForward: []firewallRule{
					{Chain: "FORWARD", Match: []string{"-i", "wlan0", "-s", "203.0.113.23"}},
				},
			},
		},
		listenAddr:          "0.0.0.0:8463",
		listenPort:          8463,
		oldIPForward:        "0",
		oldAllSendRedirects: "1",
	}
	state := stateFromPlan(plan)
	if state.Version != transparentStateVersion || len(state.Interfaces) != 2 {
		t.Fatalf("stateFromPlan = %+v", state)
	}
	if state.Interface != "" || state.InterfaceMAC != "" || state.Targets != nil ||
		state.PhoneIP != "" || state.ARPActive || state.FirewallInputRule != nil ||
		state.FirewallForwardRule != nil || state.OldIfaceSendRedirects != "" {
		t.Fatalf("stateFromPlan leaked legacy top-level fields: %+v", state)
	}
	if state.OldIPForward != "0" || state.OldAllSendRedirects != "1" ||
		state.ListenPort != 8463 || state.TableName != nftTableName {
		t.Fatalf("stateFromPlan global fields unexpected: %+v", state)
	}
	if !state.Interfaces[0].ARPActive || !state.Interfaces[1].ARPActive {
		t.Fatalf("stateFromPlan interfaces should be ARP active: %+v", state.Interfaces)
	}
	if len(state.Interfaces[0].Targets) != 2 || len(state.Interfaces[1].Targets) != 1 {
		t.Fatalf("stateFromPlan targets = %+v", state.Interfaces)
	}
	if state.Interfaces[0].OldIfaceSendRedirects != "1" || state.Interfaces[1].OldIfaceSendRedirects != "0" {
		t.Fatalf("stateFromPlan per-interface redirects = %+v", state.Interfaces)
	}
	if len(state.Interfaces[0].FirewallInputRules) != 1 || len(state.Interfaces[1].FirewallForwardRules) != 1 {
		t.Fatalf("stateFromPlan per-interface firewall rules = %+v", state.Interfaces)
	}

	mixed := stateFromPlan(&transparentPlan{
		interfaces: []transparentInterfacePlan{
			plan.interfaces[0],
			{
				ifaceName: "wlan0",
				ifaceMAC:  plan.interfaces[1].ifaceMAC,
				targets:   []arpTarget{{IP: plan.interfaces[1].targets[0].IP}},
				gatewayIP: plan.interfaces[1].gatewayIP,
			},
		},
		listenAddr: plan.listenAddr,
		listenPort: plan.listenPort,
	})
	if !mixed.Interfaces[0].ARPActive {
		t.Fatalf("fully resolved interface should be ARP active: %+v", mixed.Interfaces[0])
	}
	if mixed.Interfaces[1].ARPActive {
		t.Fatalf("interface without gateway/target MACs should not be ARP active: %+v", mixed.Interfaces[1])
	}
}

func TestCleanupMultiInterfaceStateRestoresAndIsIdempotent(t *testing.T) {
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
		sysctlIPForwardPath():                 "0",
		sysctlAllSendRedirectsPath():          "1",
		sysctlIfaceSendRedirectsPath("eth9"):  "1",
		sysctlIfaceSendRedirectsPath("wlan0"): "0",
	})
	lookPath = func(name string) (string, error) { return "/usr/sbin/" + name, nil }
	restoreLinks := 0
	restoreTargets := 0
	restoreARP = func(st transparentState) error {
		restoreLinks = 0
		restoreTargets = 0
		for _, link := range stateInterfaceStates(st) {
			if link.ARPActive {
				restoreLinks++
				restoreTargets += len(link.Targets)
			}
		}
		return nil
	}
	ethInput, ethForward := buildFirewallRules("eth9", []string{"198.51.100.23", "198.51.100.24"}, 8463)
	wlanInput, wlanForward := buildFirewallRules("wlan0", []string{"203.0.113.23"}, 8463)
	allRules := make([]firewallRule, 0, len(ethInput)+len(ethForward)+len(wlanInput)+len(wlanForward))
	allRules = append(allRules, ethInput...)
	allRules = append(allRules, ethForward...)
	allRules = append(allRules, wlanInput...)
	allRules = append(allRules, wlanForward...)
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
		Version: transparentStateVersion,
		Interfaces: []transparentInterfaceState{
			{
				Interface:    "eth9",
				InterfaceMAC: "02:00:00:00:00:01",
				Targets: []transparentTarget{
					{IP: "198.51.100.23", MAC: "02:00:00:00:00:02"},
					{IP: "198.51.100.24", MAC: "02:00:00:00:00:04"},
				},
				GatewayIP:             "198.51.100.1",
				GatewayMAC:            "02:00:00:00:00:03",
				ARPActive:             true,
				FirewallInputRules:    ethInput,
				FirewallForwardRules:  ethForward,
				OldIfaceSendRedirects: "1",
			},
			{
				Interface:    "wlan0",
				InterfaceMAC: "02:00:00:00:00:11",
				Targets: []transparentTarget{
					{IP: "203.0.113.23", MAC: "02:00:00:00:00:12"},
				},
				GatewayIP:             "203.0.113.1",
				GatewayMAC:            "02:00:00:00:00:13",
				ARPActive:             true,
				FirewallInputRules:    wlanInput,
				FirewallForwardRules:  wlanForward,
				OldIfaceSendRedirects: "0",
			},
		},
		ListenAddr:          "0.0.0.0:8463",
		ListenPort:          8463,
		TableName:           nftTableName,
		OldIPForward:        "0",
		OldAllSendRedirects: "1",
	}
	if err := saveState(statePath, state); err != nil {
		t.Fatal(err)
	}
	writeSysctlFixture(t, map[string]string{
		sysctlIPForwardPath():                 "1",
		sysctlAllSendRedirectsPath():          "0",
		sysctlIfaceSendRedirectsPath("eth9"):  "0",
		sysctlIfaceSendRedirectsPath("wlan0"): "0",
	})

	if err := cleanupTransparentState(state, statePath); err != nil {
		t.Fatalf("first cleanup: %v", err)
	}
	if restoreLinks != 2 || restoreTargets != 3 {
		t.Fatalf("restoreARP links=%d targets=%d, want 2/3", restoreLinks, restoreTargets)
	}
	if len(rulesPresent) != 0 || iptablesDeletes != 6 {
		t.Fatalf("firewall rules remaining=%v deletes=%d, want 6 deletes", rulesPresent, iptablesDeletes)
	}
	if nftPresent {
		t.Fatal("nft table still present after cleanup")
	}
	for path, want := range map[string]string{
		sysctlIPForwardPath():                 "0",
		sysctlAllSendRedirectsPath():          "1",
		sysctlIfaceSendRedirectsPath("eth9"):  "1",
		sysctlIfaceSendRedirectsPath("wlan0"): "0",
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
	if iptablesDeletes != 6 {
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
	inputRules, forwardRules := buildFirewallRules("eth9", []string{"198.51.100.23"}, 8463)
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
		Version: transparentStateVersion,
		Interfaces: []transparentInterfaceState{
			{
				Interface:             "eth9",
				InterfaceMAC:          "02:00:00:00:00:01",
				Targets:               []transparentTarget{{IP: "198.51.100.23", MAC: "02:00:00:00:00:02"}},
				GatewayIP:             "198.51.100.1",
				GatewayMAC:            "02:00:00:00:00:03",
				ARPActive:             true,
				FirewallInputRules:    inputRules,
				FirewallForwardRules:  forwardRules,
				OldIfaceSendRedirects: "1",
			},
		},
		ListenAddr:          "0.0.0.0:8463",
		ListenPort:          8463,
		TableName:           nftTableName,
		OldIPForward:        "0",
		OldAllSendRedirects: "1",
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

func TestCleanupLegacyStateFiles(t *testing.T) {
	cases := []struct {
		name           string
		raw            string
		wantTargets    int
		wantInputDel   int
		wantForwardDel int
	}{
		{
			name:           "v1",
			raw:            legacyV1StateJSON,
			wantTargets:    1,
			wantInputDel:   1,
			wantForwardDel: 1,
		},
		{
			name:           "v2",
			raw:            legacyV2StateJSON,
			wantTargets:    2,
			wantInputDel:   2,
			wantForwardDel: 2,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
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
				restoreTargetCount = 0
				for _, link := range stateInterfaceStates(st) {
					restoreTargetCount += len(link.Targets)
				}
				return nil
			}
			var deletedInput, deletedForward []string
			execCommand = func(name string, stdin []byte, args ...string) (string, error) {
				switch name {
				case "iptables":
					if len(args) >= 2 && args[1] == "-C" {
						return "", nil
					}
					if len(args) >= 2 && args[1] == "-D" {
						command := strings.Join(args, " ")
						if len(args) > 2 && args[2] == "INPUT" {
							deletedInput = append(deletedInput, command)
						} else if len(args) > 2 && args[2] == "FORWARD" {
							deletedForward = append(deletedForward, command)
						}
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
			if err := os.WriteFile(statePath, []byte(tc.raw+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			state, err := loadState(statePath)
			if err != nil {
				t.Fatal(err)
			}
			if err := cleanupTransparentState(state, statePath); err != nil {
				t.Fatalf("cleanup legacy state: %v", err)
			}
			if restoreTargetCount != tc.wantTargets {
				t.Fatalf("legacy restore targets = %d, want %d", restoreTargetCount, tc.wantTargets)
			}
			if len(deletedInput) != tc.wantInputDel || len(deletedForward) != tc.wantForwardDel {
				t.Fatalf("legacy firewall deletes = %d input, %d forward; want %d/%d",
					len(deletedInput), len(deletedForward), tc.wantInputDel, tc.wantForwardDel)
			}
			for _, command := range append(deletedInput, deletedForward...) {
				if !strings.Contains(command, "-i eth9 -s 198.51.100.2") {
					t.Fatalf("legacy firewall delete lost scope: %s", command)
				}
			}
			if _, err := os.Stat(statePath); !os.IsNotExist(err) {
				t.Fatalf("legacy state file should be removed, stat err = %v", err)
			}
		})
	}
}
