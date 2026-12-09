# Changelog

All notable changes to this project are documented here. The project follows
[Semantic Versioning](https://semver.org).

## [2.1.3] - 2026-12-09

### Fixed
- Arrow keys move between fields and buttons in dialogs (sync, delete, login, …).
- Logo lines are aligned (figlet "small" font, fixed width).

### Added
- `hack/loadtest.sh` + Helm chart: hundreds of applications and an application with
  thousands of resources on a real Argo CD (kind).

## [2.1.2] - 2026-12-09

### Fixed
- Application list on Argo CD 2.14: the server silently ignored nested `fields` paths such as
  `items.spec.project`, so project, repository and destination were empty until a watch update.
  Whole `spec`/`status.*` sub-objects are requested now, and the client falls back to an
  unprojected list if required fields are still missing. Found by the integration tests on kind.

## [2.1.1] - 2026-12-09

### Fixed
- Release workflow: performance tests no longer run under the race detector, which made
  the v2.0.0/v2.1.0 release builds fail before publishing binaries.

## [2.1.0] - 2026-12-09

### Added
- Notification when a sync started from ArguTUI finishes (succeeded / failed).
- `c` copies the application or resource name to the clipboard (OSC 52, works over SSH).
- `ctrl-r` reloads the application list.
- The last used context is opened on startup when several are configured.
- `ui.mouse` option.
- Pods with restarts or non-running containers are highlighted even when healthy;
  the resource view title shows the number of application conditions.

### Changed
- Natural sort order for application and resource names.

## [2.0.0] - 2026-12-09

Complete rewrite with a k9s style interface.

### Breaking changes
- Key bindings follow k9s conventions: `s` sync (with options dialog), `ctrl-d` delete,
  `esc` back, `shift-<letter>` sort, `space` mark. See `?` in the app.
- Go module path is now `github.com/Jack200062/ArguTUI/v2`.
- Default config location is `~/.config/argutui/config.yml` (the old `config/config.yml`
  and `CONFIG_PATH` still work).
- The implicit OAuth grant was dropped; SSO uses authorization code + PKCE.
- Credentials login no longer stores the password; the session token is cached instead.

### Added
- Header with context information and key hints, breadcrumbs, flash messages, `:` commands
  with completion and history, live `/` filter with a field query language, quick filters.
- Views: resource tree, live YAML, diff (resource and application), describe, events,
  streaming logs (pods and workloads), history with rollback, projects, clusters,
  repositories, ApplicationSets, contexts, help.
- Actions: sync options (prune, dry-run, force, apply-only, selected resources), hard refresh,
  terminate operation, toggle auto-sync, resource actions (restart …), delete resource,
  cascade/background delete, open in web UI, bulk actions on marked rows.
- Live updates via Argo CD watch streams with polling fallback.
- argocd CLI config and `ARGOCD_SERVER`/`ARGOCD_AUTH_TOKEN` import, read-only mode,
  custom headers, gRPC-web root path, `$ENV` tokens, file logging.
- Fake Argo CD API server (`cmd/fakeargocd`), UI tests on a simulated terminal,
  performance tests, integration tests and `hack/kind-argocd.sh`.

### Changed
- Replaced the Argo CD Go module with a small REST client (no Kubernetes dependency
  tree, ~15 MB binary; list
  payloads reduced with field projection).
- Logs go to `~/.local/state/argutui/argutui.log` instead of the terminal.

### Performance
- Virtual tables and an indexed store: 10k applications and 50k-resource trees stay
  interactive (see docs/PERFORMANCE.md).

## [1.1.0]
- OAuth/SSO and credentials login, UI updates.

## [1.0.0]
- First release.
