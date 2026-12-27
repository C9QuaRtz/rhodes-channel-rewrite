package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"strings"

	"rhodes.local/iosproxy"
	"rhodes.local/postsrewrite"
)

var logger = log.New(os.Stdout, "[linux-arp-proxy] ", log.LstdFlags|log.Lmicroseconds)

func logf(format string, args ...any) {
	logger.Printf(format, args...)
}

type transparentOptions struct {
	Interfaces string
	PhoneIPs   string
	GatewayIP  string
	ListenAddr string
	StateFile  string
	NoARP      bool
	DryRun     bool
}

func main() {
	ifaceFlag := flag.String("iface", "", "comma-separated network interfaces toward the test devices; if omitted, list interfaces and prompt for multi-select")
	phoneIPFlag := flag.String("phone-ip", "", "optional comma-separated target IPv4 addresses; if omitted, scan the selected interfaces and prompt for multi-select")
	gatewayIPFlag := flag.String("gateway", "", "gateway IPv4 for a single selected interface (default: inferred per interface)")
	listenAddr := flag.String("addr", "0.0.0.0:8463", "transparent listener address; use 0.0.0.0:port with multiple interfaces")
	configPath := flag.String("config", "rhodes-posts.json", "rhodes-posts.json path (required)")
	validateConfig := flag.String("validate-config", "", "validate a rhodes-posts config JSON and exit")
	targetsFlag := flag.String("targets", postsrewrite.DefaultTargetHost, "comma-separated SNI targets to intercept; other SNI values are passed through")
	control := flag.Bool("control", false, "emit a parseable test certificate instead of the malformed witness leaf (local testing only)")
	insecureUpstream := flag.Bool("insecure-upstream", false, "skip TLS verification on the proxy-to-origin leg")
	noARP := flag.Bool("no-arp", false, "skip ARP spoofing and neighbor MAC resolution")
	dryRun := flag.Bool("dry-run", false, "print the resolved plan and rules without changing system state")
	cleanup := flag.Bool("cleanup", false, "restore state left by a previous run")
	stateFileFlag := flag.String("state-file", "", "state file path (default /run/rhodes-arp-proxy/state.json)")
	flag.Parse()

	if strings.TrimSpace(*validateConfig) != "" {
		summary, err := postsrewrite.ValidateConfigFile(strings.TrimSpace(*validateConfig))
		if err != nil {
			fmt.Fprintf(os.Stderr, "配置无效：%v\n", err)
			os.Exit(2)
		}
		fmt.Printf(
			"配置有效：共 %d 条帖子（插入 %d · 按索引替换 %d · 按 ID 替换 %d）· 资源 %d · officialIndex %d\n",
			summary.Posts,
			summary.Insert,
			summary.Replace,
			summary.ReplaceByID,
			summary.Assets,
			summary.OfficialIndex,
		)
		return
	}

	opts := transparentOptions{
		Interfaces: strings.TrimSpace(*ifaceFlag),
		PhoneIPs:   strings.TrimSpace(*phoneIPFlag),
		GatewayIP:  strings.TrimSpace(*gatewayIPFlag),
		ListenAddr: strings.TrimSpace(*listenAddr),
		StateFile:  strings.TrimSpace(*stateFileFlag),
		NoARP:      *noARP,
		DryRun:     *dryRun,
	}
	if *cleanup {
		if err := cleanupTransparent(opts); err != nil {
			logf("cleanup: %v", err)
			os.Exit(1)
		}
		return
	}

	targets, targetOrder, err := iosproxy.ParseTargets(*targetsFlag)
	if err != nil {
		logf("invalid -targets: %v", err)
		os.Exit(2)
	}
	store, err := postsrewrite.NewRewriterStore(postsrewrite.RewriterOptions{
		TargetHost: targetOrder[0],
		ConfigPath: strings.TrimSpace(*configPath),
		Logger:     logger,
	})
	if err != nil {
		logf("load config: %v", err)
		os.Exit(1)
	}
	identity, err := iosproxy.NewWitnessIdentity(*control)
	if err != nil {
		logf("create witness identity: %v", err)
		os.Exit(1)
	}
	if *control {
		logf("WARNING: -control is for local testing only; the iPhone will reject this certificate")
	}

	server := &iosproxy.Server{
		Identity:    identity,
		Origins:     iosproxy.NewOriginChainCache(),
		Targets:     targets,
		TargetOrder: targetOrder,
		Rewriter:    store,
		Transport:   iosproxy.NewTransport(*insecureUpstream),
		Logger:      logger,
	}
	if err := runTransparent(server, opts); err != nil {
		logf("transparent: %v", err)
		os.Exit(1)
	}
}
