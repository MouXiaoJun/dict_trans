# v1.4.0 公开 API 契约（定稿 rev3，未实现）

> 文档头：`status: approved for implementation (rev3)` · `owner: maintainer` · `last_verified: 2026-12-13`
> 本文只定义**形态与语义**，不包含实现。依据：[架构评估 rev3](architecture-assessment-v1.4.md)、
> [ADR 0002（Accepted）](adr/0002-runtime-state-ownership.md)。任何实现提交都必须逐条对照本文。
>
> **rev3 修订（依据 Owner 三轮复审，实施前最后一轮）**：
> 1. 清除"nil Manager 回落 Legacy"的残留描述（§7 与 §6 保持一致：一律返回错误）。
> 2. §13 计数修正为 **20 项**；删除不可靠的"+17 行"预估，改为"以实施 PR 的 `apibaseline` 实际 Diff 为准"。
> 3. §3 明确**只有本次新增的 5 个实例注册方法**返回 `error`，既有方法签名与宽容行为不变。
> 4. §4 区分入口规则：`m.SetConfig` 先校验并复制；包级 `SetConfig` 保持历史契约（不校验、不复制）。
> 5. §6 修正绝对表述：Legacy manager **仍受包级注册影响**，Isolated 不受影响。
> 6. 新增 §2.1 零值 `DictManager` 不可用（nil map panic）与内部 runtime 绑定判据；`NewFrameworkWithManager`
>    拒绝 nil 与未初始化零值。
> 7. 新增 §3.1 可变 map 所有权（Isolated 注册复制传入 map、`GetDict` 返回副本；Legacy 保持引用语义）。
> 8. 新增 §5.1 配置/后端/缓存**代次失效语义**：在途旧请求不得写入新代次。
> 9. 新增 §12.2 四项细节定稿（哨兵错误、初始化判据、Preload 错误措辞、typed nil 私有检查）。
> 10. §14 补四组用例（零值 manager、map 所有权、缓存代次、预加载快照 vs 预热）。
>
> **rev2 修订（依据 Owner 二轮决策）**：
> 0. 实现反馈（P1 验收）：Isolated 的配置在构造时必然已初始化，读到 nil 视为**不变量被破坏**
>    直接 panic，**不回落全局**；`mode()` 同样不再把未初始化实例解释为 Legacy。
>
> 1. 纳入 `Framework.Preload(dictTypes ...string) error`；`NewFrameworkWithManager` 的 `Init()`
>    读**所属 Manager 的配置快照**（含 `Plugins` / `PreloadDicts`），不是空实现、也不是第二份配置。
> 2. `NewFrameworkWithManager` 改为 `(*Framework, error)`：nil / 未正确初始化的 Manager 返回错误，
>    **禁止回落 Legacy**。
> 3. 实例级 `Register*` 全部返回 `error`：拒绝 nil、**typed nil** 与非法注册输入；包级 API 签名不变。
> 4. **作用域修正**：解包器本就是实例级状态（`DictManager.unwrappers`），只有**公开注册函数**作用于
>    `defaultManager`；因此 Legacy 的实例级 `RegisterUnWrapper` 作用于**该实例**，而非等价包级。
> 5. 配置契约收紧：`GetConfig()` 返回**结构化副本**（不暴露内部可变指针）；`SetConfig` 返回 `error`
>    并与构造期使用**同一套校验**，失败保留当前配置；内部热路径只读内部快照。

## 0. 前提

- 单 Package、零第三方运行时依赖、Go 1.21+、单执行引擎（见 ADR 0001 / 0002）。
- **Legacy 行为零变化**；Isolated 为纯新增能力。
- 公开面只增不减；不新增 `Mode()`、不新增通用 `kind` 参数、不新增 `TranslateContext.Manager`、
  不删除 `f.cache`、不提供"部分隔离"。

## 1. 两种模式

| | Legacy | Isolated |
| --- | --- | --- |
| 取得方式 | `NewDictManager()`、包级 API 的默认实例、`NewFramework(cfg)` | `NewIsolatedManager(opts)` |
| 枚举 / DB 后端 / 结果缓存 / 配置 | 进程级共享 | 实例独占 |
| 隐式回落全局 | 保留（历史行为） | **禁止** |
| 模式是否可变 | 不可变（构造期绑定，无查询 API） | 同 |
| 包级 `Register*` / `SetConfig` 是否影响它 | 是 | 否 |

**模式不可变、不可查询**：需要区分时由调用方记录自己是"包级"还是"隔离实例"，
库不提供 `Mode()`——模式是构造期事实，暴露查询只会诱导运行时分支。

## 2. 构造

```go
type ManagerOptions struct {
    // Config 为 nil 时使用"默认配置的结构化副本"（不受后续包级 SetConfig 影响）。
    Config *Config
}

func NewIsolatedManager(options ManagerOptions) (*DictManager, error)
```

语义：

| 输入 | 行为 |
| --- | --- |
| `ManagerOptions{}` | 用 `newDefaultConfig()` 的副本初始化；枚举为空集、后端未注册、缓存独立 |
| `ManagerOptions{Config: c}` | **结构化复制** `c`（字段、slice、map 一层；接口值按引用复制） |
| `options.Config` 为 nil | 同上第一条，不报错 |
| 失败 | 只可能来自配置校验；返回 `(*DictManager)(nil), error`（返回 `ErrInvalidConfig` 的包装） |

**配置校验规则**（构造期与实例级 `SetConfig` 共用同一实现）：

| 字段 | 规则 |
| --- | --- |
| `Cache.TTL` | `< 0` 非法；`0` 合法（不过期） |
| `Cache.MaxEntries` | **`<= 0` 合法**（现有语义：不限制容量）；不因负数报错 |
| `Performance.BatchQueryThreshold` | `< 0` 非法；`0` 合法（总是预取） |
| `Performance.ParallelThreshold` | `< 0` 非法；`0` 合法（总是并行，仍受 10 元素下限约束） |
| `Performance.MaxConcurrency` | `< 0` 非法；`0` 合法（按 `GOMAXPROCS`） |
| `Performance.DBPoolSize` | 已 Deprecated，忽略且不校验 |
| `Cache.Type` | 未接入（死配置），忽略且不校验 |
| `Extensions.Middlewares` / `Plugins` | 元素为 nil（含 typed nil）非法 |
| `Extensions.TranslatorFactories` | key 为空串、value 为 nil（含 typed nil）非法 |
| `Cache.CustomCache` | 接口为 nil 合法；**typed nil**（如 `(*myCache)(nil)`）非法 |

不校验的部分（保持宽容）：`Cache.CustomCache` 的内部并发安全、插件/翻译器/中间件的业务行为。

**为什么没有 `Enums` 字段**：避免"构造参数 + 注册方法"两套入口。枚举一律
`m.RegisterEnum(...)`，与包级 API 同名对称。

### 2.1 "已正确初始化"的判据（内部 runtime 绑定状态）

零值 `&DictManager{}` **不是合法实例**：`configCache` / `maskConfigCache` 等 map 为 nil，
首次翻译或脱敏会 panic（`assignment to entry in nil map`，见 `metacache.go` / `mask_config.go`）。
本库**不引入惰性初始化**，改为：

- `DictManager` 内部增加私有的 runtime 绑定状态（构造时写入），用于判定"是否已正确构造"；
- `NewFrameworkWithManager` / 未来接受 manager 的入口统一走同一判据：`nil` 或未初始化 → 返回错误；
- 该判据**不进入翻译热路径**（只在构造/校验路径使用）；
- godoc 明确写出："`DictManager` 只能用 `NewDictManager()` 或 `NewIsolatedManager()` 取得；
  零值不可用，复制 `DictManager` 值同样不受支持。"

## 3. 实例级注册

```go
func (m *DictManager) RegisterEnum(name string, enum map[string]string) error
func (m *DictManager) RegisterDBTranslator(translator DBTranslator) error
func (m *DictManager) RegisterDictTableTranslator(translator DictTableTranslator) error
func (m *DictManager) RegisterDictTableTwoTranslator(translator DictTableTwoTranslator) error
func (m *DictManager) RegisterUnWrapper(unwrapper UnWrapper) error
```

**作用域由"状态的真实所有权"决定**（rev2 修正：解包器本来就是实例级）：

| 状态 | Legacy manager | Isolated manager |
| --- | --- | --- |
| 字典 | 实例级（本实例） | 实例级 |
| 自定义翻译器 | 实例级（本实例） | 实例级 |
| 脱敏格式 | 实例级（本实例） | 实例级 |
| **解包器** | **实例级（本实例）** | 实例级 |
| 枚举 | 进程级共享 → 实例级注册**等价包级**操作 | 实例级 |
| DB / dictTable / dictTableTwo 后端 | 进程级共享 → **等价包级**操作 | 实例级 |
| 配置 | 进程级共享 → `SetConfig` **等价包级** | 实例级 |
| 结果缓存开关/失效 | 进程级共享 → `Enable*` / `Clear*` **等价包级** | 实例级 |

godoc 必须逐条写明上表（Legacy 的枚举/后端/配置/缓存方法是"就近写法的别名"，不是隔离）。

错误契约（新接口未发布，现在固定）：

| 输入 | 结果 |
| --- | --- |
| 接口值为 nil | `ErrInvalidRegistration` 的包装（**不再静默 no-op**） |
| **typed nil**（接口非 nil 但内部是 `(*T)(nil)`） | 同上 |
| `name == ""`（枚举） | 同上 |
| `enum == nil` 或空 map（枚举） | 合法：注册空集合（Isolated 下表现为"该枚举无值"） |
| 其他正常输入 | `nil` |

**范围限定（rev3 澄清）**：只有**本次新增**的 5 个实例方法返回 `error`。既有方法一律不动：

| 方法 | 是否改动 |
| --- | --- |
| 包级 `RegisterDict` / `RegisterTranslator` / `RegisterEnum` / `RegisterDictTableTranslator` / `RegisterDBTranslator` / `RegisterDictTableTwoTranslator` / `RegisterUnWrapper` | **签名与行为完全不变**（仍无返回值、仍不校验、仍为宽容风格） |
| 既有的 `m.RegisterDict` / `m.RegisterTranslator` / `m.RegisterMaskFormat` / `m.RegisterDictTableTranslator`？ | 既有实例方法保持原签名；**不回头改** |
| 新增的 `m.RegisterEnum` / `m.RegisterDBTranslator` / `m.RegisterDictTableTranslator` / `m.RegisterDictTableTwoTranslator` / `m.RegisterUnWrapper` | 返回 `error`，严格校验 |

> 说明：`m.RegisterDictTableTranslator` 等"实例级同名方法"是**新增**方法，与包级同名函数共存；
> 包级函数的签名不会因为新增方法而改变。若某同名方法已存在（当前不存在），则沿用既有签名。

其他语义：

| 场景 | 行为 |
| --- | --- |
| 重复注册同名枚举 | 覆盖（与 `EnumTranslator.Register` 一致） |
| 重复注册同类后端 | 覆盖 + 换本实例缓存命名空间（Legacy 下即换全局命名空间） |
| 注册后已翻译过的类型 | 注册枚举/翻译器/解包器会清空本实例元数据缓存（与现有 `RegisterTranslator` 一致） |
| 并发 | 安全（写时复制），可与翻译并发 |

### 3.1 可变 map 的所有权（rev3 新增）

`RegisterDict` / `GetDict` / `RegisterEnum` 都涉及调用方传入或读取的 `map`。若两个实例共享
同一个 map，外部修改会造成跨实例状态污染。因此按模式区分：

| 操作 | Legacy | Isolated |
| --- | --- | --- |
| `RegisterDict` | 保持原行为（**按引用保存**传入 map） | **复制传入 map**（注册后调用方修改不影响实例） |
| `GetDict` | 保持原行为（**返回内部 map**） | **返回副本** |
| `RegisterEnum` | 保持包级历史行为（引用保存） | **复制传入 map** |
| `SetConfig` | 保持历史所有权契约（不复制，调用方不得就地改） | **结构化复制** |
| `GetConfig` | 包级 `GetConfig` 不变（返回快照，不得就地改） | `m.GetConfig` **返回结构化副本** |
| 外部对象（`Translator` / `Plugin` / `Middleware` / `CustomCache`） | 引用共享 | **显式引用共享**，并发安全由调用方保证 |

**性能约束**：复制只发生在注册、配置与**主动读取**路径（`GetDict` / `GetConfig`），
翻译热路径不做任何 map 复制。

## 4. 配置

```go
func (m *DictManager) SetConfig(config *Config) error // nil = 该实例恢复默认；校验失败返回 ErrInvalidConfig 且不改变当前配置
func (m *DictManager) GetConfig() *Config             // 返回**结构化副本**，永不为 nil；改它不影响运行时
```

| 场景 | 行为 |
| --- | --- |
| Isolated 构造后 | `GetConfig()` 返回构造时复制的快照；包级 `SetConfig` 不影响它 |
| Isolated `SetConfig(c)` | 先按 §2 规则校验；通过后结构化复制并替换本实例配置；**不影响**包级配置与其他实例 |
| Isolated `SetConfig(nil)` | 本实例恢复默认配置（包级不变） |
| Isolated `SetConfig(非法 c)` | 返回 `ErrInvalidConfig` 包装，**当前配置不变** |
| Legacy `m.SetConfig(c)` | 目标与包级相同（影响所有 Legacy 实例），但**入口规则不同**：`m.SetConfig` 会先做 §2 校验并结构化复制；包级 `SetConfig` 保持历史契约（不校验、不复制、完整替换） |
| Isolated `GetConfig()` | 返回结构化副本：修改它不会影响运行时（消除 R1 别名风险）；内部热路径**不经过**这个复制函数 |
| 结构化复制范围 | `Config` 字段、`PreloadDicts` slice、`Middlewares`/`Plugins` slice、
  `TranslatorFactories` map、`Custom` map 各复制一层；`Cache.CustomCache`、插件、翻译器按引用复制 |
| 明确不做 | 不对 `Custom` 里的任意值做通用深拷贝 |
| 并发 | 安全；与翻译并发安全 |

`GetConfig()` 返回的快照**不得就地修改**（与包级一致）。Isolated 的返回值是实例私有副本，
但仍然是快照语义，改了不生效。

## 5. 缓存开关与失效

```go
func (m *DictManager) EnableDBCache(enabled bool)
func (m *DictManager) EnableDictTableCache(enabled bool)
func (m *DictManager) EnableDictTableTwoCache(enabled bool)

func (m *DictManager) ClearDBCache()
func (m *DictManager) ClearDictTableCache()
func (m *DictManager) ClearDictTableTwoCache()
```

| 调用者 | 语义 |
| --- | --- |
| Legacy | **等价包级**：`Enable*` 改的是进程级开关，`Clear*` 让所有 Legacy 实例的对应缓存失效 |
| Isolated | 只影响本实例；`Clear*` 只切换本实例命名空间，**绝不**对 `CustomCache` 调用 `Clear()` |

共享外部缓存的边界（必须在 godoc 写明）：

- 两个 **Isolated** 实例共用同一个 `CustomCache`：键带各自命名空间，互不命中；清理互不影响。
- **Legacy 与 Isolated 共用**同一个 `CustomCache`：Legacy 侧的 `Framework.ClearCache()`
  仍会调用底层 `Clear()`，把**整个存储**清空（包括 Isolated 的键）。命名空间无法阻止整体清空。
  **不承诺**该组合下的强隔离；需要强隔离时请让 Isolated 实例使用独立的缓存对象/前缀视图。

### 5.1 配置变更、后端替换与缓存代次（rev3 新增）

Isolated 实例修改缓存相关配置（`Cache.TTL` / `MaxEntries` / `CustomCache`）、替换后端或清理缓存时：

- 每次后端注册/清理都会发布**新的缓存代次**（沿用现有 nonce 机制，`result_cache.go`）；
- **在途请求**（已读旧代次快照的翻译）只允许读写旧代次，**不得把旧结果写入新代次**；
  旧代次条目自然过期或随命名空间不可达而失效；
- 配置变更（TTL/容量）只影响之后的读写与新建的代次，不追溯重写已缓存条目；
- 验收要求：并发「`SetConfig` / `Clear*` / 替换后端」与正在执行的查询交叉运行时，
  新代次中不得出现来自旧库/旧配置的结果（矩阵 §7.1 第 5 项 + 并发用例）。

## 6. Framework

```go
func NewFrameworkWithManager(manager *DictManager) (*Framework, error)
func (f *Framework) Manager() *DictManager
func (f *Framework) Preload(dictTypes ...string) error
```

| 场景 | 行为 |
| --- | --- |
| `NewFramework(cfg)` | **不变**：Legacy 绑定（`NewDictManager()`）+ 用 `cfg` 做 Init（插件、预加载、内部缓存）；翻译期仍读全局配置 |
| `NewFrameworkWithManager(m)` | 不做任何配置覆盖：翻译走 `m`，预加载从 `m` 的后端取。**包级注册是否影响它取决于 `m` 的模式**：Isolated manager 不受影响；Legacy manager 仍受包级 `Register*` / `SetConfig` 影响（这是 Legacy 的既有语义，Framework 不改变它） |
| `manager == nil` | 返回 `(nil, ErrInvalidRegistration)` 包装；**不回落 Legacy**（否则等于在门面层重新引入隐式回落） |
| 零值 `&DictManager{}` | **拒绝**：视为未初始化实例，返回 `ErrInvalidRegistration` 包装（判据见 §2.1 / §12.2） |
| `Director`/`Manager()` | 只返回组合的 manager，不暴露内部其他字段 |
| `Translate` | 解析到内置 `DefaultTranslateStrategy` 时 → `manager.TranslateWithOptions`（与普通路径完全一致）；自定义策略保持扩展语义；指标只在 Framework 出口记一次 |
| `ClearCache`（Legacy 绑定） | 保持现状：有 `CustomCache` 则 `Clear()`，否则清内部内存缓存 |
| `ClearCache`（`NewFrameworkWithManager` + Isolated） | 只做本实例命名空间失效，不调用共享存储的 `Clear()` |
| `Init`（Legacy 绑定） | 不变：插件与 `PreloadDicts` 来自构造时传入的配置 |
| `Init`（`NewFrameworkWithManager`） | **读所属 Manager 的配置快照**（`m.GetConfig()` 的内部只读等价物）取 `Plugins` 与
  `PreloadDicts` 执行初始化；读的是 manager 的配置，**不存在第二份配置**，也不是空实现 |

### 6.1 预加载

```go
func (f *Framework) Preload(dictTypes ...string) error
```

语义（Owner 已定稿）：

- 逐个 `dictType` 调用 `f.manager` 的字典表后端 `LoadDict`，成功则**覆盖**该字典的预加载快照
  （含写入结果缓存）；`f.Preloaded(dictType, key)` 读取。
- **失败保留原有快照**（不因为一次失败把已有数据清空）。
- 多个字典**依次加载**：失败时立即返回错误，**此前已成功的字典保留结果**。
- 后端未实现 `DictTableLoader` 时返回错误（措辞：`dictTable 后端不支持预加载`）。
- **不新增** `ClearPreload`、异步预加载、定时刷新、并发预加载选项。
- 与 `NewFramework(cfg)` 的 `PreloadDicts` 不冲突：那条路径由 `Init()` 执行，语义相同。

**两种语义必须分开理解（rev3 新增）**：

| 语义 | 保证 |
| --- | --- |
| 预加载**快照**（`f.Preloaded(dictType, key)`） | 成功加载后**完整覆盖**该字典的快照：数据库新增的键可见、**被删除的键消失** |
| 结果缓存**预热** | 只是把本次取到的键写进缓存；**不保证**清掉数据库中已删除的旧键的缓存条目 |

因此"预加载成功"**不等于**"结果缓存被完整刷新"。需要后者时显式调用
`m.ClearDictTableCache()`（或包级 `ClearDictTableCache()`）再预热，并在文档中说明。
两条语义分别有测试：快照覆盖（删除键后 `Preloaded` 返回 false）、预热后旧缓存仍可能命中。

## 7. 错误与 nil 语义总表

| 输入/场景 | 结果 |
| --- | --- |
| `m.Register*` 传 nil / typed nil | `ErrInvalidRegistration` 包装（严格风格） |
| 包级 `Register*` 传 nil | 保持历史行为（不校验、不返回错误） |
| `m.RegisterEnum(name="")` | `ErrInvalidRegistration` |
| `m.SetConfig(nil)` | 恢复默认；不报错 |
| `m.SetConfig(非法配置)` | `ErrInvalidConfig`，当前配置不变 |
| `NewIsolatedManager` 配置非法 | 返回 `(*DictManager)(nil), ErrInvalidConfig` 包装，不返回半初始化实例 |
| Isolated 未注册后端 + 字段带 `dictTable:` 等标签 | 翻译返回 `"dictTable translator not registered"`（与 Legacy 措辞一致），**不回落全局** |
| Isolated 枚举为空 + `enum:` 字段 | 沿用 `enum not found` 错误语义（不回落全局） |
| `NewFrameworkWithManager(nil)` | 返回 `(nil, ErrInvalidRegistration)` 包装；**不回落 Legacy** |
| `NewFrameworkWithManager(&DictManager{})`（未初始化零值） | 同上（判据见 §2.1） |
| `m.Mask` / `m.Translate` 传非指针 | 现有 `ErrNotPointer` 等不变 |
| 未初始化实例上的任何 `m.*` 实例方法 | 视为不变量被破坏：构造/校验路径返回错误；内部读取路径（如 `dm.config()`）**panic**，不隐式回落 Legacy |

## 8. 并发契约

| 方法 | 并发安全 |
| --- | --- |
| 全部 `Translate*` / `Mask` / `BatchTranslate` | 是（与注册并发安全） |
| 实例级 `Register*`、`SetConfig`、`Enable*`、`Clear*` | 是 |
| `GetConfig()` 返回的快照 | 只读；不得就地改 |
| `NewFrameworkWithManager` 之后的 `Framework.Translate` / `ClearCache` | 是 |
| 用户实现（Translator / Middleware / Plugin / CustomCache） | 由实现方负责 |
| 同一输出对象被多个 goroutine 翻译 | 调用方负责（不得并发写同一个目标结构） |

## 9. 兼容性与迁移

| 场景 | 影响 |
| --- | --- |
| 只用包级 API | 无 |
| `NewDictManager()` 用户 | 无（Legacy 绑定等价于今天） |
| `NewFramework(cfg)` 用户 | 无 |
| 想隔离 / 多数据源 | 改用 `NewIsolatedManager` + 实例级注册；枚举、解包器也要在实例上注册 |
| 依赖 `Framework.ClearCache()` 清 DB 缓存 | 现状不变（它本来就不清）；改用 `m.ClearDictTableCache()`（Legacy 下等价包级） |

## 10. 验收映射（详见评估 §7.1）

| 契约条款 | 验收用例 |
| --- | --- |
| §1 模式不可回落 | 矩阵 7（未注册后端不访问全局）、8/9（全局 ResetConfig/RegisterEnum 不影响实例） |
| §3 注册作用域 | 矩阵 1/2（同名枚举不同值、不同库不串用） |
| §5 缓存作用域 | 矩阵 3/3b/4/4b |
| §4 配置隔离 | 矩阵 6 |
| §6 Framework 一致性 | 矩阵 10（默认策略与普通路径一致）、11（旧入口兼容） |
| §8 并发 | 矩阵 12（-race） |
| 后端替换 | 矩阵 5 |

## 11. 明确不做

| 项 | 理由 |
| --- | --- |
| `Mode()` / `IsLegacy()` 查询 | 模式是构造期事实，暴露查询会诱导运行时分支 |
| `ManagerOptions.Enums` | 与 `RegisterEnum` 重复 |
| 通用 `EnableCache(kind, bool)` | 弱类型、易错；用三条显式方法 |
| `TranslateContext.Manager` | D5 已用重定向解决；新增公开字段破坏非键值字面量 |
| `MergeConfig` / 增量配置合并 | 第三态语义，规则复杂 |
| `f.ClearPreload()` | 无明确需求 |
| 删除 `f.cache` | Legacy 兼容实现 |
| 部分隔离（只隔离配置与缓存） | 隔离必须是完整契约 |

## 12. 决策状态

### 12.1 Owner 已决（本轮）

| 事项 | 结论 |
| --- | --- |
| `Framework.Preload(dictTypes ...string) error` | **纳入 v1.4.0**（见 §6.1） |
| `NewFrameworkWithManager(nil)` | 返回 `error`，**禁止回落 Legacy** |
| 实例级 `Register*` 传 nil / typed nil | 返回 `error`，**禁止静默忽略** |
| Legacy 实例级注册作用域 | 枚举/后端/配置/缓存等价包级；**解包器始终作用于所属 Manager** |
| `Isolated.GetConfig()` | 返回结构化副本，不暴露内部可变指针 |
| 实例级 `SetConfig` | 返回 `error`，与构造期同一套校验，失败保留当前配置；保留 `MaxEntries <= 0` 无限容量 |
| 热路径 | 只读内部快照，不调用复制型 `GetConfig()` |
| `NewFrameworkWithManager` 的 `Init()` | 读所属 Manager 配置快照中的 `Plugins` / `PreloadDicts`，不是空实现 |

### 12.2 四项细节已定稿（rev3）

**1）哨兵错误**（导出两个，支持 `errors.Is`）：

```go
var (
	ErrInvalidConfig       = errors.New("dict: invalid config")
	ErrInvalidRegistration = errors.New("dict: invalid registration")
)
```

具体错误一律 `fmt.Errorf("... : %w", ErrInvalidConfig)` 形式，包含**操作名 + 失败原因**；
不要求调用方做字符串匹配。

**2）Manager 初始化判据**：拒绝 `nil` **与未正确初始化的零值** `&DictManager{}`。
判据来自内部 runtime 绑定状态（构造时写入），不做惰性初始化、不隐式回落（见 §2.1）。

**3）`Preload` 错误**（沿用现有风格，不新增哨兵）：

```
dictTable translator not registered
dictTable translator does not support preload (implement DictTableLoader)
```

**4）typed nil 检查**：统一私有函数，仅用于构造、配置校验与注册路径，不进翻译热路径：

```go
func isNilInterface(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Ptr, reflect.Slice:
		return rv.IsNil()
	default:
		return false
	}
}
```

## 13. 完整 API 清单（v1.4.0 新增/变更）

### 13.1 新增导出（20 项）

```go
// 构造
type ManagerOptions struct{ Config *Config }
func NewIsolatedManager(options ManagerOptions) (*DictManager, error)

// 错误哨兵
var ErrInvalidConfig error
var ErrInvalidRegistration error

// 实例级注册
func (m *DictManager) RegisterEnum(name string, enum map[string]string) error
func (m *DictManager) RegisterDBTranslator(translator DBTranslator) error
func (m *DictManager) RegisterDictTableTranslator(translator DictTableTranslator) error
func (m *DictManager) RegisterDictTableTwoTranslator(translator DictTableTwoTranslator) error
func (m *DictManager) RegisterUnWrapper(unwrapper UnWrapper) error

// 实例级配置
func (m *DictManager) SetConfig(config *Config) error
func (m *DictManager) GetConfig() *Config

// 实例级缓存
func (m *DictManager) EnableDBCache(enabled bool)
func (m *DictManager) EnableDictTableCache(enabled bool)
func (m *DictManager) EnableDictTableTwoCache(enabled bool)
func (m *DictManager) ClearDBCache()
func (m *DictManager) ClearDictTableCache()
func (m *DictManager) ClearDictTableTwoCache()

// 门面
func NewFrameworkWithManager(manager *DictManager) (*Framework, error)
func (f *Framework) Manager() *DictManager
func (f *Framework) Preload(dictTypes ...string) error
```

**实施进度**：P1 已新增 6 项、P2 已新增 11 项（合计 17 项），P3 计划新增 3 项
（`NewFrameworkWithManager` / `Manager()` / `Preload`）达到 20 项。
`apibaseline` 实测当前为 **+17 行、其余 0 差异**。

**计数口径**：上面共 **20 项**（1 个类型 + 1 个构造 + 2 个哨兵错误 + 5 个注册方法 +
2 个配置方法 + 6 个缓存方法 + 1 个 Framework 构造 + 1 个 `Manager()` + 1 个 `Preload`）。

`tools/apibaseline` 的行数增量**不在文档里预估**：实现 PR 必须贴出
`go run ./tools/apibaseline -dir . | diff -u tools/apibaseline/baseline-v1.3.3.txt -` 的真实输出，
以结构化 Diff 为准（行数受方法集展开影响，预估没有意义）。

### 13.2 签名/行为不变（明确不动）

`NewDictManager` / `NewFramework` / 全部包级 `Register*` / `SetConfig` / `GetConfig` /
`Translate*` / `Mask*` / `BatchTranslate` / 现有 `Framework` 方法。

## 14. 测试设计（随实现 PR 提交）

| 层 | 文件 | 覆盖 |
| --- | --- | --- |
| 契约单元测试 | `tests/audit/isolated_contract_test.go` | §2 校验规则（每条一个 case）、§3 注册错误、§4 配置副本与失败保留、§7 nil 语义 |
| 隔离验收矩阵 | `tests/audit/isolated_matrix_test.go` | 评估 §7.1 的 12 项（1/2/3/3b/4/4b/5/6/7/8/9/10/11/12） |
| 并发 | `tests/audit/isolated_race_test.go` | 实例级注册/翻译/清缓存并发（`-race`，默认 CI） |
| 兼容回归 | `tests/audit/behavior_test.go`（已存在） | Legacy 行为必须继续全绿 |
| Framework | `tests/audit/framework_contract_test.go` | `NewFrameworkWithManager` 错误路径、`Manager()`、`Preload` 覆盖/失败语义、`Init` 读 manager 配置 |
| API 基线 | `tools/apibaseline` | 只允许出现清单内的新增行，其余必须 0 差异（以实际 Diff 为准） |

**每个新增 API 至少覆盖**：正常路径、错误路径、并发路径、与 Legacy 的对照（同一断言在两模式下取相反结果）。

补充用例（rev3）：

| 用例 | 断言 |
| --- | --- |
| 零值 manager | `NewFrameworkWithManager(&DictManager{})` 返回错误；不 panic |
| 可变 map 所有权 | Isolated 注册后修改原 map 不影响实例；`GetDict` 副本改动不回写；Legacy 保持引用语义 |
| 配置/缓存代次 | 并发 `SetConfig`/`Clear*`/替换后端与在途查询交叉，新代次无旧结果 |
| 预加载 vs 预热 | 删除数据库键后 `Preloaded` 为 false；但结果缓存仍可能命中旧值（两条断言分开写） |
