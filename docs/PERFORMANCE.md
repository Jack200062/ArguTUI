# Performance

ArguTUI is designed for Argo CD installations with thousands of applications
and applications with tens of thousands of resources.

## Design

| Problem | Solution |
|---|---|
| Huge `GET /applications` payloads (status.resources, history of every app) | The list request uses Argo CD's `fields` projection and only asks for ~25 fields per app. Full objects are fetched only for the opened app. |
| Re-listing on every refresh | One list, then incremental updates from `/stream/applications` (watch). Reconnects resume from the last resourceVersion; polling is used only when streaming is broken. |
| Redraw storms on busy instances | Watch events update an in-memory indexed store; the UI re-renders at most every 400 ms and only when the store version changed. |
| Filtering/sorting 10k rows per keystroke | Every app keeps a pre-computed lower-cased search index and field values, so matching allocates nothing. Sorting is stable with a name tie-break, the cursor stays on the same app across updates. |
| Rendering 10k+ rows | Tables are virtual (`tview.TableContent`): cells are produced only for the visible rows. |
| Trees with 50k nodes | Trees larger than `ui.expandThreshold` open collapsed. Tree stream updates are coalesced, rebuilt at most once per second, and the interval grows to 10× the rebuild time for huge trees. The flat display order is pre-sorted once per rebuild. |
| Logs flooding | Lines are buffered off the UI goroutine, flushed per tick and capped at 20 000 lines. |
| Bulk actions on many apps | Parallel requests bounded to 8 in flight. |

## Results

Measured with `make perf` (`go test -run Perf ./internal/perf ./internal/ui`) against the in-memory
fake API server on a 4 vCPU Intel Xeon 2.1 GHz VM. HTTP times include JSON encoding on the fake
server side. Every test also asserts an upper limit, so regressions fail CI.

### Applications

| | 1 000 apps | 5 000 apps | 10 000 apps |
|---|---|---|---|
| list + decode over HTTP | 28 ms | 88 ms | 186 ms |
| build store index | 3 ms | 9 ms | 21 ms |
| heap used by the store | 3.5 MB | 15.7 MB | 31.6 MB |
| select all, sort by name | 0.4 ms | 1.9 ms | 4.4 ms |
| filter `app-0 !h:healthy proj:a,b`, sort by health | 0.6 ms | 4.6 ms | 10 ms |
| watch events applied | ~390k/s | ~500k/s | ~545k/s |

### Resource tree

| | 10 000 nodes | 50 000 nodes |
|---|---|---|
| GET app + resource tree over HTTP | 118 ms | 653 ms |
| build tree | 19 ms | 260 ms |
| flatten, all expanded | 1.3 ms | 8.8 ms |
| flatten, collapsed | 0.2 ms | 2.3 ms |
| filter `kind:pod web-1` (with ancestors) | 1.4 ms | 13 ms |
| flat list + filter | 1.1 ms | 14 ms |

### Rendering and end-to-end (simulated terminal 180×50)

| Scenario | Time |
|---|---|
| table frame with 100 000 rows | 11 ms |
| start → first render, 10 000 apps (includes generating the fake data) | ~1.0 s |
| typing a 9-character filter on 10k apps with 200 updates/s churn | 142 ms (incl. 135 ms of simulated typing delay) |
| sort 10k apps by health | 37 ms |
| jump to the bottom | 23 ms |
| open an application with 50 000 resources | 1.16 s |
| expand all 50 000 nodes | 25 ms |
| filter the 50 000-node tree | 341 ms (incl. typing delay) |

Benchmarks (`go test -bench . -benchmem ./internal/perf ./internal/model`):

```
BenchmarkListDecode5000   97 ms/op   30 MB/op   177k allocs/op
BenchmarkBuildTree20k     43 ms/op   20 MB/op   162k allocs/op
BenchmarkSelect10k        4.8 ms/op  82 KB/op   3 allocs/op
```

## Reproducing on a real cluster

`hack/kind-argocd.sh` creates a kind cluster with Argo CD; `go run ./cmd/fakeargocd -apps 10000 -big 50000`
starts a fake API server you can point ArguTUI at (`ARGOCD_SERVER=http://127.0.0.1:8088 argutui -c env`).
