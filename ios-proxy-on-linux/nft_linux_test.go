//go:build linux

package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildNFTRules(t *testing.T) {
	rules := buildNFTRules("eth0", []string{"198.51.100.23"}, 8463)
	for _, wanted := range []string{
		"table ip rhodes_arp {",
		`iifname "eth0" ip saddr 198.51.100.23 tcp dport 443 redirect to :8463`,
		`iifname "eth0" ip saddr 198.51.100.23 udp dport 443 reject`,
		`iifname "eth0" tcp dport 8463 ip saddr != 198.51.100.23 drop`,
	} {
		if !strings.Contains(rules, wanted) {
			t.Fatalf("rules missing %q %s", wanted, rules)
		}
	}
	for _, forbidden := range []string{"flush ruleset", "0.0.0.0/0", "/24", "masquerade"} {
		if strings.Contains(strings.ToLower(rules), forbidden) {
			t.Fatalf("rules unexpectedly contain %q %s", forbidden, rules)
		}
	}
}

func TestBuildNFTRulesMultipleTargets(t *testing.T) {
	rules := buildNFTRules("eth0", []string{"198.51.100.24", "198.51.100.23", "198.51.100.23"}, 8463)
	for _, wanted := range []string{
		`iifname "eth0" ip saddr { 198.51.100.23, 198.51.100.24 } tcp dport 443 redirect to :8463`,
		`iifname "eth0" ip saddr { 198.51.100.23, 198.51.100.24 } udp dport 443 reject`,
		`iifname "eth0" tcp dport 8463 ip saddr != { 198.51.100.23, 198.51.100.24 } drop`,
	} {
		if !strings.Contains(rules, wanted) {
			t.Fatalf("rules missing %q %s", wanted, rules)
		}
	}
	for _, forbidden := range []string{"flush ruleset", "0.0.0.0/0", "/24", "/23", "masquerade"} {
		if strings.Contains(strings.ToLower(rules), forbidden) {
			t.Fatalf("rules unexpectedly contain %q %s", forbidden, rules)
		}
	}
}

func TestBuildNFTRulesEmptyTargetsFailsClosed(t *testing.T) {
	rules := buildNFTRules("eth0", nil, 8463)
	if rules != "table ip rhodes_arp {}\n" {
		t.Fatalf("empty targets should produce no match rules, got %q", rules)
	}
}

func TestBuildNFTRulesForMultipleInterfaces(t *testing.T) {
	rules := buildNFTRulesForInterfaces([]interfaceRuleTargets{
		{iface: "eth0", targets: []string{"198.51.100.24", "198.51.100.23", "198.51.100.23"}},
		{iface: "wlan0", targets: []string{"203.0.113.23"}},
	}, 8463)
	for _, wanted := range []string{
		"table ip rhodes_arp {",
		`iifname "eth0" ip saddr { 198.51.100.23, 198.51.100.24 } tcp dport 443 redirect to :8463`,
		`iifname "eth0" ip saddr { 198.51.100.23, 198.51.100.24 } udp dport 443 reject`,
		`iifname "eth0" tcp dport 8463 ip saddr != { 198.51.100.23, 198.51.100.24 } drop`,
		`iifname "wlan0" ip saddr 203.0.113.23 tcp dport 443 redirect to :8463`,
		`iifname "wlan0" ip saddr 203.0.113.23 udp dport 443 reject`,
		`iifname "wlan0" tcp dport 8463 ip saddr != 203.0.113.23 drop`,
	} {
		if !strings.Contains(rules, wanted) {
			t.Fatalf("rules missing %q\n%s", wanted, rules)
		}
	}
	if strings.Count(rules, "table ip rhodes_arp {") != 1 {
		t.Fatalf("expected exactly one nft table:\n%s", rules)
	}
	for _, forbidden := range []string{
		`iifname "eth0" ip saddr 203.0.113.23`,
		`iifname "wlan0" ip saddr 198.51.100.23`,
		`198.51.100.23, 198.51.100.24, 203.0.113.23`,
		"flush ruleset",
		"0.0.0.0/0",
		"masquerade",
	} {
		if strings.Contains(rules, forbidden) {
			t.Fatalf("rules unexpectedly contain %q\n%s", forbidden, rules)
		}
	}
}

func TestBuildNFTRulesForInterfacesSkipsInvalidEntries(t *testing.T) {
	rules := buildNFTRulesForInterfaces([]interfaceRuleTargets{
		{iface: "bad iface", targets: []string{"198.51.100.23"}},
		{iface: "eth0", targets: []string{"not-an-ip"}},
		{iface: "eth1", targets: []string{"203.0.113.23"}},
	}, 8463)
	if strings.Contains(rules, "eth0") || strings.Contains(rules, "bad iface") {
		t.Fatalf("invalid interface rules leaked into output:\n%s", rules)
	}
	if !strings.Contains(rules, `iifname "eth1" ip saddr 203.0.113.23 tcp dport 443 redirect to :8463`) {
		t.Fatalf("valid interface rule missing:\n%s", rules)
	}
	empty := buildNFTRulesForInterfaces([]interfaceRuleTargets{
		{iface: "eth0", targets: []string{"not-an-ip"}},
	}, 8463)
	if empty != "table ip rhodes_arp {}\n" {
		t.Fatalf("invalid entries should fail closed, got %q", empty)
	}
}

func TestBuildFirewallRules(t *testing.T) {
	input, forward := buildFirewallRules("eth0", []string{"198.51.100.23"}, 8463)
	if len(input) != 1 || len(forward) != 1 {
		t.Fatalf("rules = %d input, %d forward; want 1 each", len(input), len(forward))
	}
	inputArgs := strings.Join(input[0].insertArgs(), " ")
	wantInput := "-w -I INPUT 1 -i eth0 -s 198.51.100.23 -p tcp --dport 8463 -m comment --comment rhodes_arp_proxy -j ACCEPT"
	if inputArgs != wantInput {
		t.Fatalf("input rule = %q, want %q", inputArgs, wantInput)
	}
	forwardArgs := strings.Join(forward[0].insertArgs(), " ")
	wantForward := "-w -I FORWARD 1 -i eth0 -s 198.51.100.23 -m comment --comment rhodes_arp_proxy -j ACCEPT"
	if forwardArgs != wantForward {
		t.Fatalf("forward rule = %q, want %q", forwardArgs, wantForward)
	}
	for _, rule := range append(input, forward...) {
		for _, args := range [][]string{rule.checkArgs(), rule.deleteArgs()} {
			if strings.Contains(strings.Join(args, " "), "-F") {
				t.Fatalf("rule must not flush chains: %v", args)
			}
		}
	}
}

func TestBuildFirewallRulesMultipleTargets(t *testing.T) {
	input, forward := buildFirewallRules("eth0", []string{"198.51.100.24", "198.51.100.23", "198.51.100.24"}, 8463)
	if len(input) != 2 || len(forward) != 2 {
		t.Fatalf("rules = %d input, %d forward; want 2 each", len(input), len(forward))
	}
	wantInput := []string{
		"-w -I INPUT 1 -i eth0 -s 198.51.100.23 -p tcp --dport 8463 -m comment --comment rhodes_arp_proxy -j ACCEPT",
		"-w -I INPUT 1 -i eth0 -s 198.51.100.24 -p tcp --dport 8463 -m comment --comment rhodes_arp_proxy -j ACCEPT",
	}
	wantForward := []string{
		"-w -I FORWARD 1 -i eth0 -s 198.51.100.23 -m comment --comment rhodes_arp_proxy -j ACCEPT",
		"-w -I FORWARD 1 -i eth0 -s 198.51.100.24 -m comment --comment rhodes_arp_proxy -j ACCEPT",
	}
	for i := range wantInput {
		if got := strings.Join(input[i].insertArgs(), " "); got != wantInput[i] {
			t.Fatalf("input[%d] = %q, want %q", i, got, wantInput[i])
		}
		if got := strings.Join(forward[i].insertArgs(), " "); got != wantForward[i] {
			t.Fatalf("forward[%d] = %q, want %q", i, got, wantForward[i])
		}
	}
}

func TestDeleteNFTTableIdempotent(t *testing.T) {
	oldExec := execCommand
	defer func() { execCommand = oldExec }()
	present := true
	calls := 0
	execCommand = func(name string, stdin []byte, args ...string) (string, error) {
		calls++
		if name != "nft" || stdin != nil {
			t.Fatalf("unexpected command %s stdin=%v", name, stdin)
		}
		switch strings.Join(args, " ") {
		case "list table ip rhodes_arp":
			if present {
				return "", nil
			}
			return "Error: Could not process rule: No such file or directory", errors.New("exit status 1")
		case "delete table ip rhodes_arp":
			if present {
				present = false
				return "", nil
			}
			return "Error: Could not process rule: No such file or directory", errors.New("exit status 1")
		default:
			t.Fatalf("unexpected nft args: %v", args)
			return "", nil
		}
	}
	if err := deleteNFTTable(); err != nil {
		t.Fatalf("first deleteNFTTable: %v", err)
	}
	if err := deleteNFTTable(); err != nil {
		t.Fatalf("second deleteNFTTable: %v", err)
	}
	if present {
		t.Fatal("nft table was not deleted")
	}
	if calls != 3 {
		t.Fatalf("nft calls = %d, want 3 (list, delete, list)", calls)
	}
}

func TestValidateNFTRulesUsesCheckMode(t *testing.T) {
	oldExec := execCommand
	defer func() { execCommand = oldExec }()
	var sawStdin string
	execCommand = func(name string, stdin []byte, args ...string) (string, error) {
		if name != "nft" {
			t.Fatalf("name = %s", name)
		}
		sawStdin = string(stdin)
		if strings.Join(args, " ") != "-c -f -" {
			t.Fatalf("args = %v", args)
		}
		return "", nil
	}
	if err := validateNFTRules("table ip rhodes_arp {}\n"); err != nil {
		t.Fatal(err)
	}
	if sawStdin != "table ip rhodes_arp {}\n" {
		t.Fatalf("stdin = %q", sawStdin)
	}
}

func TestApplyFirewallRulesScoped(t *testing.T) {
	oldExec := execCommand
	oldLook := lookPath
	defer func() {
		execCommand = oldExec
		lookPath = oldLook
	}()
	lookPath = func(name string) (string, error) { return "/usr/sbin/" + name, nil }
	var inserted []string
	execCommand = func(name string, stdin []byte, args ...string) (string, error) {
		if name != "iptables" {
			t.Fatalf("unexpected command %s", name)
		}
		action := ""
		if len(args) > 1 {
			action = args[1]
		}
		switch action {
		case "-C":
			return "iptables: Bad rule (does a matching rule exist in that chain?).", errors.New("exit status 1")
		case "-I":
			inserted = append(inserted, strings.Join(args, " "))
			return "", nil
		default:
			t.Fatalf("unexpected iptables args: %v", args)
			return "", nil
		}
	}
	input, forward := buildFirewallRules("eth0", []string{"198.51.100.23", "198.51.100.24"}, 8463)
	if err := applyFirewallRules(input, forward); err != nil {
		t.Fatal(err)
	}
	if len(inserted) != 4 {
		t.Fatalf("inserted %d rules, want 4: %v", len(inserted), inserted)
	}
	for i, target := range []string{"198.51.100.23", "198.51.100.24"} {
		inputRule := inserted[i*2]
		forwardRule := inserted[i*2+1]
		if !strings.Contains(inputRule, "-I INPUT 1 -i eth0 -s "+target+" -p tcp --dport 8463") {
			t.Fatalf("unexpected input rule for %s: %s", target, inputRule)
		}
		if !strings.Contains(forwardRule, "-I FORWARD 1 -i eth0 -s "+target) {
			t.Fatalf("unexpected forward rule for %s: %s", target, forwardRule)
		}
	}
}

func TestApplySysctlsMultiInterface(t *testing.T) {
	oldRoot := procSysRoot
	procSysRoot = t.TempDir()
	defer func() { procSysRoot = oldRoot }()
	files := map[string]string{
		sysctlIPForwardPath():                 "0",
		sysctlAllSendRedirectsPath():          "1",
		sysctlIfaceSendRedirectsPath("eth9"):  "1",
		sysctlIfaceSendRedirectsPath("wlan0"): "1",
	}
	for path, value := range files {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(value+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	plan := &transparentPlan{
		interfaces: []transparentInterfacePlan{
			{ifaceName: "eth9"},
			{ifaceName: "wlan0"},
		},
	}
	if err := applySysctls(plan); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{
		sysctlIPForwardPath():                 "1",
		sysctlAllSendRedirectsPath():          "0",
		sysctlIfaceSendRedirectsPath("eth9"):  "0",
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
}

func TestRestoreSysctlsMultiInterface(t *testing.T) {
	oldRoot := procSysRoot
	procSysRoot = t.TempDir()
	defer func() { procSysRoot = oldRoot }()
	files := map[string]string{
		sysctlIPForwardPath():                 "1",
		sysctlAllSendRedirectsPath():          "0",
		sysctlIfaceSendRedirectsPath("eth9"):  "0",
		sysctlIfaceSendRedirectsPath("wlan0"): "1",
	}
	for path, value := range files {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(value+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	state := transparentState{
		Version: transparentStateVersion,
		Interfaces: []transparentInterfaceState{
			{Interface: "eth9", OldIfaceSendRedirects: "1"},
			{Interface: "wlan0", OldIfaceSendRedirects: "0"},
		},
		OldIPForward:        "0",
		OldAllSendRedirects: "1",
	}
	if err := restoreSysctls(state); err != nil {
		t.Fatal(err)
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

	legacy := transparentState{
		Interface:             "eth9",
		OldIfaceSendRedirects: "1",
	}
	writeSysctlFixture(t, map[string]string{
		sysctlIfaceSendRedirectsPath("eth9"): "0",
	})
	if err := restoreSysctls(legacy); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(sysctlIfaceSendRedirectsPath("eth9"))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(data)); got != "1" {
		t.Fatalf("legacy eth9 send_redirects = %q, want 1", got)
	}
}
