# v1.4.0 公开 API 契约（设计稿，未实现）

> 文档头：`status: draft for review` · `owner: maintainer` · `last_verified: 2026-12-13`
> 本文只定义**形态与语义**，不包含实现。依据：[架构评估 rev3](architecture-assessment-v1.4.md)、
> [ADR 0002 rev3](adr/0002-runtime-state-ownership.md)。任何实现提交都必须逐条对照本文。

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
| 失败 | 只可能来自配置校验（如负 TTL / 负容量）；返回 `(*DictManager)(nil), error` |

不校验的部分（保持宽容）：`Cache.CustomCache` 的并发安全、插件/翻译器实现的行为。

**为什么没有 `Enums` 字段**：避免"构造参数 + 注册方法"两套入口。枚举一律
`m.RegisterEnum(...)`，与包级 API 同名对称。

## 3. 实例级注册

```go
func (m *DictManager) RegisterEnum(name string, enum map[string]string)
func (m *DictManager) RegisterDBTranslator(translator DBTranslator)
func (m *DictManager) RegisterDictTableTranslator(translator DictTableTranslator)
func (m *DictManager) RegisterDictTableTwoTranslator(translator DictTableTwoTranslator)
func (m *DictManager) RegisterUnWrapper(unwrapper UnWrapper)
```

**模式决定作用域（关键契约）**：

| 调用者 | 实际效果 |
| --- | --- |
| Legacy manager | **等价于对应的包级调用**，影响所有 Legacy 实例（后端/枚举/解包器是进程级共享的，无法局部化） |
| Isolated manager | 只影响本实例 |

这条必须写进 godoc：在 Legacy 实例上"实例级注册"不是隔离，只是就近写法的别名。

其他语义：

| 场景 | 行为 |
| --- | --- |
| `translator == nil` / 接口值为 nil | **no-op**（不注册、不 panic）——与包级函数当前的宽容风格一致 |
| 重复注册同名枚举 | 覆盖（与 `EnumTranslator.Register` 一致） |
| 重复注册同类后端 | 覆盖 + 换缓存命名空间（与包级 `RegisterXxxTranslator` 一致） |
| 注册后已翻译过的类型 | 注册翻译器/枚举会清空本实例的类型元数据缓存（与现有 `RegisterTranslator` 一致） |
| 并发 | 安全；与翻译并发安全（写时复制） |

无返回值：与包级同名函数保持一致，避免出现"包级不返回 error、实例级返回 error"的分裂。

## 4. 配置

```go
func (m *DictManager) SetConfig(config *Config)   // nil = 该实例恢复默认
func (m *DictManager) GetConfig() *Config        // 只读快照，永不为 nil
```

| 场景 | 行为 |
| --- | --- |
| Isolated 构造后 | `GetConfig()` 返回构造时复制的快照；包级 `SetConfig` 不影响它 |
| Isolated `SetConfig(c)` | 结构化复制后替换；**不影响**包级配置与其他实例 |
| Isolated `SetConfig(nil)` | 本实例恢复默认配置（包级不变） |
| Legacy `SetConfig(c)` | **等价于包级 `SetConfig`**（影响所有 Legacy 实例），契约同 R1/R2 |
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

## 6. Framework

```go
func NewFrameworkWithManager(manager *DictManager) *Framework
func (f *Framework) Manager() *DictManager
```

| 场景 | 行为 |
| --- | --- |
| `NewFramework(cfg)` | **不变**：Legacy 绑定（`NewDictManager()`）+ 用 `cfg` 做 Init（插件、预加载、内部缓存）；翻译期仍读全局配置 |
| `NewFrameworkWithManager(m)` | 不做任何配置覆盖：翻译走 `m`，预加载从 `m` 的后端取，包级注册不影响它 |
| `manager == nil` | 返回一个以 `NewDictManager()`（Legacy）为后端的 Framework；不 panic（宽容风格） |
| `Director`/`Manager()` | 只返回组合的 manager，不暴露内部其他字段 |
| `Translate` | 解析到内置 `DefaultTranslateStrategy` 时 → `manager.TranslateWithOptions`（与普通路径完全一致）；自定义策略保持扩展语义；指标只在 Framework 出口记一次 |
| `ClearCache`（Legacy 绑定） | 保持现状：有 `CustomCache` 则 `Clear()`，否则清内部内存缓存 |
| `ClearCache`（`NewFrameworkWithManager` + Isolated） | 只做本实例命名空间失效，不调用共享存储的 `Clear()` |
| `Init` | 插件与 PreloadDicts 仍来自"构造时传入的配置"；`NewFrameworkWithManager` 没有第二份 Config，
  因此它**不执行** `PreloadDicts`，预加载改为显式 `f.Preload(...)`（见 §6.1） |

### 6.1 `NewFrameworkWithManager` 的预加载

不引入"第二份 Config"后，预加载入口需要显式化。**结论**：v1.4.0 只提供
`f.Init()` 的空实现（插件仍来自包级配置？——见下）与显式加载：

```go
// 与现有 PreloadManager 对应，但由调用方显式触发；不新增"清理"方法。
func (f *Framework) Preload(dictTypes ...string) error
```

- 语义：对每个 `dictType`，用 `f.manager` 的字典表后端的 `LoadDict` 拉全量并写入 `f.preloaded`
  与结果缓存；`f.Preloaded(dictType, key)` 读取。
- 与 `NewFramework(cfg)` 的 `PreloadDicts` 不冲突：保留旧入口的 Init 行为。
- **不新增** `f.ClearPreload()` / `f.Clear()`：无明确需求，避免 API 膨胀。

> 待确认（见 §10）：`f.Preload` 是否在 v1.4.0 范围内；若不在，则 `NewFrameworkWithManager` 的
> 预加载仅能通过包级 `NewFramework(cfg)` 完成，隔离实例需自行调用后端的 `LoadDict`。

## 7. 错误与 nil 语义总表

| 输入/场景 | 结果 |
| --- | --- |
| `Register*` 传 nil 接口值 | no-op |
| `RegisterEnum(name="")` | no-op（空名字不注册） |
| `SetConfig(nil)` | 恢复默认；不报错 |
| `NewIsolatedManager` 配置非法（负 TTL/容量） | 返回 error，不返回半初始化实例 |
| Isolated 未注册后端 + 字段带 `dictTable:` 等标签 | 翻译返回 `"dictTable translator not registered"`（与 Legacy 措辞一致），**不回落全局** |
| Isolated 枚举为空 + `enum:` 字段 | 沿用 `enum not found` 错误语义（不回落全局） |
| `NewFrameworkWithManager(nil)` | 用 Legacy manager 构造 |
| `m.Mask` / `m.Translate` 传非指针 | 现有 `ErrNotPointer` 等不变 |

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

## 12. 待 Owner 确认（v1.4.0 实施前）

1. §6.1 的 `f.Preload(dictTypes ...string) error` 是否纳入 v1.4.0；若纳入，是否需要"重复预加载覆盖"语义。
2. `NewFrameworkWithManager(nil)` 的宽容回退（用 Legacy manager）是否接受，还是应当 panic/返回 error。
3. 实例级 `Register*` 传 nil 的 no-op 语义是否接受（备选：panic 以尽早暴露调用错误）。
4. Legacy 实例上调用实例级 `Register*` 时"等价包级"的语义是否接受（备选：返回 error 明确拒绝）。
