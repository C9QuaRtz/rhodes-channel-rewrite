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

The iOS proxy reproduces behavior described in the public CVE-2026-114015
advisory. It is dual-use security research code:

- Run it only on your own unpatched test device and a local network you
  control.
- Update affected devices when fixes are available.
- Keep the Wi-Fi proxy disabled and stop the PC-side proxy immediately after
  testing.
- Executable releases of this module may be subject to platform abuse or
  acceptable-use review.

## Local certificate lifecycle

- Root CA and server private keys are generated per installation and are
  never committed to this repository.
- On Windows, private material is stored under the current user's local
  application data directory. Remove the trusted CA with
  `windows-proxy/uninstall-ca.cmd` after testing.
- On Android, private material is written under the root-only proxy runtime
  directory and the CA is installed only for the active proxy session.
- On iOS, the witness identity is generated in memory at startup.

Never share generated private keys, configuration files containing private
images, or proxy logs without reviewing them first.
