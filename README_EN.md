# CPA Usage Statistics

## Jurten fork — CLIProxyAPI 8.1.29

Use a fresh `data_file`. The fork refuses legacy databases; it does not erase credentials from old files or backups. Protect the database: it contains its own random pseudonymization salt, not encrypted data. Account IDs, indexes and trace IDs are pseudonymous and stable within that database. Source, client keys, email filenames, failure bodies and response headers are not stored as usage fields. Keep secrets out of operator-defined provider and model labels.

The summary counts `requests` by parent trace within the selected range, with a new group after a ten-minute gap. Missing trace IDs count individually and increment `uncorrelated_attempts`. This is an estimate: trace collisions, long pauses and partial reporting windows can affect it. A request fails if all observed attempts fail, and counts as unpriced if any attempt lacks pricing. A cut stream can fail despite HTTP 200. Account and model counts are local to each group; do not add them to recover global request counts.

`upstream_attempts`, `failed_attempts`, latency, tokens and cost include individual attempts. Daily requests use the first observed attempt. API-key credentials absent from the OAuth inventory are not treated as deleted. The upstream releases linked below do not contain these changes.

CPA Usage Statistics is a native CLIProxyAPI (CPA) plugin that records token
usage per authentication file and reports estimated API cost in USD and CNY.
It does not change CPA Management Center itself and does not persist
Management Keys, OAuth tokens, or credential file contents.

## Highlights

- Per-auth-file, model, provider, and date usage reports.
- Exact input, output, reasoning, and cache token counts.
- USD/CNY reporting with configurable exchange rate and model pricing.
- Codex five-hour and weekly quota-window detection, including scheduled and early resets.
- The quota periods are identified from the reported window duration (`300`/`18000` for five hours and `10080`/`604800` for one week); `primary` and `secondary` are not treated as fixed period names.
- The account view shows each window's used percentage, equivalent USD/CNY amount, and estimated total quota independently.
- Account-oriented cycle cards with current usage percentage and estimated
  total capacity.
- Automatic price synchronization from `models.dev`, with manual overrides.
- Management Center dashboard with shared credentials and configurable refresh.
- Unified account view with enabled, disabled, and deleted tabs; each row exposes the current cycle and expandable historical details.
- BoltDB persistence with configurable retention.

## Compatibility

- CLIProxyAPI `v7.2.137` (ABI, Usage, Management, and plugin-store contract
  verified).
- Go 1.26+ with CGO enabled.
- Release binaries: Linux amd64/arm64, macOS amd64/arm64, and Windows amd64.
- Linux release builds use the same Debian bookworm toolchain family as the
  official CPA image and require glibc 2.34 or newer.

## Install from the CPA Plugin Store

Open CPA's plugin management page, refresh the official store, search for
**CPA Usage Statistics**, and install it. The store discovers the project from
the official registry while binaries are downloaded from this repository's
latest GitHub Release.

If the plugin is not visible yet, the store-maintainer pull request may still
be pending or CPA may be using a cached registry. Manual installation is
available from the [latest release](https://github.com/Oniokey/CPAUsageStatistics/releases/latest).

## Manual configuration

Enable the global CPA plugin system and the plugin in `config.yaml`:

```yaml
plugins:
  enabled: true
  dir: "plugins"
  configs:
    cpa-usage-statistics:
      enabled: true
      data_file: "./data/cpa-usage-statistics.db"
      cycle_tracking_enabled: true
      quota_poll_interval_seconds: 60
      usd_to_cny: 7.20
```

See [`examples/config.yaml`](examples/config.yaml) and the Chinese
[`README.md`](README.md) for the complete configuration and API reference.

## Build and test

```bash
make verify
go test -race ./...
go vet ./...
```

Linux artifacts can be built with Docker using `make linux`; the GitHub Release
workflow packages the store-compatible ZIP layout and `checksums.txt` for all
published platforms.

## Security

Please use GitHub's private vulnerability reporting flow. Never include a
Management Key, OAuth token, credential file, account identifier, or usage
database in a public issue. See [`SECURITY.md`](SECURITY.md).

## License

MIT. See [`LICENSE`](LICENSE).
