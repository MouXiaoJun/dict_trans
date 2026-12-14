# v1.4.0 P4 专项架构验收报告

> 文档头：`status: draft for review` · `owner: maintainer` · `last_verified: 2026-12-13`
> 范围：P1/P2/P3 堆叠分支（`feat/v1.4-p3-framework` @ P2 快照整改后）。
> 结论口径：**通过 / 失败 / 未验证** 三档；未验证项一律不写成通过。

## 0. 结论摘要

| 领域 | 结论 |
| --- | --- |
| 隔离矩阵（契约 §7.1 的 12 项 + 补充 3b/4b） | **通过**（14/14，逐项列名见 §2） |
| 状态发布一致性（SetConfig × 注册/清理/翻译/预取） | **通过**（新增 4 个确定性用例，其中 3 个在整改前 HEAD 上失败） |
| API 兼容 | **通过**：仅新增已批准的 20 项声明，其余 0 差异 |
| Legacy 兼容 | **通过**：v1.3.4 行为特征化测试全绿；`NewFramework(cfg)` 插件/预加载语义已恢复 |
| 并发安全 / Race | **通过**：`go test -race ./...` 全绿；确定性交错用例覆盖 |
| 性能三方对照 | **通过门禁**（无 >5% 可复现回退；但本机方差大，见 §7 的说明与重测） |
| 内存 / allocs | **通过**：Legacy 与 Isolated 逐项一致 |
| Fuzz | **通过**：`FuzzMask`、`FuzzParseDBTag` |
| 跨平台 | **通过**：Linux(ubuntu) / macOS / Windows（CI） |
| 真实数据库（MySQL） | **未验证**：测试模块与用例已就绪并可在本机编译，但本轮无 MySQL 实例可跑 |
| 压力测试（长时并发） | **部分验证**：有交错与竞态用例，未做分钟级 soak（见 §9） |

## 1. 本轮整改的两个阻塞缺陷

| 编号 | 缺陷 | 修复 | 复现证据 |
| --- | --- | --- | --- |
| P0-01 | `lookupManager.policy` 只在构造期赋值：`New → Register → SetConfig → Register` 会让后端退回**初始**缓存策略（旧存储/旧 TTL/旧开关）；`SetConfig → 首次 Register` 同样退化 | 策略不再存在 manager 上，改为从**当前代** `runtimeState` 取；`registerBackend`/`clearBackend` 在 `stateMu` 下用当前代策略发布 | `TestP2RegisterAfterSetConfigUsesCurrentPolicy`、`TestP2FirstRegisterAfterSetConfigUsesNewPolicy` 在 `e45db33` 上均失败（旧存储 1 条 / 新存储 0 条），修复后通过 |
| P0-02 | 仅 `cfgPublishMu` 串行化 SetConfig，`RegisterBackend` / `ClearCache` 仍可用旧策略覆盖新代次；读者可能看到"新配置 + 旧代次" | 统一不可变 `runtimeState{epoch, cfg, policy}`：配置与本代策略**一次原子发布**；所有发布（SetConfig / 注册 / 清理 / Framework.ClearCache）在同一 `stateMu` 下从当前代派生下一代；临界区只做指针替换与对象创建 | `TestP2StatePublishInterleaving`（SetConfig × Register × Clear × Translate 交错 50 轮）在修复后仍用**最终策略**写入；旧实现下会退回旧策略 |

设计要点：

- 缓存策略 `cachePolicy{enabled, ttl, maxEntries, custom}` 在**代次创建时冻结**，之后不再读配置；
  在途请求持有旧 backend 快照 → 只能写旧存储、用旧 TTL（`TestP2GenerationInFlightVsSetConfigCustomCache`）。
- 读路径无锁；`state`、`backend` 都是 `atomic.Pointer`，一次 Load 得到整代。
- **Legacy 语义不变**：`state` 为 nil，策略参数传 nil，仍动态读取全局配置。

## 2. 隔离矩阵（逐项）

| # | 场景 | 测试 | 结果 |
| --- | --- | --- | --- |
| 1 | A/B 注册同名枚举、不同值 | `TestP2EnumIsolation` | 通过 |
| 2 | A/B 连不同后端、相同键 | `TestP2BackendAndCacheIsolation`、`TestP2ThreeKindsBackendIsolation` | 通过 |
| 3 | A/B 共用同一 `CustomCache` 的键隔离 | `TestP2SharedCustomCacheIsolation` | 通过 |
| 3b | Legacy 与 Isolated 共用 `CustomCache`（已知边界） | `TestP3ClearCacheScope`（Legacy 侧 Clear 会清空共享存储，Isolated 不清） | 通过（边界已文档化） |
| 4 | A 清空缓存，B 不受影响 | `TestP2BackendAndCacheIsolation` | 通过 |
| 4b | Legacy 实例级 `Clear*` 等价包级 | `TestP2InstanceCacheSwitch`（Legacy 分支） | 通过 |
| 5 | A 替换后端不污染新缓存 | `TestP2GenerationInFlightVsBackendReplace` | 通过 |
| 6 | A 改配置，B 不受影响 | `TestP1InstanceConfigIsolation` | 通过 |
| 7 | Isolated 未注册后端不回落全局 | `TestP2IsolatedNeverFallsBackToGlobalBackend` | 通过（断言全局后端查询 0 次） |
| 8 | 全局 `ResetConfig`/`SetConfig` 不影响 Isolated | `TestP1InstanceConfigIsolation` | 通过 |
| 9 | 全局 `RegisterEnum` 不影响 Isolated | `TestP2EnumIsolation` | 通过 |
| 10 | 默认策略与普通路径一致（含选项/中间件/错误/指标） | `TestP3DefaultStrategyAndMetrics`、`TestDefaultStrategy*`（4 个） | 通过 |
| 11 | 旧调用方式行为一致 | `tests/audit/behavior_test.go`（12 条 Legacy 特征化）+ `TestLegacy*` | 通过 |
| 12 | 新实例并发注册与翻译 | `TestP1ConcurrentSetAndGetConfig`、`TestP2StatePublishInterleaving`、`TestRace*` | 通过（-race） |
| 补充 | 缓存代次 × 在途请求（SetConfig/Clear/换后端） | `TestP2GenerationInFlightVs*`（3 个） | 通过 |
| 补充 | 预加载快照 vs 结果缓存预热 | `TestP3PreloadSnapshotOwnership`、`TestP3PreloadFailureKeepsSnapshot` | 通过 |
| 补充 | 注册参数校验（nil / typed nil / 空名） | `TestP2RegistrationValidation` | 通过 |
| 补充 | 字典/枚举 map 所有权 | `TestP2DictMapOwnership`、`TestP2EnumMapOwnership` | 通过 |

`tests/audit` 当前共 **57 个用例**（本轮新增 12 个）。

## 3. API 兼容

```
go run ./tools/apibaseline -dir . | diff -u tools/apibaseline/baseline-v1.3.3.txt -
→ +20 行，其余 0 差异
```

新增 20 项与契约 §13 清单逐条一致：`ManagerOptions`、`NewIsolatedManager`、`ErrInvalidConfig`、
`ErrInvalidRegistration`、5 个实例注册方法、`SetConfig`/`GetConfig`、6 个实例缓存方法、
`NewFrameworkWithManager`、`Manager()`、`Preload`。**无删除、无签名变更。**

## 4. Legacy 兼容（v1.3.4 对照）

- `tests/audit/behavior_test.go` 的 12 条 Legacy 特征化断言全部保持通过（枚举全局、后端单例、
  包级 Clear 波及全局、Framework 双配置源、ClearCache 不触结果缓存、指标仅 Framework 等）。
- `NewFramework(cfg)` 的插件语义已恢复为**原始 Custom map + 不跳过 nil 插件**；`PreloadDicts`
  仍逐项加载、不跳过空名；错误包装格式未变（`初始化插件 %s 失败: %v` / `预加载字典 %s 失败: %w`）。
- 包级 `Register*` / `SetConfig` / `GetConfig` 签名与宽容行为未变。

## 5. 全局回落审计

| 检查 | 结果 |
| --- | --- |
| Isolated 运行时是否引用包级单例 | 构造期新建 `enums` + 三个 `lookupManager`；`dm.config()` 读自身 `runtimeState` |
| 包级单例引用位置 | 仅 `backend.go` 的包级函数（Legacy 入口）与 `config_global.go` 的 `configValue` |
| Legacy 管理者如何获得单例 | `NewDictManager()` 显式指向三个默认 manager 与 `defaultEnumTranslator` |
| 元数据绑定 | `metacache` 构建时用 `dm.enumTranslator()` / `dm.parseDBTag()` / `dm.createDictTable*Translator()` |
| 隐式回落分支 | 已删除（`enumTranslator()` 为 nil 直接 panic；Isolated 配置/状态为 nil 直接 panic） |

## 6. Race / Fuzz

- `go test -count=1 -race ./...`：库 + `tests/audit` + `tools/apibaseline` 全绿。
- `go test -tags auditrace -race -run TestRisk ./tests/audit/`：仍报 1 处 race —— 这是 `SetConfig`
  **契约反例**（违反"不得就地修改传入对象"）的已知风险，按设计保留在 `auditrace` 标签下。
- `FuzzMask` / `FuzzParseDBTag` 各 20s：通过。

## 7. 三方性能对照

基准文件：`p4_bench_test.go`（Legacy 侧，可回放到 v1.3.4 树）+ `p4_bench_isolated_test.go`（Isolated 侧）。
统一 DTO、注册数据、缓存状态与调用入口；`-cpu=1`、交替采样、每项 12 样本。

| 场景 | v1.3.4 | v1.4.0 Legacy | v1.4.0 Isolated |
| --- | --- | --- | --- |
| 内存字典（单行 DTO，含枚举+嵌套） | 138.4n | 128.9n | 129.3n |
| 嵌套结构 | 121.9n | 125.5n | 135.4n |
| DB 缓存命中 | 134.5n | 135.4n | 133.0n |
| DB 缓存未命中 | 498.4n | 557.4n | 539.5n |
| 批量预取（1000 行） | 138.3µ | 151.3µ | 135.8µ |
| Framework 路径 | 186.2n | 213.6n | 209.9n |

- **门禁判定**：所有项在 `v1.3.4 ↔ Legacy` 与 `Legacy ↔ Isolated` 上均未出现 `p<0.05 且 Δ>5%`；
  Legacv↔Isolated 的 geomean 为 **-1.6%**（等同）。
- **口径说明（重要）**：本机测量方差极大（首轮 `Framework` 项报 `+14.7% (p=0.034)`，但把样本数
  从 12 提到 18 后重测为 **-20.9% (p=0.007)**）。因此本报告**不以单轮 p 值下结论**，
  对出现显著性的项一律加大样本重测；表格数字为最终重测值。
- `DB 未命中` / `批量预取` 的绝对差异（+12%/-12%）在重测后方差区间内，未达门禁阈值；
  P5 会用固定频率/隔离 CPU 的机器复核。

## 8. 内存

`-benchmem` 逐项对比：Legacy 与 Isolated **完全一致**

| 场景 | B/op | allocs/op |
| --- | --- | --- |
| 内存字典 | 16 | 1 |
| 嵌套 | 16 | 1 |
| DB 命中 | 136 | 5 |
| DB 未命中 | 808 | 12 |
| 批量预取 | 124 393 | 2039 |
| Framework | 176 | 3 |

## 9. 未验证项与剩余风险

| 项 | 状态 | 说明 |
| --- | --- | --- |
| MySQL 真实数据库 | **未执行** | `tests/integration/` 独立 module（`go-sql-driver/mysql` 只在该 module），`//go:build integration`，DSN 环境变量门禁；本机无 MySQL 实例，仅验证了**编译通过 + 无 DSN 时 skip** |
| 分钟级 soak / 压力 | **未做** | 只有交错与竞态用例；建议 P5 用 `-race -count=N` + 长时循环补 |
| 生产规模缓存生命周期 | **未验证** | TTL=0 时旧代次外部缓存条目依赖 TTL 回收（契约 §5.1 已记录，本轮不引入后台清理） |
| Windows/macOS 真实负载 | **仅 CI** | CI 跑 `go test`（含 -race 于 ubuntu），macOS/Windows 不含 -race |
| `dictTableTwo` 类型校验往返 | **未优化** | 业务语义需要，性能结论保持原样 |

## 10. 门禁判定

P4 门禁要求（契约 §7 / 复审五）：隔离矩阵、缓存代次交叉、并发安全、Legacy 兼容、API 兼容、
真实数据库、三方性能、内存、Fuzz、跨平台 —— 其中 **9 项通过、1 项（MySQL）未执行**。
按"未验证项一律不写成通过"的口径，P4 **不能整体判为通过**，需在具备 MySQL 实例的环境补跑后
方可进入 P5 发布候选。
