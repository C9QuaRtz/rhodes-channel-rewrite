# Security Policy

## Reporting a vulnerability

Please report security issues privately through this repository's
**Security → Report a vulnerability** form. Do not publish exploit details,
personal data, tokens, local certificates or device identifiers in a public
issue.

## Intended use

This project is a local research and interoperability toolkit. Use it only on
devices, accounts and networks that you own or are explicitly authorized to
test. Do not use it to intercept, modify or monitor traffic belonging to other
people.

The project does not grant rights to any game client, website, artwork,
trademark, account, service or third-party code. Users are responsible for
complying with applicable law, service terms and platform policies.

## iOS module warning

The two iOS proxy implementations (`ios-proxy-on-windows/` and
`ios-proxy-on-linux/`) reproduce behavior described in the public
CVE-2026-114015 advisory. They are dual-use security research code:

- Run it only on your own unpatched test device and a local network you
  control.
- Update affected devices when fixes are available.
- The Windows implementation is a manual HTTP proxy. Restrict the listener
  with a firewall, clear the Wi-Fi manual proxy setting, and stop the PC-side
  process immediately after testing.
- The Linux implementation requires root and temporarily changes ARP state,
  an independent nftables table, scoped iptables rules, and IPv4 sysctls for
  explicitly specified or interactively selected targets. Passing
  comma-separated `--phone-ip` values skips discovery; omitting it requires the
  interface to have a single IPv4 address (mask length at least `/23`), scans that
  subnet, and requires the operator to select one or more discovered devices in
  the terminal. It never auto-selects all devices. Every selected device is
  intercepted, so choose only devices you own or are authorized to test. Use it
  only on an isolated L2 network with IPv6 disabled, stop it with `Ctrl+C` (or run
  `--cleanup` via `runtime/start.sh` in a release bundle or
  `ios-proxy-on-linux/start.sh` from source after an abnormal exit), and verify that
  the `ip rhodes_arp` nft table, sysctls, and ARP state for all selected targets are
  restored.
- Compiled release bundles for both implementations may be subject to
  platform abuse or acceptable-use review.

## Local certificate lifecycle

- Root CA and server private keys are generated per installation and are
  never committed to this repository.
- On Windows, private material is stored under the current user's local
  application data directory. Remove the trusted CA with `uninstall-ca.cmd` after
  testing (`runtime/uninstall-ca.cmd` in a release bundle;
  `windows-proxy/uninstall-ca.cmd` from source).
- On Android, private material is written under the root-only proxy runtime
  directory and the CA is installed only for the active proxy session.
- On iOS (both implementations), the witness identity is generated in memory
  at startup. The Linux implementation stores only network rollback state
  (interface, selected target and gateway IP/MAC addresses, sysctls, and
  per-target scoped rule descriptions) in `/run/rhodes-arp-proxy/state.json`
  with root-only permissions; it does not store TLS private keys there.

Never share generated private keys, configuration files containing private
images, or proxy logs without reviewing them first. See
[docs/troubleshooting.md](docs/troubleshooting.md) for cleanup checks and a
pre-report redaction checklist.
