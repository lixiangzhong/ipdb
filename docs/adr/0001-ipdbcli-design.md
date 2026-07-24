# 0001 Dual-Mode CLI IP Lookup Tool (ipdbcli)

We decided to build `cmd/ipdbcli` as a dual-mode IP lookup CLI supporting both stream-pipe matching (`cat ip.txt | ipdbcli`) and direct argument lookups (`ipdbcli 8.8.8.8`). Database files are auto-discovered from `-db` flag, `IPDB_FILE` environment variable, or fallback to the built-in embedded IPDB binary dataset (`//go:embed default.ipdb`), with automatic format detection for `.ipdb` and `.csv`.

## Context & Trade-offs
- Stream matching uses regex extraction combined with `netip.ParseAddr()` verification to avoid false positive matches on invalid IP patterns (such as version numbers).
- In stream mode, lookup results are appended inline as `IP(Region)` filtering out empty fields, and `(未知)` for unmapped IPs.
- In argument mode, lookups output `IP: Region` or JSON formatted output when `-json` is specified.
- Interactive TTY without args prints help and exits immediately to prevent blocking standard input.
