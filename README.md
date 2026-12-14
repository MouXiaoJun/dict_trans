# dict-trans

Maintenance scope: preserve the published API; focus on bug fixes, security and Go compatibility, with no planned API expansion.

[![Go Reference](https://pkg.go.dev/badge/github.com/MouXiaoJun/dict_trans.svg)](https://pkg.go.dev/github.com/MouXiaoJun/dict_trans)
[![Go Version](https://img.shields.io/badge/go-1.21+-00ADD8?style=flat-square&logo=go)](https://golang.org)
[![License](https://img.shields.io/badge/license-MIT-green.svg?style=flat-square)](LICENSE)
[![GitHub release](https://img.shields.io/github/release/MouXiaoJun/dict_trans.svg?style=flat-square)](https://github.com/MouXiaoJun/dict_trans/releases)
[![Go Report Card](https://goreportcard.com/badge/github.com/MouXiaoJun/dict_trans?style=flat-square)](https://goreportcard.com/report/github.com/MouXiaoJun/dict_trans)

[中文文档](README_zh.md)

Translate coded fields into display text with struct tags — `Status: "1"` becomes `StatusName: "Enabled"` — driven by in-memory dictionaries, enums, database dictionary tables, or your own translators. Zero dependencies (standard library only).

## Install

```bash
go get github.com/MouXiaoJun/dict_trans
```

## Quick start

```go
package main

import (
    "fmt"

    dict "github.com/MouXiaoJun/dict_trans"
)

type User struct {
    Sex     string `dict:"sex" dictField:"SexName"`
    SexName string
}

func main() {
    dict.RegisterDict("sex", map[string]string{"1": "Male", "2": "Female"})

    u := User{Sex: "1"}
    _ = dict.Translate(&u)
    fmt.Println(u.SexName) // Male
}
```

`Translate` accepts a pointer to a struct or to a slice of structs / struct pointers. Nested structs, struct pointers and slices are translated recursively; wrapper types (e.g. `Page`, `Result`) are unwrapped via registered `UnWrapper`s.

## Struct tags

| Tag | Source | Example |
| --- | --- | --- |
| `dict:"name"` | in-memory dictionary registered with `RegisterDict` | `Sex string \`dict:"sex" dictField:"SexName"\`` |
| `enum:"name"` | enum registered with `RegisterEnum` | `Status string \`enum:"deviceStatus" dictField:"StatusName"\`` |
| `translate:"name"` | custom `Translator` registered with `RegisterTranslator` | `ID string \`translate:"user" dictField:"Name"\`` |
| `db:"table=t,key=k,value=v"` | look up `v` from table `t` where `k = value`, via `RegisterDBTranslator` | `DeptID string \`db:"table=dept,key=id,value=name" dictField:"DeptName"\`` |
| `dictTable:"type"` | single dictionary table (`sys_dict`) via `RegisterDictTableTranslator` | `Sex string \`dictTable:"sex" dictField:"SexName"\`` |
| `dictTableTwo:"type"` | dictionary type table + data table via `RegisterDictTableTwoTranslator` | `Sex string \`dictTableTwo:"sex" dictField:"SexName"\`` |
| `dictField:"Field"` | target field (string) that receives the translated text; required with every tag above | |
| `mask:"format"` | mask a string field in place — `phone`/`idcard`/`bankcard`/`email`/`name`/`address`/`password`/`*`, or `"3,4"` to keep first 3 + last 4 runes | `Phone string \`mask:"phone"\`` |

Priority when several tags are present on one field: `translate` > `db` > `dictTableTwo` > `dictTable` > `enum` > `dict`.

## Data masking

`dict.Mask(&user)` masks string fields in place; structs, struct pointers, struct slices and top-level slices are recursed automatically. It composes with translation — translate first, then mask:

```go
type User struct {
	Name     string `mask:"name"`    // 张三 → 张*
	Phone    string `mask:"phone"`   // 13800138000 → 138****8000
	IDCard   string `mask:"idcard"`  // 110101199003071234 → 110101********1234
	Email    string `mask:"email"`   // zhangsan@example.com → z*******@example.com
	Password string `mask:"password"`
}

user := User{Name: "张三", Phone: "13800138000", Password: "secret"}
dict.Translate(&user)
dict.Mask(&user) // in place

users := []User{{Name: "李四"}}
dict.Mask(&users) // batch

dict.MaskOf(&user)       // generic entry
dict.RegisterMaskFormat("carplate", func(s string) string { /* custom */ })
```

Built-in formats: `phone` (3+4), `idcard` (6+4), `bankcard` (4+4), `email` (first char of local part), `name` (first char), `address` (first 6), `password` / `*` (all), and generic `"n,m"` keep form. All are rune-safe for Chinese text. `mask:"-"` skips a field; non-string fields are skipped.

Masking visits each typed struct object once per call, including cycles and shared children. Nil pointers are skipped; interface-typed fields (including `any` and `[]any` fields) are not dynamically traversed. Custom formats need not be idempotent. Do not mask the same object concurrently.

## Database-backed dictionaries

```go
db, _ := sql.Open("mysql", os.Getenv("DICT_TRANS_DSN"))

// single table: sys_dict(dict_type, dict_key, dict_value, status)
dict.RegisterDictTableTranslator(dict.CreateDictTableTranslatorFromDB(db, "sys_dict"))

// two tables: sys_dict_type + sys_dict_data (column names configurable via TableConfig)
dict.RegisterDictTableTwoTranslator(dict.CreateDictTableTwoTranslatorFromDB(db, "sys_dict_type", "sys_dict_data"))
```

Query results are cached in memory (`EnableDictTableCache`, `ClearDictTableCache`, and the `DB*` equivalents). See [examples/](examples/) for runnable programs.

The built-in SQL adapters use `?` placeholders, as in the MySQL examples; they do not rewrite SQL for every database dialect. Table/column names are trusted application configuration, not request input. For another backend, implement the existing translator interfaces. The caller owns the `sql.DB` lifecycle.

## Options, context and batching

`TranslateWith` takes functional options; `Translate` / `BatchTranslate` are thin wrappers over it.

```go
err := dict.TranslateWith(&rows,
    dict.WithContext(ctx),   // cancellation checked per struct; passed to translators implementing ContextTranslator
    dict.WithParallel(),     // worker pool for slices with >= 10 elements
    dict.WithoutPrefetch(),  // opt out of the DB prefetch below
)
```

Generic entrypoints move the pointer/slice checks to compile time: `dict.TranslateOf(&u)` (`*T`), `dict.BatchTranslateOf(items, true)` (`[]*T`).

**Batch lookup.** For slices with at least `Config.Performance.BatchQueryThreshold` (default 10) elements, database-backed fields (`db`, `dictTable`, `dictTableTwo`) are collected in one pass and fetched through one batch call per backend/group with uncached keys. The number of SQL statements inside that call depends on the backend. Backends opt in by implementing the optional interfaces:

| Backend | Optional interface | Enables |
| --- | --- | --- |
| `DBTranslator` | `DBContextTranslator`, `DBBatchTranslator` | ctx, batch |
| `DictTableTranslator` / `DictTableTwoTranslator` | `DictTableContextTranslator`, `DictTableBatchTranslator`, `DictTableLoader` | ctx, batch, preload |
| any `Translator` | `ContextTranslator` | receives `ctx` from `WithContext` |

`CreateDictTableTranslatorFromDB` / `CreateDictTableTwoTranslatorFromDB` already implement all of them (`QueryRowContext`, `IN` queries, full-dictionary load). A backend without batch support silently falls back to per-key lookups.

Batch results, including missing keys and empty display values, are retained only for the current translation call, including parallel filling. Missing/empty values leave destination fields unchanged and are not stored as persistent negative cache entries, so later calls can see newly created data. This per-call record also works with result caching disabled or a small cache capacity. `WithoutPrefetch()` disables batching and preserves per-key fallback. Batch errors are returned without caching partial results.

**Result cache.** The global configuration installed by `SetConfig` controls DB results, independently of a `Framework` instance's configuration. Results are cached per kind (`EnableDBCache`, `ClearDBCache`, `EnableDictTableCache`, ...):

- Both `Config.Cache.Enabled` and the relevant `Enable*Cache` switch must be true for persistent cache reads/writes. Disabling bypasses caching; it does not invalidate existing entries. Use `Clear*Cache` when re-enabling must start fresh.
- The default `MemoryCache` applies `Cache.TTL` (seconds; 0 means no expiration) and `Cache.MaxEntries` per kind (default 10000; <= 0 means unbounded). Changing TTL/capacity rebuilds that kind's local store on its next use. A supplied `CustomCache` receives TTL and controls its own capacity; setting `Cache.Type` alone does not connect Redis.
- Registration replaces the backend and its result-cache namespace atomically. Already-running queries may return their old backend's result, but cannot populate the new backend's cache. Cache keys use unambiguous length-prefixed components and a private registration namespace; their representation is not a public API and entries are not shared across process lifetimes/registrations.
- `ClearDBCache`, `ClearDictTableCache` and `ClearDictTableTwoCache` invalidate only their own namespace. They never call `CustomCache.Clear()` or delete application-owned/other-kind data. In external storage, obsolete namespace entries remain until that storage expires/evicts them: configure a positive TTL or an explicit reclamation policy. TTL 0 does **not** physically reclaim old external entries.

Compatibility: existing custom-cache keys become cold after this key-format change. The separate `Framework.ClearCache()` API still delegates to its configured cache's `Clear`; do not use that operation on a shared cache whose `Clear` flushes all data.

**Framework extras.** `NewFramework(cfg).Init()` preloads `cfg.Performance.PreloadDicts` through `DictTableLoader` (`fw.Preloaded(type, key)`), and `fw.GetMetrics()["translate"]` reports count / min / max / avg latency and error count for `fw.Translate`. `NewDictManager()` gives an isolated manager (own dictionaries, translators and config cache) for multi-tenant or test setups.

## Performance

Apple M5, `go test -bench . -benchmem`, sequential path with in-memory dictionaries (numbers move ±30% run to run on a loaded machine):

| Benchmark | v1.0.0 | current |
| --- | --- | --- |
| single struct, in-memory dict | 939 ns/op · 4 allocs | **~90–115 ns/op · 16 B · 1 alloc** |
| 1000-element slice, sequential | 966 µs/op · 3000 allocs | **~105–120 µs/op · 0 allocs** |
| 1000-element slice, parallel | 291 µs/op | **slower than sequential below ~4k elements**, faster above |
| nested struct | 1081 ns/op · 6 allocs | **~140–300 ns/op · 0 allocs** |

Parallelism only pays once the per-element cost is dominated by something other than reflection — database lookups, or very large slices. Because of that, `Config.Performance.ParallelThreshold` defaults to 4096 (it used to be 100, which made `TranslateBatch`'s default path **slower** than sequential for 100–5000 elements). Explicit `WithParallel()` / `BatchTranslate(items, true)` still always use the worker pool.

How it got there: per-type config cache with precomputed traversal steps (only nested or tagged fields are visited), pre-split tag names and target-field indexes, copy-on-write registries instead of RWMutex, lazy visited set for cycle safety, chunked worker dispatch with `MaxConcurrency`, and a two-phase prefetch that replaces N database round-trips with one `IN` query per group. To profile yourself:

```bash
go test -run xxx -bench 'BenchmarkTranslateBatch$' -cpuprofile cpu.out -o dict.test ./
go tool pprof -top -nodecount=20 dict.test cpu.out      # or: -http=:8080 for the flame graph
```

CI posts a `benchstat` comparison (base vs head) in every pull request's job summary; `go test -fuzz FuzzParseDBTag` fuzzes the tag parser and `go test -fuzz FuzzMask` the masking formats.

## Concurrency and limits

- `Translate` / `BatchTranslate` are safe for concurrent use. Registration (`RegisterDict`, `RegisterTranslator`, ...) is also safe to call concurrently with translation; the registry is copy-on-write, so register at startup — each call copies the small registry maps.
- Registering a translator invalidates the per-type configuration cache, so it takes effect for types that were already translated.
- Cyclic structures (self-referencing pointers, parent/child links) are handled: each pointer target is translated once per `Translate` call.
- Translation is best-effort: a missing dictionary, missing target field or non-string target is silently skipped, not an error. Errors come only from translators (e.g. database failures).
- Source fields must be `string` or integer kinds for every tag, including `dict:` (integers are looked up as their decimal string); target fields must be `string`.
- Do not mutate registered dictionary maps or configuration objects while they are in use. `GetConfig` returns an immutable snapshot and never nil; `SetConfig(nil)` restores defaults. Registering middlewares/plugins/factories publishes a new snapshot, so in-place edits of an already-set `*Config` are not picked up afterwards.
- `Mask` reports an error when a field carries a masking format but is not a string (e.g. `int`): a silently skipped field would leave the value in plaintext. `*string` fields are dereferenced and masked. Concurrent calls must not write the same output object; user-supplied translators and caches must provide their own concurrency safety.
- `WithParallel` / `BatchTranslate(..., true)`: every translated object is visited at most once per call, including a pointer that is both a nested pointer target and a top-level element (a shared visited set covers both paths). Parallel mode pays off for I/O-bound translators (database lookups) or slices above roughly 4k elements; for smaller in-memory batches the sequential path is faster — which is why `ParallelThreshold` is 4096.

### Instance isolation boundary

`NewDictManager()` isolates the *registry*, not the process. What is shared:

| Resource | Isolated per `DictManager`? |
| --- | --- |
| dictionaries (`RegisterDict`), custom translators, mask formats | ✅ isolated |
| enums (`RegisterEnum` / `EnumTranslator`) | ❌ package-global |
| DB / dictTable / dictTableTwo backends and their result caches | ❌ package-global (one per kind, namespace-isolated internally) |
| global config (`SetConfig`, cache settings, middlewares, plugins, factories) | ❌ package-global |
| `Framework` preload (`Framework.Preloaded`) and metrics | ✅ per `Framework` instance |

So multiple tenants inside one process share enums and database backends — register those per process, not per manager.

## Framework mode

`Framework` bundles an isolated `DictManager`, preload, strategy dispatch and metrics (`NewFramework`, `GetFramework`). Register dictionaries on that instance. `GetFramework` is created at package initialization; `SetConfig` does not rebuild it.

Concurrency controls are now wired: `Config.Performance.MaxConcurrency` caps the worker pool (0 = `GOMAXPROCS`), `BatchOptions.Concurrency` overrides it for one call, each worker gets at least 256 elements, and `TranslateWithOptions` honours `Parallel` and `SkipCache` (`SkipCache` bypasses the result cache for that call only). `ParallelThreshold` applies to `TranslateBatch`, while `WithParallel`/`BatchTranslate` keep the documented 10-element threshold. Still inert and documented as such: `Performance.DBPoolSize` (deprecated — set `SetMaxOpenConns` on your own `*sql.DB`), `TranslateOptions.BatchMode`, and `Framework.Translate` fields other than `Strategy`. Plugins are initialized by `Framework.Init`, but `Plugin.Execute` and registered translator factories are not invoked automatically. Middleware runs only through `TranslateWithOptions` (including the default Framework path), not plain `Translate`; it is call-level, not a populated field-by-field event stream. These compatibility hooks are not new feature commitments. See [docs/framework.md](docs/framework.md).

## Documentation

| 文档 | 内容 |
| --- | --- |
| [docs/architecture.md](docs/architecture.md) | 文件职责、依赖方向、初始化顺序、并发模型、新增代码放哪里 |
| [docs/framework.md](docs/framework.md) | Framework 模式（预加载、策略、中间件、监控）与执行边界 |
| [docs/performance.md](docs/performance.md) | 性能测量方法、实测快照与结论 |
| [docs/compatibility.md](docs/compatibility.md) | 兼容承诺、版本策略、发布验收清单、已记录的行为变更 |
| [docs/roadmap.md](docs/roadmap.md) | 非承诺的路线图与待评估事项 |
| [docs/architecture-assessment-v1.4.md](docs/architecture-assessment-v1.4.md) | v1.4.0 架构可行性评估：状态所有权、缺陷清单、目标架构、兼容性与迁移 |
| [docs/api-contract-v1.4.md](docs/api-contract-v1.4.md) | v1.4.0 公开 API 契约（设计稿：模式、构造、注册、配置、缓存、错误与并发语义） |
| [docs/migration-v1.4.md](docs/migration-v1.4.md) | v1.4.0 迁移指南（Legacy 零迁移 / Isolated 步骤与检查清单） |
| [docs/release-notes-v1.4.0.md](docs/release-notes-v1.4.0.md) | v1.4.0 发布说明（候选） |
| [docs/adr/](docs/adr/) | 架构决策记录（ADR） |

## License

[MIT](LICENSE)
