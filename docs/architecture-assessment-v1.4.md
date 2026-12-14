# v1.4.0 架构可行性评估：运行时状态的所有权与生命周期

> 文档头：`status: proposed for review` · `owner: maintainer` · `last_verified: 2026-12-13`（基于 main `798e511` / v1.3.3）
>
> 本轮**只做审计与评估**：未修改任何生产代码。评估用的探针跑在 `main` 的临时 worktree 里，
> 因为其中 3 个探针会主动触发 race detector，不合适作为常驻测试提交。
> 结论见 [ADR 0002](adr/0002-runtime-state-ownership.md)（状态：提议，待 Owner 决策）。

---

## 1. 当前架构与完整调用链路

### 1.1 三层入口，两条执行路径

```
包级 API（defaultManager）                      Framework（独立 manager）
  Translate / TranslateWith          │            Framework.Translate
  BatchTranslate / TranslateBatch    │              └─ TranslateWithOptions  ← 读全局配置的中间件
  TranslateWithOptions               │              └─ 记录指标（全局配置无关）
  Mask / MaskOf                      │
        │                            │
        └────────────┬───────────────┘
                     ▼
        DictManager.TranslateWith(v, opts...)
          ├─ tryUnwrap（dm.unwrappers，可变切片）
          ├─ translateSliceOpts → prefetchSlice（GetConfig().BatchQueryThreshold）
          │      └─ prefetch（lookupManager.prefetch，缓存读写）
          └─ translateStructV
                ├─ getOrCreateConfig（dm.configCache，per-type）
                ├─ 嵌套递归 / visited
                └─ translateField / translateFieldWithTranslator
                       ├─ dict     → dm.loadReg().dicts[...]        ← 实例级
                       ├─ enum     → DefaultEnumTranslator()        ← 进程级单例
                       ├─ translate→ dm.loadReg().translators[...]  ← 实例级
                       ├─ db       → defaultDBTranslatorManager     ← 进程级单例
                       ├─ dictTable→ defaultDictTableManager        ← 进程级单例
                       └─ dictTableTwo → defaultDictTableTwoManager ← 进程级单例
                                              └─ resultCache（GetConfig().Cache）
```

### 1.2 关键事实（可直接对照代码）

| 事实 | 代码位置 |
| --- | --- |
| 包级 API 只是 `defaultManager` 的薄委托 | `registry.go:9,14,19`、`translate.go:13,23`、`mask.go:24,58`、`options.go:72,104`、`batch.go:19` |
| 三类 DB 后端是包级单例，`db:`/`dictTable:`/`dictTableTwo:` 标签**写死**用它们 | `backend.go:47-50`、`backend.go:77,112,126` |
| 枚举是包级单例，`enum:` 标签写死用 `DefaultEnumTranslator()` | `enum.go:17,91`、`metacache.go`（构建配置时取单例） |
| 结果缓存挂在**后端快照**上，不在 manager 上 | `lookup.go:15-24`、`result_cache.go:16-60` |
| 配置读取一律 `GetConfig()`（进程级快照） | `result_cache.go:36`、`prefetch.go:12`、`options.go:96`、`batch.go:53` |
| `Framework` 自持 `config *Config`，只用于 Init/ClearCache | `framework.go:10-35` |
| 中间件只从**全局配置**读，Framework 自己的 `config.Extensions.Middlewares` 不参与 | `options.go:121,147` |
| 指标只在 Framework 路径记录 | `framework.go:76-92` |
| `defaultFramework` 在包初始化时用当时配置创建，之后不重建 | `framework.go:128-141` |

---

## 2. 运行时状态所有权矩阵

证据列对应第 3 节探针编号（A1…A15）。

| 状态 | 当前所有者 | 是否随 `DictManager` 隔离 | 证据 | 备注 |
| --- | --- | --- | --- | --- |
| 字典注册表 | 每个 `DictManager`（COW） | ✅ | A1 | 唯一真正实例化的状态 |
| 自定义翻译器 | 每个 `DictManager`（COW） | ✅ | — | `RegisterTranslator` 清元数据缓存 |
| 自定义脱敏格式 | 每个 `DictManager`（COW） | ✅ | A11 | 并发安全 |
| 内置脱敏格式 | 包级只读 map | ➖（共享无害） | — | 包外不可改 |
| 枚举 | 包级 `EnumTranslator` | ❌ | A2 | 并发安全，但无法按实例区分 |
| DB / dictTable / dictTableTwo 后端 | 包级 `lookupManager` ×3 | ❌ | A3 | `Clear*Cache` 影响所有实例 |
| 结果缓存 | 挂在后端快照上 | ❌ | A3 | 跨实例命中；命名空间按"后端代次" |
| 全局配置 | 包级 `atomic.Pointer[Config]` | ❌ | A4、A13 | 且库持有**调用方对象**（A6） |
| 类型元数据 `structConfig` | 每个 `DictManager` | ✅ | — | 内含 translator 实例 → 天然绑定 |
| 脱敏元数据 `maskConfig` | 每个 `DictManager` | ✅ | — | 内含格式函数 |
| 解包器 `unwrappers` | 每个 `DictManager`（**可变 slice，无锁**） | 半 | A9 | 并发注册会 race |
| 预加载 | 每个 `Framework` | ✅ | A5 | 只读 `f.config.PreloadDicts` |
| 指标 | 每个 `Framework` | ✅ | A10 | 包级路径不计 |
| 策略注册表 | 每个 `Framework`（无锁） | ✅（但无并发保护） | A8 | |
| `defaultManager` / `defaultFramework` | 包级 | — | — | 包级 API 的实际承载体 |

**结论**：当前"隔离"只覆盖了注册表与两套元数据；真正影响业务数据的部分（枚举、DB 后端、
结果缓存、配置）全是进程级。这意味着 `NewDictManager()` 无法支持"多租户 / 多数据源 / 多环境"
这类场景——这正是 v1.4.0 要解决的。

---

## 3. 已确认的问题与技术债清单

分类：**D** = 已确认缺陷（与文档承诺或直觉行为冲突）；**L** = 架构限制；**C** = 历史兼容行为；
**U** = 尚未验证的风险。

### D1 · `RegisterUnWrapper` 存在数据竞争（违反包文档承诺）

- 位置：`unwrapper.go:22`（`defaultManager.unwrappers = append(...)`）、`translate.go` 中 `tryUnwrap` 遍历。
- 证据：探针 A9 在 `-race` 下报 `WARNING: DATA RACE`。
- 影响：包文档写明 "All functions are safe for concurrent use; the registry is copy-on-write"。
  解包器是唯一没进 COW 注册表的注册项，属于**承诺与实现不一致**。
- 严重度：中（注册通常在启动期，但库承诺了并发安全，且 Web 框架里很容易在请求路径注册）。

### D2 · `SetConfig` 长期持有调用方对象，任何就地修改都是 race

- 位置：`config_global.go:79-87`（`configValue.Store(config)`，不拷贝）。
- 证据：探针 A6 在 `-race` 下报 race（写 `cfg.Cache.TTL`，读 `GetConfig().Cache.TTL`）。
- 影响：调用方"拿到自己的 cfg 改一改就生效"的直觉写法会 race；v1.3.2 曾改为拷贝又退回，
  因为现有测试就是这种写法。
- 严重度：高（配置是典型会被运行时修改的对象，且 race 难复现）。

### D3 · 配置注册存在"丢失更新"

- 位置：`config_global.go:63-72`（`updateConfig` 克隆当前快照后 Store）、`SetConfig`（直接覆盖）。
- 证据：探针 A13 —— `RegisterMiddleware` 之后再 `SetConfig(旧快照)`，中间件数量回到 0，无告警。
- 影响：并发/顺序混用 `SetConfig` 与 `Register*` 时，注册结果可能被静默丢弃。
- 严重度：中（不会 panic，但行为不可预测）。

### D4 · `StrategyManager` 无并发保护

- 位置：`strategy.go:26-48`（普通 map，无锁）。
- 证据：探针 A8 在 `-race` 下报 race。
- 影响：`Framework.Strategies` 是公开字段，注册/读取并发即 race。
- 严重度：中（与 D1 同类）。

### D5 · `DefaultTranslateStrategy` 用 `defaultManager`，绕过 Framework 自己的注册表

- 位置：`strategy.go:50-61`（`defaultManager.Translate(ctx.SourceValue)`）。
- 证据：探针 A7 —— 在 `Framework` 上 `RegisterDict` 后，用命名策略翻译得到空结果。
- 影响：v1.3.2 把"空实现"改成委托（修了静默失效），但委托对象选错了。属于**修复引入的新缺陷**。
- 严重度：中（只在显式使用命名策略时触发）。

### L1 · 枚举无法按实例隔离

- 位置：`enum.go:17`、`metacache.go`（配置构建时写死 `DefaultEnumTranslator()`）。
- 证据：A2（两个实例都看得到同一份枚举）。
- 业务影响：多租户/多语言/多环境共用一份枚举，只能靠"键前缀"人肉隔离；`EnumTranslator.Register`
  是全局写，一个租户注册会影响所有租户。

### L2 · DB 后端与结果缓存无法按实例隔离

- 位置：`backend.go:47-50,77,112,126`。
- 证据：A3 —— 实例 B 直接命中实例 A 的缓存（0 次追加查询）；`ClearDictTableCache()`（包级）
  让所有实例的缓存失效。
- 业务影响：一个进程内无法连两个库；无法做灰度/分环境；A 租户的字典写进 B 租户的缓存。

### L3 · 配置无法按实例覆盖

- 位置：`result_cache.go:36`、`prefetch.go:12`、`options.go:96`、`batch.go:53`。
- 证据：A4 —— 全局把 `MaxEntries` 设成 1，另一个实例的缓存行为同步改变。
- 业务影响：不同业务共用一套 TTL/容量/阈值；大批量业务想要的并行阈值会拖累小请求业务。

### L4 · Framework 与全局配置"劈叉"（双配置源）

- 位置：`framework.go:22`（config 来自入参或 `GetConfig()`）、`framework.go:44-58`（Plugins/PreloadDicts 读 `f.config`）、
  `options.go:121`（Middlewares 读全局）。
- 证据：A5 —— `Framework` 自带的中间件 0 次调用，全局中间件 1 次调用；`PreloadDicts` 却确实读 `f.config`。
- 业务影响：`NewFramework(cfg)` 的语义无法用一句话说清；用户以为隔离了，其实一半是全局。
- 另外：`defaultFramework` 在 init 时用**当时**的配置创建，之后 `SetConfig` 不会重建（`framework.go:128-141`）。

### L5 · `Framework.ClearCache()` 不触及 DB 结果缓存

- 证据：A14 —— 调用后同一个 key 依旧命中，0 次追加查询。
- 业务影响：字典在数据库里改了，用户调 `ClearCache()` 却发现"没生效"，只能改用包级
  `ClearDictTableCache()`——而后者又会清掉所有实例（L2）。

### L6 · `TranslateOptions.Context` 不能取消；`WithContext` 只在另一条 API 上

- 位置：`options.go:33-47`（Context 只作为 Metadata）、`translate.go` 的 `WithContext`。
- 证据：A15 —— 已取消的 ctx 不影响翻译。
- 业务影响：请求超时无法传播到 DB 查询；两条入口（`TranslateWith` vs `Framework.Translate`）能力不同。

### L7 · 指标只覆盖 Framework 路径

- 证据：A10 —— 包级 `Translate` 后指标仍为 0 项。
- 业务影响：绝大多数用户走包级 API，等于没有观测；`GetMetrics()` 容易误导。

### C1 · 已确认的"兼容行为"（不是缺陷，但限制目标架构）

| 行为 | 状态 |
| --- | --- |
| `Enable*Cache(true/false)`、`Clear*Cache()` 只影响进程级那一份 | 保持，除非引入实例级后端 |
| `NewDictManager()` 共享枚举/后端/配置 | 保持（v1.4.0 目标是在**不改变默认行为**的前提下提供实例化能力） |
| `Framework.config.Cache` 只用于 `ClearCache` 与内部内存缓存 | 待决策（收敛语义属行为变更） |
| `Cache.Type` 从未被读取 | 死配置 |
| `Performance.DBPoolSize` 从未被读取（已标 Deprecated） | 死配置 |
| `Extensions.TranslatorFactories` 只被注册，从未用于创建翻译器 | 半死配置 |
| `Plugin.Execute` 从未被调用（只 `Init`） | 半死配置 |
| `TranslateOptions.BatchMode` 未被消费 | 死配置 |

### U1 · 尚未验证的风险

1. `resultCache` 的 key 含后端代次随机 nonce（`result_cache.go:27-32`）——若未来共享 `CustomCache`，
   进程重启后旧条目不可达且按 TTL 才回收；未测长时间运行的内存增长曲线。
2. `lookupManager.prefetch` 的错误路径：批查失败时 `batchErr` 只保留最后一次，且部分成功的结果
   已写入缓存（未测"后端部分失败"的语义）。
3. `dictTableTwo` 每次未命中要两次往返（类型表校验 + 数据表），批量时校验被折叠为一次；
   未测高并发下的往返放大。
4. 并行批量共享 visited 锁在高争用下的伸缩性（`batch.go`），当前只有 20k 规模的单点数据。
5. 元数据缓存无上限（`dm.configCache` / `maskConfigCache` 以 `reflect.Type` 为键），
   动态构造类型的场景（`reflect.StructOf`）会无界增长——`FuzzMask` 就用到了这种模式。

---

## 4. 目标架构（单一推荐）

### 4.1 核心原则：状态跟着所有者走，入口只是门面

```
                     ┌──────────────────────────────────────────┐
   包级 API ────────► │ defaultManager (*DictManager)            │
   （薄委托，0 逻辑）  │  registry（COW）                          │
                     │  metadata cache（per-type）               │
                     │  runtime: enums / lookups / config 视图    │──► 默认指向进程级单例
                     └──────────────────────────────────────────┘
                                     ▲
                                     │ 复用同一引擎（不复制）
                     ┌───────────────┴──────────────┐
                     │ Framework（门面：预加载/指标/策略）│
                     └──────────────────────────────┘
```

三条硬规则：

1. **`DictManager` 是运行时状态的唯一所有者**。包级 API 不持有任何独立状态，全部委托。
2. **`Framework` 不持有第二套引擎，也不持有翻译期配置**。它只组合：某个 `DictManager`
   + 预加载 + 指标 + 策略 + 初始化期配置（Plugins / PreloadDicts）。
3. **进程级单例只作为"默认值"，不作为"唯一值"**。即：`defaultManager`、`defaultEnumTranslator`、
   三个 `default*Manager`、`GetConfig()` 都保留，但每个 `DictManager` 可以显式覆盖它们。

### 4.2 每个决策的取舍（原因 / 收益 / 成本 / 兼容性）

#### 决策 1：`DictManager` 持有可选的 runtime 组件（推荐）

```go
// 目标形态（示意，不是本轮要写的代码）
type DictManager struct {
    reg        atomic.Pointer[registry]   // 已有
    configCache map[reflect.Type]*structConfig // 已有
    ...
    enums   *EnumTranslator                // nil → defaultEnumTranslator
    lookups [3]*lookupManager              // nil → default{DB,DictTable,DictTableTwo}Manager
    cfg     atomic.Pointer[Config]         // nil → GetConfig()
}
```

- 原因：隔离的本质是"同一份代码，换一套状态"，而状态就是这三样（枚举 / 后端+缓存 / 配置）。
- 收益：一次改造同时解决 L1、L2、L3；`Framework` 自动获得隔离能力（因为它只是门面）。
- 成本：读路径多 1–3 次指针解引用（nil 检查）。`structConfig` 里固化的 translator 必须在
  runtime 变更时失效（现有 `RegisterTranslator` 已有该逻辑，扩展即可）。
- 兼容性：**默认零变化** —— `NewDictManager()` 三者为 nil，行为与今天完全一致；
  新能力通过新方法提供（API 扩大，需 Owner 批准）。

#### 决策 2：包级 API 保持现状（推荐）

- 原因：197→149→137 的公开面已经不小，包级 API 是最多用户用的入口，动它收益低风险高。
- 收益：零迁移成本；`defaultManager` 天然成为"默认实例"。
- 成本：无。
- 兼容性：完全兼容。

#### 决策 3：`Framework` 收敛为纯门面（推荐，属行为变更）

- 现状：`f.config` 与全局配置各有分工，导致 L4/L5。
- 目标：
  - `Framework.Translate` ≡ `manager.TranslateWithOptions`（唯一差别是记录指标）；
  - `f.config` 只用于初始化（Plugins / PreloadDicts / 是否启用指标），**不再参与翻译期读取**；
  - `Framework.ClearCache()` 明确文档化为"清 `manager` 的运行时缓存"，并与包级 `Clear*Cache` 分工写清；
  - 删除 `f.cache` 这份"从未被结果缓存使用"的内存缓存（`framework.go:38-42`）。
- 收益：一句话能说清 Framework 的语义；消灭 L4、L5；消除"两套引擎"的观感。
- 成本：`NewFramework(cfg)` 里希望用 `cfg.Cache` 影响翻译缓存的用户会失效（今天其实也无效，
  只是有人可能以为有效）。
- 兼容性：**行为变更**，需要 CHANGELOG 明确；建议放在 MINOR 并给出迁移说明。

#### 决策 4：配置 = 全局默认 + 实例可选覆盖（推荐 B 方案）

| 方案 | 说明 | 结论 |
| --- | --- | --- |
| A. 只有全局 | 最简单，实例无法覆盖 TTL/容量/阈值 | 不满足多业务诉求 |
| **B. 全局默认 + 实例覆盖** | `dm.cfg` 为 nil 时读 `GetConfig()`；`NewDictManagerWithConfig` 之类显式覆盖 | **推荐** |
| C. 完全实例化 | 每个 manager 一份配置，包级 API 用 init 时快照 | 会让 `SetConfig` 对包级 API 失效，破坏现有约定 |

配套必须修 D2/D3：`SetConfig` 改为**拷贝入内**，并明确"之后就地改自己不生效"；
`Register*` 与 `SetConfig` 的覆盖顺序要写进文档（或让 `SetConfig` 合并而非替换扩展列表）。

#### 决策 5：枚举实例化（推荐，但优先级低于 1）

- 目标：`dm.enums` 为 nil 时用全局单例 → 默认行为不变。
- 需要同步处理：`structConfig` 里的 enum translator 是构建时捕获的，所以 `dm.enums` 变更要
  清 `configCache`（与 `RegisterTranslator` 同一机制）。
- 收益：多语言/多租户可真正隔离；成本：一个字段 + 一处失效逻辑。

#### 决策 6：结果缓存跟随后端，不单独抽一层（推荐）

- 现状缓存已经挂在 `lookupBackend` 快照上，后端实例化后缓存自然实例化。
- 若未来需要"多实例共享同一后端缓存"，用显式选项（同一 `*lookupBackend` 指针即可），
  不加新抽象。
- 收益：零额外复杂度；成本：无。

#### 决策 7：元数据"解析结果"与"运行时绑定"分离（**暂不实施**）

- 可行性：`structConfig.fields[].translator` 是唯一绑定运行时的部分；字段索引/标签解析是纯数据。
- 若做成 `typeShape`（全局可缓存） + `binding`（每实例），可让多实例共享解析成本。
- 但收益有限（解析只在首次访问该类型时发生，`getOrCreateConfig` 一次），**不建议**为它引入
  共享元数据层，避免复杂化。**推荐：保持每实例一份元数据**。

#### 决策 8：不引入 `Engine` / `Resolver` / `Provider` 抽象层

- 约束明确要求"不为了架构形式增加抽象层"。上述决策 1 已足以表达隔离，无需新接口。

---

## 5. API 与行为兼容性分析

### 5.1 公开面口径对账（本轮核对）

| 口径 | 数量 | 含义 |
| --- | --- | --- |
| 197 | 92 + 105 | 早期用 `grep -c '^func [A-Z]\|^type [A-Z]…'` 跨**全部** `*.go` 求和：92 是生产顶层声明，105 是测试文件里的 `TestXxx`/`BenchmarkXxx`/`TestUser` 等，**不是公开 API** |
| 149 | 92 + 57 | 生产导出**声明**：顶层 92（函数/类型/变量/常量）+ 导出方法 57 |
| 121 | — | 生产导出**唯一名字**（方法与同名类型/函数去重后） |
| 137 | — | `go doc -all` 规范化声明行：含方法行、不含 5 个接口方法行、含 1 处注释误报（`Car`） |
| 49 | — | 导出结构体字段 |
| 24 | — | 导出接口方法 |

**建议基线**：v1.4.0 起用 **149 条声明 + 49 个字段 + 24 个接口方法** 作为 API 基线（197 与 137 这两个口径分别受"是否含测试标识符"和 go doc 排版影响，不适合机器比对）。复现脚本见附录。

### 5.2 行为兼容性（逐决策）

| 决策 | API 签名 | 默认行为 | 需要 Owner 决策 |
| --- | --- | --- | --- |
| 1 运行时组件 | 不变 + **新增方法** | 不变（nil = 今天的行为） | 是（是否允许扩大 API） |
| 2 包级 API 不动 | 不变 | 不变 | 否 |
| 3 Framework 收敛 | 不变（`NewFramework(cfg)` 语义变化） | **变化**：`cfg.Cache`、`cfg.Extensions.Middlewares` 不再影响翻译 | 是 |
| 4 配置覆盖 | 不变 + 新增构造入口 | 不变（默认全局） | 是（`SetConfig` 改拷贝属行为变更） |
| 5 枚举实例化 | 不变 + 新增方法 | 不变 | 是 |
| 6 缓存跟随后端 | 不变 | 不变 | 否 |
| 修复 D1–D5 | 不变 | 若不修就是缺陷；修了才一致 | 否（建议直接修） |

**关键提醒**：API 签名不变 ≠ 行为兼容。D2/D3 的修复（`SetConfig` 拷贝、注册不被覆盖）
会改变"改完自动生效"的隐式约定，必须在 CHANGELOG 的"行为变更"里单独列出。

---

## 6. 迁移策略

1. **不破坏默认路径**：所有实例化能力都是"新增可选入口"，`NewDictManager()` 行为不变，
   包级 API 继续等价于"默认实例"。
2. **先修缺陷，后加能力**：D1–D5 可以在不改架构的前提下以 PATCH 发布（v1.3.4），
   让 v1.4.0 只承担架构变更，便于回归定位。
3. **Framework 语义收敛单独一个 PATCH/MINOR**，并附带"迁移检查清单"：
   - 用的是 `Framework.Translate` 还是 `manager.Translate`？
   - 是否依赖 `cfg.Cache.TTL`？→ 改为 `SetConfig` 或实例配置
   - 是否依赖 `f.config.Extensions.Middlewares`？→ 改为全局注册或实例中间件（若要新能力）
4. **废弃而不是删除**：`Cache.Type`、`DBPoolSize`、`TranslatorFactories`、`Plugin.Execute`、
   `TranslateOptions.BatchMode` 先标 Deprecated 并写明"未接入"，v2.0.0 再删。
5. **兼容性验收**：以第 5.1 节的 149/49/24 基线做 `go doc` 机器比对；以 characterization 测试
   （对当前"哪些是全局共享"的行为断言）作为"变更前 vs 变更后"的对照。

---

## 7. 性能风险与专项验证方案

| 风险 | 影响估计 | 验证方案 |
| --- | --- | --- |
| runtime 组件 nil 检查（3 次指针解引用） | 内存字典路径每字段 <2ns（现有 ~100ns/op 的 2% 量级） | 现有 `BenchmarkTranslateSingle/Batch`，benchstat 交替采样，判据：p>0.05 且 Δ<5% |
| 实例化后元数据不再跨实例共享 | 每实例首次访问多一次解析（微秒级，一次性） | 新增 `BenchmarkConfigCache` 的多实例变体（临时探针，不进仓库） |
| 配置覆盖读取改为 `dm.cfg()` | 与 `GetConfig()` 同为 atomic load | 同上，判据同上 |
| 枚举实例化后 translator 失效逻辑 | 仅在注册时发生 | 现有 `Test*Enum*` + 并发注册用例 |
| 修复 D1/D2/D3 的 COW 拷贝 | 注册路径多一次小对象拷贝（启动期） | 现有注册相关测试；启动耗时不计入热路径 |

**硬性判据**（与 v1.3.2/v1.3.3 一致）：`allocs/op` 不得增加；`sec/op` 在交替采样下
不得出现 `p<0.05 且 Δ>5%` 的回退。达不到就回退该决策。

---

## 8. 分阶段实施计划（建议顺序，非承诺）

| 阶段 | 内容 | 版本语义 | 前置条件 |
| --- | --- | --- | --- |
| P0 | 修 D1（unwrapper COW）、D4（策略注册加锁）、D5（默认策略用所属 manager） | PATCH | 无（纯缺陷） |
| P1 | 修 D2/D3（`SetConfig` 拷贝 + 注册合并策略）+ 文档行为变更 | PATCH（含行为变更说明） | Owner 确认"改后不自动生效"可接受 |
| P2 | `DictManager` 增加可选 lookups / config 视图（决策 1、4、6） | MINOR | Owner 批准新增 API |
| P3 | 枚举实例化（决策 5） | MINOR | P2 落地 |
| P4 | `Framework` 收敛为纯门面（决策 3），删除 `f.cache` | MINOR（行为变更） | P2/P3 稳定 + 迁移文档 |
| P5 | 观测补强：把指标移到 manager 层或明确"仅框架路径"（L7） | MINOR/文档 | 与 P4 一起 |
| P6 | 补 `tests/integration/`（真实 DB）与 5 项未验证风险（U1–U5） | 工程 | 有真实需求 |

顺序理由：P0 是纯 bug，先清干净；P1 决定"配置语义"，必须先有结论，否则 P2 的配置视图会返工；
P2 是所有隔离能力的骨架；P3/P4 依赖它；P5/P6 可以并行。

---

## 9. 需要 Owner 决策的事项

1. **是否允许新增公开 API**（`NewDictManagerWithOptions` / 实例级 `Register*On` 等）。
   若不允许，实例隔离只能通过"包级单例换实现"（`SetBackend` 之类）实现，等于放弃多实例并存。
2. **`SetConfig` 是否改为拷贝语义**（修 D2）。改：消除 race，但破坏"改完自动生效"；
   不改：保持现状，必须把"不要就地改"写成显式约束，并接受 race 风险。
3. **`Framework` 语义收敛是否可接受**（`NewFramework(cfg)` 的 cache/中间件不再影响翻译）。
   可接受 → 按 P4 做；不可接受 → 需要维护"两套配置"的合并规则（复杂度显著上升）。
4. **枚举是否需要真正的多租户隔离**（决策 5）。若业务上枚举天然全局，可只做 P2 不做 P3。
5. **`Enable*Cache` / `Clear*Cache` 是否要实例级版本**（新增 API），还是保持"进程级开关"。
6. **死配置的处理**：`Cache.Type`、`DBPoolSize`、`TranslatorFactories`、`Plugin.Execute`、
   `BatchMode` —— 标记 Deprecated 后是否允许在 v2.0.0 删除。
7. **v1.4.0 的版本语义**：若 P4 落地（Framework 行为变化），是否需要 MINOR，还是等 v2.0.0。

---

## 10. 明确不值得改造的部分

| 项目 | 结论与理由 |
| --- | --- |
| 拆 `internal/` / 子包 | 已由 [ADR 0001](adr/0001-stay-single-package.md) 否决；缺少稳定边界，收益不足 |
| 元数据跨实例共享（决策 7） | 解析成本一次性，收益 < 复杂度 |
| `BatchQueryOptimizer` / `PreloadManager` / `PerformanceMonitor` | 职责清晰、有锁、无共享污染，保持现状 |
| `table_config` 的 SQL 构建 | 表名/字段名来自开发者配置、值全部参数化；不需要为"防注入"重构（真正需要的是配置校验，属小改进） |
| 内置脱敏格式表 | 只读、无状态，不需要实例化 |
| 遍历与元数据的"通用引擎"抽象 | 翻译与脱敏的遍历已共享 `walk`，业务语义（错误策略、回填目标）本就不同；再抽象会造第二套引擎 |
| 引入代码生成 / unsafe 优化反射 | 当前 ~100ns/次、0 分配，收益不足（见 [performance.md](performance.md)） |
| `TranslateBatch` / `BatchTranslate` 两套入口合并 | 会破坏 API；两者差异（阈值来源）已在文档写清 |
| `dictTableTwo` 的类型校验往返 | 是业务语义（类型表停用即视为无效），优化需缓存类型表，收益小、正确性风险大 |
| 覆盖率门禁 | 运行间波动 1–2 条语句，作为门禁会误伤（见 [compatibility.md](compatibility.md)） |

---

## 附录 A · 复现方法

**环境**：`main@798e511`（v1.3.3），Go 1.27，Apple M5。探针跑在 `git worktree` 里，未提交。

```bash
git worktree add /tmp/audit main
cd /tmp/audit
# 把下文探针写入 audit_probe_test.go
go test -run 'TestAuditA(1|2|3|4|5|7|10|13|14|15)' -v .   # 行为观察（-v 看 t.Logf）
go test -race -run 'TestAuditA(6|8|9)' -count=1 .        # 三个确认的 race
```

**探针要点**（完整代码可按此复述）：

| 编号 | 断言 |
| --- | --- |
| A1 | A 实例注册的字典，B 实例翻译不出来 → 字典实例级 |
| A2 | 包级 `RegisterEnum` 后，两个实例都能翻译 → 枚举全局 |
| A3 | A 翻译后 B 翻译同一 key 不查库；包级 `ClearDictTableCache` 让 B 重新查 → 后端与缓存全局 |
| A4 | 全局 `MaxEntries=1` 让另一个实例也频繁回源 → 配置全局 |
| A5 | Framework 自带中间件 0 次调用、全局中间件 1 次；`PreloadDicts` 读 `f.config` → 双配置源 |
| A6 | `SetConfig(&cfg)` 后改 `cfg.Cache.TTL` 与 `GetConfig()` 并发 → race |
| A7 | Framework 注册字典 + 命名策略 → 翻译结果为空（走了 `defaultManager`） |
| A8 | `StrategyManager` 注册与读取并发 → race |
| A9 | `RegisterUnWrapper` 与 `Translate` 并发 → race |
| A10 | 包级 `Translate` 不产生指标 |
| A13 | `RegisterMiddleware` 后 `SetConfig(旧快照)` → 中间件数量回 0（丢失更新） |
| A14 | `Framework.ClearCache()` 后同 key 仍命中 → 不触及结果缓存 |
| A15 | 已取消的 ctx 不影响翻译（`TranslateOptions` 无 ctx 字段） |

## 附录 B · API 基线脚本

```bash
# 生产导出声明的唯一名字（121）
grep -ho '^\(func\|type\|var\|const\) [A-Z][A-Za-z0-9_]*' *.go | grep -v _test | sort -u | wc -l

# 顶层声明 + 方法（149）
python3 - <<'PY'
import glob,re
src=''.join(open(f).read() for f in glob.glob('*.go') if not f.endswith('_test.go'))
top=len(re.findall(r'(?m)^(func|type|var|const) [A-Z]', src))
meth=len(re.findall(r'(?m)^func \([^)]+\) [A-Z]', src))
print('顶层', top, '方法', meth, '合计', top+meth)
PY
```
