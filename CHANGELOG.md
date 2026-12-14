# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.0.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [1.4.0] - 2026-12-13

### Added

- **P1 运行时绑定与配置所有权**（`isolated.go` / `runtime.go`）：
  - `NewIsolatedManager(ManagerOptions) (*DictManager, error)`：隔离模式的构造入口。
  - `ManagerOptions{Config *Config}`：配置在构造时结构化复制；`nil` 表示使用默认配置副本。
  - `DictManager` 增加内部 runtime 绑定状态（模式 + 实例配置），零值实例不再被视为合法实例。
  - 实例方法 `SetConfig(*Config) error` / `GetConfig() *Config`：Isolated 下互为独立快照
    （`GetConfig` 返回副本）；Legacy 下与包级配置语义一致。
  - 导出哨兵错误 `ErrInvalidConfig` / `ErrInvalidRegistration`，具体错误以 `%w` 包装，支持 `errors.Is`。
  - 配置校验（构造期与实例级 `SetConfig` 共用）：负 TTL / 负阈值 / 负并发 / nil 中间件 / nil 插件 /
    空或 nil 工厂 / typed nil `CustomCache` 一律报错；`MaxEntries <= 0` 仍为"不限容量"。
  - 实例配置真正被消费：`BatchQueryThreshold`、`ParallelThreshold`、`MaxConcurrency` 与**中间件**
    的读取走所属 manager 的配置视图。`Plugins` / `PreloadDicts` 的消费在 `Framework.Init`，
    属于 P3，本阶段**未接入**。
  - `m.GetConfig()` 在 Legacy 与 Isolated 下都返回**结构化副本**（改返回值不影响运行时或全局）；
    仅旧包级 `GetConfig` 保持历史引用语义。
- `tests/audit/p1_runtime_test.go`：构造、校验矩阵（8 条非法 + 4 条合法边界）、配置隔离、
  Legacy 对照、实例配置被消费、并发 `SetConfig`/`GetConfig`。

### Notes

- 本阶段**不改变 Legacy 行为**，也不改变既有公开 API 签名；新增 6 条公开声明（见契约 §13）。
- 枚举 / DB 后端 / 结果缓存 / 解包器的实例化属 P2；`Framework` 相关属 P3。

### Added — P2 完整实例隔离

- 枚举：`Isolated` 拥有实例级 `EnumTranslator`；`enum:` 标签通过所属实例解析。
- DB 后端：三类 `lookupManager`（`db` / `dictTable` / `dictTableTwo`）按实例绑定；
  `db:` / `dictTable:` / `dictTableTwo:` 标签、批量预取、`SkipCache` 全部走所属实例的后端。
- 结果缓存：缓存策略（TTL / 容量 / 开关 / `CustomCache`）从**所属实例的配置**读取，
  与后端快照同代；`Isolated.SetConfig` 后保守换代次（三类缓存全部失效），保证在途旧请求
  不会把旧结果写入新代次。
- 字典 map 所有权：`Isolated` 的 `RegisterDict` 复制传入 map、`GetDict` 返回副本；
  `RegisterEnum` 同样复制。Legacy 保持历史引用语义（行为不变）。
- 解包器：新增实例级 `RegisterUnWrapper`，**始终作用于所属 Manager**（解包器本就是实例级状态）。
- 新增 11 个实例级方法（`RegisterEnum` / `RegisterDBTranslator` / `RegisterDictTableTranslator` /
  `RegisterDictTableTwoTranslator` / `RegisterUnWrapper` / `Enable{DBCache,DictTableCache,DictTableTwoCache}` /
  `Clear{DBCache,DictTableCache,DictTableTwoCache}`），P1 的 6 项 + P2 的 11 项 = 17 项，
  均在契约 §13 的 20 项清单内。
- `tests/audit/p2_isolation_test.go`：枚举 / 后端 / 缓存 / map 所有权 / 解包器隔离、
  未注册后端不回落全局、共享 `CustomCache` 的键与清理隔离、注册校验（nil / typed nil / 空名）、
  配置变更代次（在途请求与换代次交叉）、`SkipCache` 与批量预取走实例后端。
- `bench_test.go` 新增 Isolated 双路径基准（`BenchmarkIsolatedTranslateSingle/Batch`）。

### Added — P3 Framework 兼容接入

- `NewFrameworkWithManager(*DictManager) (*Framework, error)`：组合已有 manager（通常是 Isolated），
  **拒绝 nil 与未初始化零值**，禁止隐式回落 Legacy；不接受第二份 Config。
- `(*Framework).Manager()`：返回组合的原始实例。
- `(*Framework).Preload(dictTypes ...string) error`：走**所属 manager 的字典表后端**；
  成功覆盖快照、失败保留旧快照、多字典依次加载（失败即返回，此前成功的保留）；
  Isolated 会复制 `LoadDict` 返回的 map 再发布快照。**不新增** ClearPreload / 异步 / 定时刷新。
- `Init()`：`NewFramework(cfg)` 仍用构造配置（历史行为）；`NewFrameworkWithManager` 读
  **所属 manager 的配置快照**（Plugins / PreloadDicts），因此没有第二份翻译期配置。
  `Plugin.Init` 收到 `Custom` 的**副本**，插件无法修改内部配置。
- `ClearCache()`：Isolated → 只做本实例结果缓存命名空间失效，**不调用**共享存储的 `Clear()`；
  Legacy（两种入口）→ 保持历史语义。
- 预加载错误区分两种情形：`... translator not registered` 与
  `... does not support preload (implement DictTableLoader)`。
- `tests/audit/p3_framework_test.go`：构造校验、Init 读 manager 配置、插件拿到 Custom 副本、
  快照所有权（后端改数据不影响已发布快照）、失败保留旧快照、不支持预加载的两种错误、
  ClearCache 作用域（Isolated 不触共享存储 / Legacy 清空）、命名默认策略 + 指标一次。

### Added — P5 发布候选

- `docs/migration-v1.4.md`（迁移指南）、`docs/release-notes-v1.4.0.md`（发布说明草稿）、
  `docs/p5-release-candidate-report.md`（发布候选验收报告）。
- `examples/isolated/`：多租户隔离示例（两个实例互不干扰、包级注册不污染、Framework 组合、
  拒绝 nil/零值 manager）。
- `docs/compatibility.md` 增加**性能门禁规则**（三方对照 / 分组采样 / 重测规则 / 未验证口径）
  与**隔离契约**（作用域、缓存清理边界、TTL=0 生命周期）。

### Notes（P2）

- `Isolated` 的实例级 `Enable*`/`Clear*` 只影响本实例；Legacy 下它们等价包级操作
  （后端是进程级共享的），godoc 已逐条写明。
- 共享同一个 `CustomCache` 时，实例级 `Clear*` 只切换本实例的代次，**不调用**存储的 `Clear()`；
  但 `TTL = 0` 时旧代次的条目不会自然过期——这是外部缓存的生命周期边界，本轮不引入后台清理。
- `Plugins` / `PreloadDicts` 的消费仍在 `Framework.Init`（P3）。

## [1.3.4] - 2026-12-13

> 注：`v1.3.4` tag 指向 `66e80bc`，该提交内的本标题仍为 `Unreleased`（发布后才补日期）。
> 已发布版本**不改写 tag / 不移动 tag**——Go module proxy 与 checksum 数据库按 tag 内容与提交哈希
> 校验，移动 tag 会破坏 `go get` 校验、影响已拉取的项目。此处与 Release 页面均已加注说明。

### Fixed

- **解包器注册与翻译并发会 data race**（D1）：`RegisterUnWrapper` 原实现是普通 slice append，
  与 `Translate` 的遍历共享同一 slice。现在解包器注册表改为写时复制（`atomic.Pointer`），
  与包文档 "all functions are safe for concurrent use" 的承诺一致；读路径一次原子 Load。
- **`StrategyManager` 无并发保护**（D4）：`Framework.Strategies` 是公开字段，注册与读取并发会
  data race。现在读走 `RLock`、注册/设置默认走 `Lock`。
- **持锁调用用户代码（锁重入风险，D4 同类）**：`StrategyManager.RegisterStrategy` 原实现在锁内调用
  `strategy.Name()`、`RegisterTranslatorFactory` 在配置锁内调用 `factory.Type()`、
  `PreloadManager.Preload` 在锁内执行 `loader`（通常是数据库查询）。现在三者都改为**先在锁外
  取得用户实现的返回值 / 执行回调**，再持锁更新内部状态，避免自死锁与长时间持锁。
- **`DefaultTranslateStrategy` 绕过所属 Framework 的 manager**（D5）：命名默认策略原先直接调用
  `defaultManager`，导致"在 Framework 上注册的字典/翻译器 + 命名策略"翻译为空。现在
  `Framework.Translate` 解析到内置默认策略时，走与该 Framework 普通翻译**完全相同的那次调用**，
  因此 `Parallel` / `SkipCache` / `Metadata` / 中间件 / 错误传播全部保持一致，指标仍只记一次。
  自定义策略的扩展语义不变。

### Added

- `tests/audit`：架构评估的行为特征化测试与并发回归测试（默认 CI 执行）；
  `risk_test.go` 用 `//go:build auditrace` 归档"违反契约用法"的别名风险探针。
- `tools/apibaseline`：`go/ast` + `go/types` 的公开 API 基线工具与 v1.3.3 基线文件。

### Notes

- 无公开 API 变更（`apibaseline` 对 v1.3.3 基线 0 行差异）。
- 行为变化仅一处：D5 修复使"Framework + 命名默认策略"从"返回空结果"变为"正确翻译"，
  属于缺陷修复，依赖旧行为的调用方需要复核。

## [1.3.3] - 2026-12-13

### Changed

- 工程结构治理（**无公开 API、无行为变更**）：`dict.go`/`backend.go`/`optimizer.go`/`config.go`/`mask.go`
  按职责拆成 19 个文件 + `doc.go`（切分由脚本按顶层声明块搬运，并做了「旧块集合 == 新块集合」的
  逐字节校验：155 个源码块、171 个测试块，缺失 0、多出 0）。
- 测试命名治理：`dict_fix_test.go`→`translate_regression_test.go`、`backend_safety_test.go`→
  `cache_safety_test.go`、`leak_test.go`→`goroutine_leak_test.go`、`stress_test.go`→
  `testing_helpers_test.go` + `bench_test.go` + `concurrency_test.go` + `scale_test.go`。
- 文档归位：`FRAMEWORK.md`→`docs/framework.md`、`PERFORMANCE_ANALYSIS.md`→`docs/performance.md`；
  新增 `docs/architecture.md`、`docs/compatibility.md`、`docs/roadmap.md`、
  `docs/adr/0001-stay-single-package.md`。

### Notes

- 保持单 Package 的决策与依据见 ADR 0001（缺少明确依赖边界、收益不足；
  不是“跨包必然损失内联/逃逸分析”——Go 1.20 起支持跨包内联）。

## [1.3.2] - 2026-12-13

### Fixed

- **并行批量翻译会并发写同一对象**：顶层指针元素不记 visited，当同一对象"既是某元素的嵌套指针子节点、又是另一个顶层元素"时，两个 worker 会同时写它的字段（`go test -race` 可复现）。现在顶层指针元素也进共享 visited 集，每次调用的每个对象最多翻译一次；README 里"顶层重复指针需调用方去重"的限制随之取消。
- **`GetConfig` / 配置注册的数据竞争**：`RegisterMiddleware` / `RegisterPlugin` / `RegisterTranslatorFactory` 曾在锁内原地 append 切片，而遍历方不持锁读，导致 data race。配置改为写时复制的不可变快照（`atomic.Pointer`），注册发布新快照。
- **`SetConfig(nil)` 直接 panic**：`GetConfig` 曾原样返回 nil，随后 `resultCache.storage()` 空指针崩溃。现在 `GetConfig` 永不为 nil，`SetConfig(nil)` 恢复默认配置。
- **`dict:` 标签对整数源字段静默不翻译**：与 `enum` / `translate` / `db` 的行为不一致（README 已声明源字段支持整数）。整数现按十进制字符串查表。
- **`DefaultTranslateStrategy` 是空实现**：设为默认策略后翻译静默失效。现在委托给默认管理器，等价于 `Translate`。
- **脱敏泄露**：单字符姓名曾原样返回；`*string` 字段带 mask 格式时被静默跳过；带格式的非字符串字段也被静默跳过（等于明文残留）。现在指针会解引用后脱敏，单字符姓名掩掉，非字符串字段返回错误（错误信息点名字段与类型）。

### Changed

- `Config.Performance.ParallelThreshold` 默认值 100 → **4096**。并行 worker pool 在 100–5000 条区间比顺序路径慢（实测 1000 条：约 130 µs 并行 vs 约 110 µs 顺序），4096 是实测交叉点。显式 `WithParallel()` / `BatchTranslate(items, true)` 行为不变。
- `Config.Performance.MaxConcurrency` 真正接入并行 worker 数（`<= 0` 时用 `GOMAXPROCS`），并按每 worker 至少 256 个元素收敛分片，避免小批量开一堆 goroutine（1000 条从固定 10 个 worker / 28 次分配降到 4 个 worker / 16 次分配）。
- `SetConfig` 之后就地修改传入的 `*Config` 不会再生效（请在需要时重新 `SetConfig`）。
- **兼容性提醒（脱敏）**：`Mask` 对"带 mask 格式但不是字符串"的字段（如 `int`）从"静默跳过"改为**返回错误**；
  单字符姓名从"原样返回"改为 `*`。依赖旧行为的调用方需要检查 `Mask` 的返回值，或在 schema 上把这类字段
  改成字符串 / 去掉 tag。这两处都是明文泄露，不修不行。

### Added

- `TranslateWithOptions` 接入 `Parallel` 与 `SkipCache`：`SkipCache` 只让本次调用的 DB 类查询绕过结果缓存（批量预取仍生效，只是不读不写缓存）。
- `BatchOptions.Concurrency` 接入：覆盖本次并行批量的 worker 上限。
- 零第三方依赖的 `database/sql` 假驱动集成测试：覆盖 `CreateDictTableTranslatorFromDB*` 的 SQL 生成、`IN` 批查、`LoadDict`、类型表校验、自定义表结构，以及 `SkipCache` 的打库次数。
- README 增加「实例隔离边界」表：字典 / 自定义翻译器 / 脱敏格式按管理器隔离；枚举、DB/dictTable/dictTableTwo 后端与结果缓存、全局配置是进程级共享。
- 回归测试：并行顶层别名、并行/顺序一致性、`MaxConcurrency` 生效、并发注册配置、`SetConfig(nil)`、配置快照不可变、默认策略实际翻译、整数源字段、脱敏边界（单字符姓名/字符串指针/别名类型/非字符串报错），以及 `FuzzMask`。

### Deprecated

- `Performance.DBPoolSize`：本库不持有 `*sql.DB`，无法控制连接池；请在调用方的 `*sql.DB` 上设置 `SetMaxOpenConns` / `SetMaxIdleConns`。

## [1.3.1] - 2026-08-30

### Fixed / Changed

- Apply cache TTL, capacity and enable switches; isolate backend generations and use unambiguous cache keys.
- Keep batch missing/empty results only for the current call to avoid repeated single-key lookups; fix masking edge cases.
- Compatibility: custom-cache keys become cold and are private to a registration. Use positive TTL or external eviction to reclaim old namespaces.
- Align LICENSE and current documentation with MIT, as confirmed by the maintainer; preserve existing copyright notices.

## [1.3.0] - 2026-08-29

### Added
- 数据脱敏：struct tag 驱动（`mask:"phone"` / `mask:"3,4"` / `mask:"-"` / `mask:"*"`）
- 内置脱敏格式：phone / idcard / bankcard / email / name / address / password / 通配
- 通用保留格式（前 n 后 m 字符，按 rune 处理，中文安全）
- 嵌套结构体 / 结构体指针 / 结构体切片 / 顶层切片自动递归脱敏
- 泛型入口 MaskOf；自定义格式 RegisterMaskFormat（按管理器隔离，注册后即时生效）
- 脱敏与翻译共存：先 Translate 后 Mask，配置缓存独立

## [1.2.1] - 2026-08-18

### Changed

- 文档：性能章节补充 v1.0 → v1.2.1 数据、profiling 方法、CI benchstat / fuzz 说明。

## [1.2.0] - 2026-08-18

### Added

- `TranslateWith` 函数式选项：`WithContext` / `WithParallel` / `WithoutPrefetch`；两阶段 DB 预取把 N+1 查询压成每组一次 `IN`。
- 可选后端接口 `ContextTranslator` / `DBContextTranslator` / `DBBatchTranslator` / `DictTableContextTranslator` / `DictTableBatchTranslator` / `DictTableLoader`。
- `TranslateOf` / `BatchTranslateOf` 泛型入口。

### Changed

- 按类型预算遍历步骤（只走嵌套或带标签字段）、预拆标签名与目标字段索引；每个 `Translate` 的访问集按需分配。

## [1.1.0] - 2026-08-18

### Changed

- 注册表改为写时复制（`atomic.Pointer`），读路径无锁。
- 循环结构安全：同一指针目标每次调用最多翻译一次。
- 统一 `db` / `dictTable` / `dictTableTwo` 到 `lookupManager`（缓存装饰器 + 原子后端替换）。

## [1.0.1] - 2026-08-18

### Fixed

- 清除 golangci-lint 报告（未使用字段、errcheck、ineffassign、死反射代码）。
- 过期缓存条目同步删除；`maxEntries <= 0` 表示不限量。

## [1.0.0] - 2026-01-05

### Added
- 初始版本发布
- 基础字典翻译功能
- 数据库翻译功能
- 框架模式支持
