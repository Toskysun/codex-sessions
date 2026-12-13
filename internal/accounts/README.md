# Local accounts

Manages imported Codex auth.json files, account labels, activation, undo and per-account usage snapshots. Manager uses the same explicit Codex home and application data directory as the session store. Import and listing are local; RefreshUsage queries ChatGPT's usage service, renewing expired credentials when a refresh token is present.

Credentials, switch snapshots and quota caches are sealed with Windows current-user DPAPI; only public Account metadata is returned to the web layer. Five-hour and weekly windows are identified by their duration, and missing data remains unknown. Failures preserve the last successful reading. Environment and Windows manual system proxies are supported. See [design](DESIGN.md) for persistence and network boundaries.

Validation: `go test ./internal/accounts` and `go test -race ./internal/accounts`. Tests use temporary directories, synthetic credentials and loopback HTTP servers, including token rotation, cancellation, quota caching and proxy rules. DPAPI tests require Windows.
