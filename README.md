# ArguTUI — a k9s-style terminal UI for Argo CD

![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)

ArguTUI lets you watch and operate Argo CD from the terminal the way k9s lets
you operate Kubernetes: a live, filterable table of applications, a resource
tree per application, diffs, logs, events, history/rollback, resource actions
and bulk sync — all keyboard driven and fast on installations with thousands
of applications and tens of thousands of resources.

```
Context: prod                 <enter> Resources   <s> Sync          <space> Mark        <1> out-of-sync    _                 _____ _ _
Server:  argocd.example.com   <d> Describe        <r> Refresh       <ctrl-space> Clear  <2> unhealthy     /_\  _ _ __ _ _  _|_   _| | |
User:    alice                <y> YAML            <R> Hard refresh  <o> Open in browser <3> syncing      / _ \| '_/ _' | || | | | | | |
Argo CD: v2.14.3              <D> Diff            <h> History       <w> Wide            <4> degraded    /_/ \_\_| \__, |\_,_| |_| |___|
Apps:    3001 ♥1498 ✖744 ↻429 <e> Events          <ctrl-d> Delete   <0> all             <:> Command                |___/        argocd
┌──────────────────────────────── Applications(prod)[251/3001] </proj:payments !h:healthy> ────────────────────────────────┐
│ NAME↑              PROJECT    SYNC        HEALTH        OPERATION REVISION DESTINATION            AUTO  AGE              │
│ payments-api       payments   ↻ OutOfSync ✖ Degraded    Error     4f1c2ab  in-cluster/payments    on     3m              │
│ payments-worker    payments   ✔ Synced    ◌ Progressing Running   4f1c2ab  in-cluster/payments    on    12s              │
└──────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────┘
 <applications>
```

## Features

- **k9s look and feel**: header with context info, auto-generated key hints and logo,
  breadcrumbs, flash messages, `:` command prompt with completion and history,
  `/` live filter, `esc` to go back, `?` for help.
- **Applications**: sync/health/operation/revision/destination/auto-sync/age columns,
  colour coded rows, sorting (`shift-N/P/Y/H/A`), quick filters (`0`–`5`), wide mode (`w`).
- **Powerful filters**: `payments !h:healthy proj:a,b label:team=x sync:outofsync auto:false repo:… cluster:… image:nginx`.
- **Resource tree** per application (Deployment → ReplicaSet → Pod …) with expand/collapse,
  flat mode, orphaned resources, pod info (status, restarts).
- **Inspect**: live YAML (`y`), live-vs-desired diff for a resource (`d`) or the whole app (`D`),
  describe (`d` on an app), Kubernetes events (`e`), streaming pod/workload logs (`l`) with
  autoscroll, timestamps, previous container, container picker and grep.
- **Operate**: sync with prune/dry-run/force/apply-only options, sync selected resources only,
  normal/hard refresh, terminate operation, toggle auto-sync, rollback from history, resource
  actions (e.g. `restart` a Deployment), delete resources or applications (cascade options).
- **Quality of life**: natural sorting (`app-2` before `app-10`), copy names to the clipboard (`c`, OSC 52),
  notifications when syncs finish, last context remembered, pods with restarts highlighted, optional mouse.
- **Bulk actions**: mark rows with `space` and sync/refresh/delete/terminate them in parallel.
- **More views**: projects, clusters, repositories, ApplicationSets, contexts (instances).
- **Live updates** through Argo CD watch streams (falls back to polling), coalesced redraws.
- **Auth**: API token, username/password, SSO (Dex or external OIDC, browser + PKCE).
  Sessions are cached in the OS keychain (file fallback); expired sessions trigger a new login.
- **Zero config for argocd CLI users**: contexts from `~/.config/argocd/config` and
  `ARGOCD_SERVER`/`ARGOCD_AUTH_TOKEN` are picked up automatically.
- **Safety**: global `--readonly` flag or per-instance `readOnly: true`; destructive actions ask for confirmation.
- **Performance**: virtual tables (only visible rows are rendered), reduced list payloads via
  field projection, indexed in-memory store. See [docs/PERFORMANCE.md](docs/PERFORMANCE.md).

## Installation

Download a binary from the [releases page](https://github.com/Jack200062/ArguTUI/releases):

```bash
VERSION=2.0.0   # see releases
OS=linux        # linux | darwin
ARCH=amd64      # amd64 | arm64
curl -L https://github.com/Jack200062/ArguTUI/releases/download/v${VERSION}/argutui_${VERSION}_${OS}_${ARCH}.tar.gz | tar xz argutui
sudo mv argutui /usr/local/bin/
```

Or build from source (Go 1.24+):

```bash
go install github.com/Jack200062/ArguTUI/v2/cmd/argocd-tui@latest   # installs "argocd-tui"
# or
git clone https://github.com/Jack200062/ArguTUI && cd ArguTUI && make build   # bin/argutui
```

## Quick start

If you already use the `argocd` CLI, just run `argutui` — your CLI contexts are imported.
Otherwise create `~/.config/argutui/config.yml`:

```yaml
instances:
  - name: prod
    url: https://argocd.example.com
    loginType: sso              # token | credentials | sso
  - name: lab
    url: https://localhost:8080
    token: $ARGOCD_AUTH_TOKEN   # "$VAR" reads an environment variable
    insecureSkipVerify: true
```

See [config/config.yml.example](config/config.yml.example) for all options and
[docs/USAGE.md](docs/USAGE.md) for the full guide ([на русском](docs/USAGE.ru.md)).

```text
argutui [flags]
  -c, --context string     instance to open
      --config string      config file (default ~/.config/argutui/config.yml, $CONFIG_PATH)
      --readonly           disable all mutating actions
      --command string     initial command, e.g. "apps health:degraded"
      --request-timeout    API request timeout (default 1m)
      --debug              verbose log (~/.local/state/argutui/argutui.log)
      --version
```

## Key bindings (most important)

| Key | Action | Key | Action |
|---|---|---|---|
| `:` | command (`apps`, `proj`, `clusters`, `repos`, `appsets`, `ctx`, `res <app>`, `q`) | `/` | filter |
| `enter` | open / expand | `esc` | back / clear filter |
| `s` | sync (dialog) | `r` / `R` | refresh / hard refresh |
| `d` | describe app / diff resource | `D` | diff whole app |
| `y` | YAML | `l` | logs |
| `e` | events | `h` | history & rollback |
| `x` | resource actions | `t` | terminate op (apps) / tree↔flat (resources) |
| `a` | toggle auto-sync | `ctrl-d` | delete |
| `space` | mark row | `ctrl-space` | clear marks |
| `o` | open in Argo CD web UI | `?` | help |

## Development

```bash
make test        # unit + UI tests (tcell simulation screen) with -race
make perf        # performance tests (10k apps, 50k resources)
make demo        # run against an in-memory fake Argo CD (2000 apps)
go run ./cmd/fakeargocd -apps 5000 -big 50000   # fake API server for manual testing
hack/kind-argocd.sh   # real Argo CD in kind + integration tests (go test -tags integration)
APPS=300 BIG_CONFIGMAPS=5000 hack/loadtest.sh   # load test data on that cluster (hack/loadtest.sh delete)
```

## License

MIT — see [LICENSE](LICENSE).
