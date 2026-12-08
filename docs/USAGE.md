# ArguTUI user guide

(Russian version: [USAGE.ru.md](USAGE.ru.md))

## Connecting

ArguTUI collects Argo CD instances ("contexts") from, in order: `--config`/`CONFIG_PATH`,
`~/.config/argutui/config.yml` (legacy `config/config.yml`), `ARGOCD_SERVER`/`ARGOCD_AUTH_TOKEN`
and the argocd CLI config (`~/.config/argocd/config`, current context first). Pick one with `-c NAME`,
`defaultInstance` in the config, or the contexts screen (`:ctx`).

Login types: `token` (static API token, `$VAR` reads an env variable), `credentials` (login form;
the session token is cached in the OS keychain or a 0600 file on headless systems, the password is never
stored) and `sso` (browser, Dex or external OIDC with PKCE, callback on `localhost:8085`; the refresh
token is cached). `:logout` forgets a cached session.

Per instance options: `insecureSkipVerify`, `grpcWebRootPath` (Argo CD served under a path prefix),
`headers` (extra HTTP headers) and `readOnly`. UI options live under `ui:` — see
[config.yml.example](../config/config.yml.example).

## Screens and commands

| Command | Screen |
|---|---|
| `:apps [filter]` | applications (default) |
| `:res <app>` | resource tree of an application |
| `:proj`, `:clusters`, `:repos`, `:appsets` | projects, clusters, repositories, ApplicationSets (enter → apps) |
| `:ctx [name]` | Argo CD instances |
| `:logout`, `:help`, `:q` | forget session, help, quit |

`tab` completes, `↑/↓` browse command history.

## Filter language

Space separated terms are AND-ed; comma separated values are OR-ed; matching is case-insensitive
prefix for fields and substring for free text; `!` negates.

`text`, `!text`, `health:`/`h:`, `sync:`/`s:`, `project:`/`proj:`/`p:`, `namespace:`/`ns:`, `cluster:`/`dest:`,
`label:`/`l:` (`key` or `key=value`), `repo:`, `auto:true|false`, `phase:`, `image:`, `kind:`/`k:`, `name:`/`n:`.

Quick filters on the application list: `0` all, `1` out-of-sync, `2` unhealthy, `3` syncing, `4` degraded/missing,
`5` manual sync.

## Keys

Global: `:` command, `/` filter, `?` help, `esc` back/clear filter, `q` back (quit on the first screen), `ctrl-c` quit.

Applications: `enter` resources, `d` describe, `y` YAML, `D` diff, `s` sync, `r`/`R` refresh/hard refresh,
`h` history/rollback, `e` events, `t` terminate operation, `a` toggle auto-sync, `ctrl-d` delete,
`space`/`ctrl-space` mark/unmark, `o` open in the web UI, `w` wide columns, `c` copy name (OSC 52), `ctrl-r` reload, `shift-N/P/Y/H/A` sort.

Resources: `enter`/`→`/`←` expand/collapse, `E`/`C` expand/collapse all, `t` tree/flat, `o` orphaned,
`y` YAML, `d` diff, `D` app diff, `l` logs, `e` events, `x` actions (e.g. restart), `s` sync (marked resources only
when some are marked), `r`/`R` refresh, `h` history, `i` app info, `ctrl-d` delete resource.

Logs: `s` autoscroll, `w` wrap, `t` timestamps, `p` previous container, `c` container, `x` clear, `/` grep,
`ctrl-r` reconnect. Workloads (Deployment, StatefulSet, …) stream the logs of all their pods.

Text views: `/` search with highlighting, `n`/`N` next/previous match, `w` wrap, `ctrl-r` reload.

## Bulk actions

Mark applications with `space` and press `s`, `r`, `R`, `t`, `a` or `ctrl-d`: the action runs for all
marked applications with up to 8 parallel requests and a summary is shown in the flash bar.
When a sync started from ArguTUI finishes, a notification shows its result.

## Read-only mode

`--readonly` or `readOnly: true` disables sync, delete, rollback, terminate, auto-sync and resource actions.
The header shows `[RO]`.

## Troubleshooting

- Log file: `~/.local/state/argutui/argutui.log` (`--debug` for verbose output).
- `Sync: polling` in the header means the watch stream is unavailable (a proxy buffers streaming
  responses); data is refreshed every `ui.refreshRate`.
- SSO needs port 8085 free; the login URL is shown in a dialog if no browser opens.
