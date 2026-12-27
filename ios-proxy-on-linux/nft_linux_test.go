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
	rules := buildNFTRules("eth0", "198.51.100.23", 8463)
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

func TestBuildFirewallRules(t *testing.T) {
	input, forward := buildFirewallRules("eth0", "198.51.100.23", 8463)
	inputArgs := strings.Join(input.insertArgs(), " ")
	wantInput := "-w -I INPUT 1 -i eth0 -s 198.51.100.23 -p tcp --dport 8463 -m comment --comment rhodes_arp_proxy -j ACCEPT"
	if inputArgs != wantInput {
		t.Fatalf("input rule = %q, want %q", inputArgs, wantInput)
	}
	forwardArgs := strings.Join(forward.insertArgs(), " ")
	wantForward := "-w -I FORWARD 1 -i eth0 -s 198.51.100.23 -m comment --comment rhodes_arp_proxy -j ACCEPT"
	if forwardArgs != wantForward {
		t.Fatalf("forward rule = %q, want %q", forwardArgs, wantForward)
	}
	for _, rule := range []firewallRule{input, forward} {
		for _, args := range [][]string{rule.checkArgs(), rule.deleteArgs()} {
			if strings.Contains(strings.Join(args, " "), "-F") {
				t.Fatalf("rule must not flush chains: %v", args)
			}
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
	input, forward := buildFirewallRules("eth0", "198.51.100.23", 8463)
	if err := applyFirewallRules(input, forward); err != nil {
		t.Fatal(err)
	}
	if len(inserted) != 2 {
		t.Fatalf("inserted %d rules, want 2: %v", len(inserted), inserted)
	}
	if !strings.Contains(inserted[0], "-I INPUT 1 -i eth0 -s 198.51.100.23 -p tcp --dport 8463") {
		t.Fatalf("unexpected input rule: %s", inserted[0])
	}
	if !strings.Contains(inserted[1], "-I FORWARD 1 -i eth0 -s 198.51.100.23") {
		t.Fatalf("unexpected forward rule: %s", inserted[1])
	}
}

func TestRestoreSysctls(t *testing.T) {
	oldRoot := procSysRoot
	procSysRoot = t.TempDir()
	defer func() { procSysRoot = oldRoot }()
	files := map[string]string{
		sysctlIPForwardPath():                "1",
		sysctlAllSendRedirectsPath():         "0",
		sysctlIfaceSendRedirectsPath("eth9"): "0",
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
		Interface:             "eth9",
		OldIPForward:          "0",
		OldAllSendRedirects:   "1",
		OldIfaceSendRedirects: "1",
	}
	if err := restoreSysctls(state); err != nil {
		t.Fatal(err)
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
}
