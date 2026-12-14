# v1.4.0 架构可行性评估（修订版 rev2）：运行时隔离契约

> 文档头：`status: proposed for review (rev2)` · `owner: maintainer` · `last_verified: 2026-12-13`
> 基线：`main@798e511`（v1.3.3）· 本轮**只做审计与评估**，未修改任何生产代码
>
> **rev3 修订要点**（依据二轮复审）：
> 1. 缓存失效作用域按模式区分：**Legacy 的实例级 `Clear*` 等价于包级**（后端共享），
>    不得承诺"只影响本实例"；共享 `CustomCache` 的边界（Legacy `ClearCache()` 仍可能清空整个存储）
>    明确文档化并纳入验收。
> 2. 删除 `TranslateContext.Manager` 提案（D5 已用"识别内置默认策略并重定向"解决）。
> 3. 不强制删除 `f.cache`（Legacy `ClearCache` 的兼容实现）。
> 4. **不允许"部分隔离"作为 Isolated 交付**；性能不达标则暂停发布，不降级。
> 5. 公开 API 形态按 Owner 确认的草案固定（`ManagerOptions` 仅 `Config`、
>    `NewFrameworkWithManager(manager)` 只收 Manager、实例级缓存沿用现有命名）。
> 6. API 基线工具已补齐泛型约束、值/指针接收者、常量值、嵌入接口、结构体 Tag、类型别名、
>    包身份等检测，并自带正/反向测试；基线由 **v1.3.3 生产源码**重新生成。
>
> **rev2 修订要点**（依据首轮复审意见）：
> 1. 废弃"每组件 nil 回落全局"的设计，改为 **Legacy / Isolated 两种显式运行模式**，共用一套执行引擎。
> 2. D2/D3 重新定性为 **API 设计缺陷与历史兼容风险**（R1/R2），不作 PATCH 缺陷处理。
> 3. `Framework` 明确为门面：**自身不持有翻译期配置**，其 `DictManager` 可以持有自己的配置。
> 4. D5 修复不仅是换 manager，还要保证默认策略**不绕过**普通路径的选项/中间件/错误/指标语义。
> 5. API 基线改为 **AST + go/types 机器可比对**（工具已落地），数量统计降为辅助。
> 6. `TranslateOptions.Context` 与"指标只在 Framework"重新定性为**设计选择**（N1/N2），不是缺陷。
> 7. 探针以**可复现代码**交付（`tests/audit/`），会触发 race 的部分用构建标签隔离。
> 8. 新增 12 项实例隔离验收矩阵，并要求 **Legacy 与 Isolated 分别**做性能测量。

---

## 1. 当前架构与完整调用链路

### 1.1 三层入口，两条执行路径

```
包级 API（defaultManager）                      Framework（自持 manager + config）
  Translate / TranslateWith          │            Framework.Translate
  BatchTranslate / TranslateBatch    │              ├─ ResolveStrategy（命名策略 → 自成一条路径）
  TranslateWithOptions               │              ├─ 否则 TranslateWithOptions（读**全局**中间件）
  Mask / MaskOf                      │              └─ 记录指标（仅此路径）
        │                            │
        └────────────┬───────────────┘
                     ▼
        DictManager.TranslateWith(v, opts...)
          ├─ tryUnwrap（dm.unwrappers，可变切片，无锁）
          ├─ translateSliceOpts → prefetchSlice（GetConfig().BatchQueryThreshold）
          └─ translateStructV
                ├─ getOrCreateConfig（dm.configCache）
                └─ translateField / translateFieldWithTranslator
                       ├─ dict      → dm.loadReg().dicts[...]      ← 实例级
                       ├─ enum      → DefaultEnumTranslator()      ← 进程级单例
                       ├─ translate → dm.loadReg().translators[...] ← 实例级
                       ├─ db        → defaultDBTranslatorManager    ← 进程级单例
                       ├─ dictTable → defaultDictTableManager       ← 进程级单例
                       └─ dictTableTwo → defaultDictTableTwoManager ← 进程级单例
                                              └─ resultCache（GetConfig().Cache）
```

### 1.2 关键事实（代码位置）

| 事实 | 位置 |
| --- | --- |
| 包级 API 只是 `defaultManager` 的薄委托 | `registry.go:9,14,19`、`translate.go:13,23`、`mask.go:24,58`、`options.go:72,104`、`batch.go:19` |
| 三类 DB 后端是包级单例，标签写死用它们 | `backend.go:47-50`、`backend.go:77,112,126` |
| 枚举是包级单例，`enum:` 写死用 `DefaultEnumTranslator()` | `enum.go:17,91`、`metacache.go` |
| 结果缓存挂在后端快照上，不在 manager 上 | `lookup.go:15-24`、`result_cache.go:16-60` |
| 翻译期配置一律 `GetConfig()` | `result_cache.go:36`、`prefetch.go:12`、`options.go:96`、`batch.go:53` |
| `Framework` 自持 `config`，只用于 Init/ClearCache | `framework.go:10-35` |
| 中间件只从全局配置读 | `options.go:121,147` |
| 指标只在 Framework 路径记录 | `framework.go:76-92` |
| `defaultFramework` 在 init 时创建，不随 `SetConfig` 重建 | `framework.go:128-141` |

---

## 2. 运行时状态所有权矩阵

新增"v1.4.0 目标"列：**Legacy** 保持现归属，**Isolated** 全部归 manager。

| 状态 | 现所有者 | 现隔离 | Isolated 目标 | 证据 |
| --- | --- | --- | --- | --- |
| 字典注册表 | 每个 `DictManager`（COW） | ✅ | 同（不改） | A1 |
| 自定义翻译器 | 每个 `DictManager`（COW） | ✅ | 同 | — |
| 自定义脱敏格式 | 每个 `DictManager`（COW） | ✅ | 同 | A11 |
| 内置脱敏格式 | 包级只读 map | 共享无害 | 同 | — |
| 枚举 | 包级 `EnumTranslator` | ❌ | **per-manager** | A2 |
| DB / dictTable / dictTableTwo 后端 | 包级 `lookupManager` ×3 | ❌ | **per-manager** | A3 |
| 结果缓存 | 挂后端快照 | ❌ | **随 per-manager 后端** | A3 |
| 配置 | 包级 `atomic.Pointer[Config]` | ❌ | **per-manager 快照** | A4 |
| 类型元数据 `structConfig` | 每个 `DictManager` | ✅ | 同（内含 translator 绑定，必须实例化） | — |
| 脱敏元数据 `maskConfig` | 每个 `DictManager` | ✅ | 同 | — |
| 解包器 `unwrappers` | 每个 `DictManager`（可变 slice，无锁） | 半 | 同 + **COW 化**（D1） | A9 |
| 预加载 | 每个 `Framework` | ✅ | 同（数据来自所属 manager 的后端） | A5 |
| 指标 | 每个 `Framework` | ✅ | 同（设计选择 N2） | A10 |
| 策略注册表 | 每个 `Framework`（**无锁**） | ✅但无保护 | 同 + **加锁**（D4） | A8 |
| `defaultManager` / `defaultFramework` | 包级 | — | 仅作 Legacy 默认实例 | — |

---

## 3. 问题清单（重新分类）

分类：**D** 确认缺陷（v1.3.4 修）· **R** API 设计缺陷/历史兼容风险（v1.4.0 用新契约解决，旧接口保持）·
**L** 架构限制（v1.4.0 目标）· **N** 设计选择（不是缺陷）· **U** 未验证风险。

### 3.1 D 类：确认缺陷（PATCH 修复，v1.3.4 —— **已在 `fix/v1.3.4-defects` 修复**）

**D1 · `RegisterUnWrapper` 与翻译并发会 race**
- 状态：**v1.3.4 已修复**（并发探针已转正为默认 CI：`tests/audit/race_test.go`）
- 位置 `unwrapper.go:22`（`defaultManager.unwrappers = append(...)`），`translate.go` 的 `tryUnwrap` 遍历同一 slice。
- 证据：`tests/audit/race_probe_test.go::TestRaceD1UnwrapperRegistration`（`-tags auditrace -race`）。
- 定性：**库缺陷**。包文档承诺 "All functions are safe for concurrent use; the registry is copy-on-write"，
  解包器是唯一没进 COW 的注册项。
- 修法：`unwrappers` 改成 `atomic.Pointer[[]UnWrapper]`（或与 registry 合并），注册时 COW，读路径原子 Load。

**D4 · `StrategyManager` 无并发保护**
- 状态：**v1.3.4 已修复**（并发探针已转正为默认 CI：`tests/audit/race_test.go`）
- 位置 `strategy.go:26-48`；`Framework.Strategies` 是公开字段。
- 证据：`TestRaceD4StrategyManagerRegistration`。
- 修法：`RWMutex` 或 COW 快照（与 registry 风格一致）。

**D5 · `DefaultTranslateStrategy` 绕过所属 manager，且自成一条不完整路径**
- 状态：**v1.3.4 已修复**（并发探针已转正为默认 CI：`tests/audit/race_test.go`）
- 位置 `strategy.go:50-61`（直接 `defaultManager.Translate`）。
- 证据：`tests/audit/behavior_test.go::TestDefaultStrategyUsesFrameworkManager` /
  `TestDefaultStrategyHonorsParallelOption` / `TestDefaultStrategyHonorsSkipCacheOption`
  （修复前三条在 `798e511` 上分别得到空结果、并发峰值 0、仍命中缓存）。
- 定性：**库缺陷**，且是 v1.3.2 修"空实现"时引入的。
- 修法要求（不止换 manager）：
  1. `Framework.Translate` 解析到内置默认策略时，**走与普通路径完全相同的一次调用**
     （`manager.TranslateWithOptions`），从而保留 `Parallel` / `SkipCache` / `Metadata` /
     中间件 / 错误传播语义；
  2. 指标只在 Framework 出口记录一次，不重复计数；
  3. 直接调用 `DefaultTranslateStrategy.Translate(ctx)`（不经 Framework）时行为保持不变
     （等价包级 `Translate`，作用于默认管理器）；**不新增 `TranslateContext.Manager` 字段**
     ——公开结构体加字段会破坏下游非键值字面量，且 D5 用重定向已可解决；
  4. 用户自定义策略维持现有扩展语义（由用户自己决定走什么路径）。

### 3.2 R 类：API 设计缺陷与历史兼容风险（不作为 PATCH 修）

**R1 · `SetConfig` 长期持有调用方对象（别名风险）**
- 位置 `config_global.go:79-87`（`configValue.Store(config)`，不拷贝）。
- 事实：现有文档已明确"设置后不得就地修改传入对象""`GetConfig` 返回的快照不得就地修改"。
  探针（`TestRiskD2SetConfigAliasing`）按**契约反例**使用才触发 race。
- 定性：**API 设计缺陷**——库把调用方可变对象当全局状态持有，契约只能靠文档约束，无法由编译器保证；
  但不是"库自身违反并发安全承诺"。旧接口保持历史契约，**不改变语义**。
- 新契约（Isolated）：构造/设置时**结构化复制**；对外返回独立快照；`CustomCache`、插件、翻译器等
  接口对象按引用复制，其并发安全仍由调用方负责。
- 明确不做：不对 `map[string]any` 里的任意值做通用深拷贝（不可判定、会破坏用户语义）。

**R2 · `SetConfig` 是完整替换，会覆盖增量注册**
- 现象：`RegisterMiddleware` 之后再 `SetConfig(旧快照)`，注册项消失（无告警）。
- 定性：**符合"完整替换"语义**，不是并发缺陷。风险在于两种语义（替换 / 增量）没有在类型层面区分。
- 处理：文档明确"`SetConfig` = 完整替换"；Isolated 模式提供 `m.SetConfig`（替换）与注册方法（增量），
  并在 `CHANGELOG` 与 `docs/compatibility.md` 写明顺序语义。**不引入 MergeConfig 之类的第三态**。

### 3.3 L 类：架构限制（v1.4.0 解决）

| 编号 | 限制 | 证据 | Isolated 下的目标 |
| --- | --- | --- | --- |
| L1 | 枚举无法按实例隔离 | A2 | per-manager `EnumTranslator` |
| L2 | DB 后端与结果缓存无法按实例隔离；包级 `Clear*Cache` 波及所有实例 | A3 | per-manager `lookupManager` ×3；实例级 `Clear*` 只换自己的命名空间 |
| L3 | 配置无法按实例覆盖（TTL/容量/阈值） | A4 | per-manager 配置快照 |
| L4 | Framework 与全局配置"劈叉"（Init 用 `f.config`，翻译用全局） | A5 | Framework 自身不持翻译期配置；配置归 manager |
| L5 | `Framework.ClearCache()` 不触及 DB 结果缓存 | A14 | 语义按模式明确：Legacy 保持，Isolated 只做本实例命名空间失效 |

### 3.4 N 类：设计选择（明确**不是**缺陷）

| 编号 | 事实 | 理由 |
| --- | --- | --- |
| N1 | `TranslateOptions.Context` 是 `map[string]any`，作为中间件 Metadata，不能取消请求 | 命名有歧义，但语义已在文档写明；真正的取消入口是 `TranslateWith(WithContext)`（A16 证明其有效）。未来如需 ctx 传播，**新增**入口，不复用该字段 |
| N2 | 指标只在 `Framework.Translate` 记录 | 普通翻译是热路径（~100ns/op），不应为观测承担额外开销；Isolated/Legacy 均保持 |
| N3 | `Framework.config.Cache` 不影响翻译缓存 | 归入 L4 处理（配置所有权），不单列缺陷 |

### 3.5 U 类：未验证风险（保留，实施前需专项验证）

1. `resultCache` 的 key 含后端代次 nonce（`result_cache.go:27-32`）：共享 `CustomCache` 时旧条目只能靠 TTL 回收，长时间运行的内存曲线未测。
2. `prefetch` 的错误路径：批查失败只保留最后一次错误，部分成功结果已写入缓存（未测"后端部分失败"语义）。
3. `dictTableTwo` 未命中要两次往返（类型校验 + 数据），高并发往返放大未测。
4. 并行批量共享 visited 锁的伸缩性只在 20k 规模有单点数据。
5. 元数据缓存以 `reflect.Type` 为键且无上限，动态类型（`reflect.StructOf`）场景会无界增长。

---

## 4. 目标架构：明确的运行时隔离契约

### 4.1 两种模式，一套引擎

| 行为 | **Legacy**（`NewDictManager()`，现有入口） | **Isolated**（新增入口） |
| --- | --- | --- |
| 创建方式 | `NewDictManager()` / 包级 API 的默认实例 | `NewIsolatedManager(opts)` |
| 内存字典 | 独立 | 独立 |
| 枚举 | 全局共享 | **独立**（空集而非回落） |
| DB 后端 | 全局共享 | **独立**（未注册即报错） |
| 结果缓存 | 全局共享 | **独立** |
| 配置 | 读全局快照 | **实例快照**（构造时拷贝） |
| 未注册 DB 后端 | 保持现有行为（返回 `xxx translator not registered`） | 同样报错，**不得回落全局** |
| 隐式回落全局 | 保留历史行为 | **禁止** |
| 包级 `Register*` / `SetConfig` 是否影响它 | 是 | **否** |

**关键实现约束（禁止"逐组件隐式回落"）**：模式在构造时**一次性绑定**，绑定结果显式写入字段，读路径不做
`nil → 全局` 判断。

```go
// 示意：两个构造器，同一套字段；没有 nil 回落分支
type DictManager struct {
    // 已有
    reg             atomic.Pointer[registry]
    configCache     map[reflect.Type]*structConfig
    maskConfigCache map[reflect.Type]*maskConfig
    unwrappers      atomic.Pointer[[]UnWrapper] // D1 修复后
    // 新增：显式绑定，构造时确定
    legacy  bool                    // 仅用于少数需要区分语义的分支（如 Clear 的作用域）
    enums   *EnumTranslator         // Legacy: defaultEnumTranslator; Isolated: 新建
    lookups [3]*lookupManager       // Legacy: default*; Isolated: 新建
    cfg     func() *Config          // Legacy: GetConfig;  Isolated: 自己的快照
}

func NewDictManager() *DictManager {            // Legacy，行为不变
    return newManager(defaultEnumTranslator, defaultLookups, GetConfig)
}
func NewIsolatedManager(opts ManagerOptions) (*DictManager, error) { /* 全部新建 */ }
```

`cfg` 用函数字段而非指针字段，是为了让 Legacy 继续"看到"之后的 `SetConfig`（保持兼容），
而 Isolated 闭包在自己的快照上（互不影响）。代价是每处配置读取一次间接调用；
配置读取都不在"每个字段"的热路径上（预取/批量/缓存存取），需按 §7 实测。

### 4.2 配置所有权

| 场景 | 契约 |
| --- | --- |
| 包级 `SetConfig` / `GetConfig` | 保持 R1/R2 的现有契约（完整替换；调用方不得就地改） |
| Isolated 构造 `ManagerOptions.Config` | **结构化复制**成独立快照；之后包级 `SetConfig` 不影响它 |
| `m.SetConfig(cfg)`（新增） | 复制后替换本实例快照 |
| 实例注册（`m.RegisterDict` / 新增的实例级 `Register*`） | 增量，互不覆盖 |
| 接口对象（`CustomCache`、`Plugin`、`Translator`） | 按引用复制；并发安全由调用方保证（文档写明） |
| 深拷贝范围 | 只做**结构化**复制（字段、slice、map 一层），不对 `map[string]any` 做通用深拷贝 |

### 4.3 缓存失效作用域（严格）

| 调用 | Legacy | Isolated |
| --- | --- | --- |
| 包级 `ClearDBCache` / `ClearDictTableCache` / `ClearDictTableTwoCache` | 影响所有 Legacy 实例（现状） | **不受影响** |
| 实例级 `m.ClearDBCache()` 等（新增） | **等价于包级调用，影响所有 Legacy 实例**（后端是进程级共享的，不能承诺局部生效） | 只换本实例命名空间 |
| `Framework.ClearCache()`（Legacy 绑定） | 保持现状：有 `CustomCache` 则调用 `Clear()`（可能清空整个共享存储） | 不适用（Isolated 用实例级 `Clear*`） |
| `Framework.ClearCache()`（Isolated 绑定，`NewFrameworkWithManager`） | 不适用 | **只做本实例命名空间失效**，绝不调用共享存储的 `Clear()` |

命名空间机制沿用现状：每次后端注册/清空都生成新的 nonce（`result_cache.go:27-32`），
旧条目不可达、按 TTL 回收。

**共享外部缓存的边界（必须文档化）**：若 Legacy Framework 与 Isolated manager 共用同一个
`CustomCache`，Legacy 的 `ClearCache()` 仍会调用底层 `Clear()` 把整个存储清空——
随机命名空间只能隔离**键**，不能阻止**整体清空**。因此：

- 不承诺"共享同一 `CustomCache` 时两种模式互不影响"；
- 需要强隔离的场景，`CustomCache` 也应当按实例分开（或使用带前缀的存储视图）；
- 验收矩阵第 3/4 项增加"Legacy 侧 `ClearCache()` 对 Isolated 的影响"用例，断言**已知的坏行为**
  （即记录该边界），而不是假装安全。

### 4.4 Framework 的定位与两个构造入口

- `Framework` **自身不持有翻译期配置**。它只组合：一个 `DictManager` + 初始化期配置
  （`Plugins` / `PreloadDicts` / 是否启用指标）+ `PreloadManager` + `PerformanceMonitor` + `StrategyManager`。
- `NewFramework(cfg)`：**Legacy 绑定**——`manager = NewDictManager()`（Legacy 模式），
  `cfg` 仅用于 `Init()`（插件、预加载、是否创建内部 cache）。行为与今天**完全一致**（含 `ClearCache`）。
- `NewFrameworkWithManager(m *DictManager)`（新增）：**Isolated 绑定**，**只接收 manager**，
  不接受第二份 `Config`（避免重新引入双配置源）。预加载走 `m` 的后端，翻译走 `m`，
  包级注册不影响它；`Framework.Manager()` 返回所组合的 manager。
- `Framework.Translate`：解析策略 →
  - 内置默认策略 → **直接走 `m.TranslateWithOptions(v, opts)`**（唯一执行路径，语义完整）；
  - 用户自定义策略 → 保持现有扩展语义（用户自己决定路径）。
  指标在 Framework 出口记录一次。
- **不删除 `f.cache`**（`framework.go:38-42`）：它是 Legacy `ClearCache` 语义的既有实现，
  删除属于无必要的兼容性风险。v1.4.0 只新增 Isolated 的缓存作用域语义（§4.3），不动 Legacy 实现。

### 4.5 组件归属与"可共享 / 必须隔离"的判定

| 数据 | 判定 | 理由 |
| --- | --- | --- |
| 字段索引、标签解析、嵌套判定（`fieldStep`/`nestedKind` 等纯数据） | **可共享**（但当前仍每实例一份） | 无运行时引用，共享安全 |
| `structConfig` / `maskConfig` | **必须隔离** | 内含 translator 实例与自定义格式函数，绑定实例运行时 |
| `visitKey` / visited 集 | 每次调用私有 | 生命周期 = 一次翻译 |
| 枚举表 | **必须隔离**（Isolated） | 业务数据，跨租户不可共享 |
| 结果缓存 | **随后端隔离** | 缓存的是后端数据 |
| 配置 | **必须隔离**（Isolated） | 影响行为（TTL/容量/阈值） |
| 内置脱敏格式表 | **共享** | 只读常量表 |

**明确不做**：把"纯数据元数据"抽成跨实例共享层（决策 7）——解析成本一次性，收益 < 复杂度。

---

## 5. API 与行为兼容性

### 5.1 机器可比对的 API 基线（工具已落地）

| 位置 | 说明 |
| --- | --- |
| `tools/apibaseline/` | stdlib-only 的 `go/ast` + `go/types` 工具，输出**规范化单行条目**，覆盖：函数签名（含变参、**泛型约束**）、类型底层、**别名 vs 定义类型**、导出结构体字段（**含 struct tag**）、**接口嵌入 + 完整方法集**、**值/指针接收者分别标注**、常量（**含值**）、变量；类型身份用**包路径**限定（避免同名包混淆） |
| `tools/apibaseline/main_test.go` | 工具自身的正/反向测试：泛型约束、接收者、常量值/类型、嵌入接口、struct tag、别名、同名包身份 7 项**必须检出**；非公开变更**不得**产生差异 |
| `tools/apibaseline/baseline-v1.3.3.txt` | 由 **v1.3.3 生产源码（`798e511`）** 生成的基线（138 行）；不得用待验收代码充当基线 |
| 用法 | `go run ./tools/apibaseline -dir . > /tmp/api.txt && diff -u tools/apibaseline/baseline-v1.3.3.txt /tmp/api.txt` |

自测：见上表 `main_test.go`（7 项检出 + 1 项反向）；另在副本包上验证过"新增结构体字段 + 函数改变参"
能被精确报出，其余行零噪音。

数量统计降为辅助：生产导出顶层声明 92 + 导出方法 57 = **149**；唯一导出名 121；
导出结构体字段 49；接口方法 24。早期"197"的口径是 `grep` 跨**全部** `*.go` 求和，
其中 105 个是测试文件里的 `TestXxx`/`BenchmarkXxx`/`TestUser`，不属于公开 API。

### 5.2 新增 API 清单（Owner 已确认形态）

| 新增项 | 说明 |
| --- | --- |
| `type ManagerOptions struct { Config *Config }` | 只有 `Config` 一项；枚举等一律走注册方法，避免重复初始化入口 |
| `NewIsolatedManager(ManagerOptions) (*DictManager, error)` | Isolated 模式的唯一入口 |
| `m.RegisterEnum / RegisterDBTranslator / RegisterDictTableTranslator / RegisterDictTableTwoTranslator / RegisterUnWrapper` | 实例级注册，与包级同名（方法集扩张已知并接受） |
| `m.SetConfig(*Config) / m.GetConfig() *Config` | 实例配置快照 |
| `m.EnableDBCache / EnableDictTableCache / EnableDictTableTwoCache` | 沿用现有命名，**不引入通用 kind 参数** |
| `m.ClearDBCache / ClearDictTableCache / ClearDictTableTwoCache` | 同上；Legacy 下等价包级（见 §4.3） |
| `NewFrameworkWithManager(*DictManager) *Framework` | **只收 Manager**，不收第二份 Config |
| `*(Framework).Manager() *DictManager` | 只返回所组合的 manager |

**明确不新增**：`TranslateContext.Manager`（D5 已用重定向解决）、Engine/Resolver 抽象、
`MergeConfig`、`Mode()` 查询、通用 `EnableCache(kind, bool)`、预加载清理入口。

### 5.3 行为兼容性矩阵

| 变更 | 影响 |
| --- | --- |
| D1/D4/D5 修复 | 不改签名；D5 会让"命名策略 + Framework"场景从"空结果"变为"正确结果"（缺陷修复） |
| `NewDictManager()` | 行为不变（Legacy 绑定 = 今天的行为） |
| 包级 API | 行为不变 |
| `NewFramework(cfg)` | 行为不变（保留 `ClearCache` 语义、保留"翻译期用全局配置"的历史行为） |
| `NewFrameworkWithManager` | 新增，不参与兼容 |
| `DefaultTranslateStrategy.Translate` 直接调用 | 行为不变：等价包级 `Translate`（作用于默认管理器）；经 `Framework.Translate` 时被重定向到该 Framework 的 manager |
| `SetConfig` | 语义不变（R1/R2 保持），只在文档中明确"完整替换 + 不得就地改" |
| `f.cache` 保留 | 私有字段不改（Legacy `ClearCache` 兼容实现） |

### 5.4 待明确的行为细节（实施时用测试固定）

1. Isolated 模式下 `dictTable:` 未注册后端 → 返回 `dictTable translator not registered`（与 Legacy 一致措辞）。
2. Isolated 模式下枚举空集 → 沿用现有"enum not found"错误语义（不回落全局）。
3. 实例级 `Clear*` 是否也清元数据缓存（`configCache`）？—— **不清**（元数据与后端无关）；只有注册翻译器/枚举才清。
4. `FrameworkWithManager` 的 `ClearCache` 是否清预加载？—— 只清结果缓存命名空间；预加载数据显式 `f.Clear()`。

---

## 6. 迁移策略

1. **Legacy 零迁移**：默认路径、包级 API、`NewDictManager()`、`NewFramework(cfg)` 全部不变。
2. **Isolated 纯新增**：需要隔离的项目改用 `NewIsolatedManager` + 实例级注册；
   迁移检查清单：枚举来源、DB 后端、缓存开关/失效、配置覆盖、解包器。
3. **不发布半成品**：配置快照、后端隔离、枚举隔离属于同一套能力，**随 v1.4.0 一次交付**，
   不提供"只能隔离一部分"的中间版本。
4. **死配置**：`Cache.Type`、`Performance.DBPoolSize`、`Extensions.TranslatorFactories`、
   `Plugin.Execute`、`TranslateOptions.BatchMode` 只标 Deprecated 并写明"未接入"，**v1.x 不删除**。
5. **兼容性验收**：`tools/apibaseline` 基线 diff 必须为空（除新增行）；`tests/audit` 的 Legacy
   特征化测试必须全绿；Isolated 行为另建 `*_isolated_test.go`。

---

## 7. 性能风险与验证方案（Legacy / Isolated 分别测）

| 风险 | 估计 | 验证 |
| --- | --- | --- |
| 配置读取改为 `cfg()` 间接调用 | 每次调用/每批一次，非每字段 | `BenchmarkTranslateSingle/Batch`（Legacy）+ Isolated 版；benchstat 交替采样 |
| 显式绑定后多一次指针解引用（`lookups[i]`） | DB 路径才有，内存字典路径不变 | 同上 |
| 解包器 COW（D1） | 注册路径多一次小拷贝 | 注册相关测试；启动期不计热路径 |
| Isolated 元数据不共享 | 每实例首次访问多一次解析（µs 级、一次性） | 临时探针，不进仓库 |
| 实例级缓存命名空间 | 与现状相同机制 | 现有 cache 测试 + 新矩阵 |

**硬判据**：`allocs/op` 不得增加；`sec/op` 在交替采样下不得出现 `p<0.05 且 Δ>5%` 的回退；
**Isolated 路径必须单独给出数字**（不能只证明 Legacy 无回退）。

### 7.1 验收矩阵（12 项，落地为 `tests/audit/*_isolated_test.go`）

| # | 场景 | 预期 |
| --- | --- | --- |
| 1 | A/B 注册同名枚举、不同值 | 各自返回自己的值 |
| 2 | A/B 连接不同后端、相同查询键 | 不串用数据 |
| 3 | A/B（均为 Isolated）共用同一个 `CustomCache` | 键命名空间隔离（互不命中） |
| 3b | Legacy 与 Isolated 共用同一个 `CustomCache` | **记录已知边界**：Legacy `ClearCache()` 会清空整个存储；文档化、不承诺互不影响 |
| 4 | Isolated A 清空缓存 | Isolated B 不受影响 |
| 4b | Legacy 实例级 `Clear*` | 等价包级：影响所有 Legacy 实例（文档化，不承诺局部） |
| 5 | A 替换 DB 后端 | 旧请求不污染新后端缓存 |
| 6 | A 改配置 | B 不受影响 |
| 7 | Isolated 未注册后端 | 报错，不访问全局后端 |
| 8 | 全局 `ResetConfig` | 不影响 Isolated 实例 |
| 9 | 全局 `RegisterEnum` | 不影响 Isolated 实例 |
| 10 | Framework 默认策略与普通路径 | 翻译行为一致（含 Parallel/SkipCache/Metadata/错误/指标一次） |
| 11 | 旧调用方式（包级 / `NewDictManager` / `NewFramework(cfg)`） | 行为与 v1.3.3 一致（`tests/audit/behavior_test.go` 为证） |
| 12 | 新实例并发注册与翻译 | `-race` 无报告 |

---

## 8. 实施计划

| 阶段 | 版本 | 内容 | 门禁 |
| --- | --- | --- | --- |
| P0 | **v1.3.4** | 修 D1（解包器 COW）、D4（策略注册加锁）、D5（默认策略走完整路径）；补长期回归测试（race 探针转正） | `-race` 全绿；基线 diff 仅新增；Legacy 行为不变 |
| P1 | v1.4.0 | 隔离契约落地：Legacy/Isolated 显式绑定、`ManagerOptions`、配置快照、初始化顺序 | 模式绑定无 nil 回落；单元 + race |
| P2 | v1.4.0 | 实例化枚举、DB 后端、结果缓存、解包器、实例级 `Clear*`/`Enable*` | 矩阵 1–9 |
| P3 | v1.4.0 | Framework 接入（`NewFrameworkWithManager`、默认策略统一路径、`ClearCache` 作用域） | 矩阵 10–11 |
| P4 | v1.4.0 | 架构验收：矩阵 12、真实数据库验证、API 基线复核、Race/Fuzz/Benchmark（双路径） | 全部矩阵 + 性能判据 |

P0 与 P1–P4 分开发布：**P0 只修缺陷，不改契约**；v1.4.0 一次交付完整隔离能力。

---

## 9. 决策记录

### 9.1 Owner 已决策（本修订采纳）

| # | 决策 |
| --- | --- |
| 1 | 允许新增必要的公开 API，严格控制数量（见 §5.2 清单） |
| 2 | 采用显式 Legacy / Isolated 两种模式，共用一套执行引擎；**禁止逐组件隐式回落全局** |
| 3 | `NewDictManager()` 保持现有行为；新增独立实例构造入口，完整隔离枚举/后端/缓存/配置/注册表/解包器 |
| 4 | `SetConfig` 保持历史契约；新实例采用配置快照语义；D2/D3 重新定性（R1/R2），不作 PATCH 缺陷 |
| 5 | Framework 收敛为 Manager 门面，但**不丢失实例配置能力**；旧入口保持兼容 |
| 6 | 独立实例必须支持实例级后端/枚举注册、缓存开关与失效；共享 `CustomCache` 时不得跨实例清理 |
| 7 | D5 修复要求：默认策略不得绕过普通路径的选项、中间件、错误处理、指标语义 |
| 8 | 死配置只标 Deprecated，v1.x 不删除 |
| 9 | `TranslateOptions.Context` 是 Metadata（N1）；指标保留在 Framework（N2），不加热路径开销 |
| 10 | API 基线用 AST/`go/types`（已落地），计数仅辅助 |
| 11 | 探针作为可复现交付物；会触发 race 的独立归档、不进默认 CI |
| 12 | 补完整验收矩阵；Legacy 与 Isolated 分别做性能与分配测量 |

### 9.2 已决结论（二轮复审）

| 事项 | 结论 |
| --- | --- |
| 入口形态 | `NewIsolatedManager(ManagerOptions)` |
| `ManagerOptions` 字段 | 仅 `Config`；枚举等走注册方法 |
| 实例级缓存 | 沿用 `EnableDBCache` / `ClearDBCache` 等现有命名，**不用通用 kind 参数** |
| `Framework.Manager()` | 暴露，只返回所组合的 manager |
| `NewFrameworkWithManager` | 只收 Manager，不收第二份 Config |
| 实例级与包级同名方法 | 接受方法集扩张 |
| 实例级 `RegisterUnWrapper` | 需要 |
| `TranslateContext.Manager` | **不新增** |

**实施阶段仍需固定的细节**（写进 v1.4.0 API 契约专项文档，不阻塞 v1.3.4）：
nil 输入、错误返回形态、以及在 Legacy 实例上调用实例级方法的行为（等价包级 vs 报错）。

---

## 10. 明确不值得改造

| 项目 | 结论 |
| --- | --- |
| 拆 `internal/` / 子包 | 见 [ADR 0001](adr/0001-stay-single-package.md)：缺少稳定边界 |
| 元数据跨实例共享 | 解析一次性，收益 < 复杂度 |
| `BatchQueryOptimizer` / `PreloadManager` / `PerformanceMonitor` | 职责清晰、有锁，保持现状 |
| `table_config` SQL 构建 | 表名/字段名来自开发者配置、值已参数化；需要的是配置校验，不是重构 |
| 内置脱敏格式表 | 只读无状态，无需实例化 |
| 翻译与脱敏的"统一遍历引擎"抽象 | 已共享 `walk`；业务语义不同，再抽象=第二套引擎 |
| 代码生成 / unsafe 优化反射 | ~100ns/次、0 分配，收益不足（见 [performance.md](performance.md)） |
| 合并 `TranslateBatch` / `BatchTranslate` | 破坏 API；阈值差异已文档化 |
| `dictTableTwo` 类型校验往返 | 业务语义需要；缓存类型表风险大于收益 |
| 覆盖率门禁 | 运行间波动 1–2 条语句（见 [compatibility.md](compatibility.md)） |
| `Framework` 指标的全局化 | N2：热路径不承担观测开销 |

---

## 附录 A · 探针交付物（可复现）

> v1.3.4 起：D1/D4 探针已转正（`tests/audit/race_test.go`，默认 CI 执行）；
> R1 风险探针保留在 `tests/audit/risk_test.go`（`auditrace` 标签）。

| 文件 | 内容 | 是否进 CI |
| --- | --- | --- |
| `tests/audit/behavior_test.go` | 12 个 Legacy 行为特征化测试（字典隔离、枚举共享、后端单例与 last-write-wins、包级 Clear 波及全局、配置全局、`SetConfig` 替换语义、Framework 双配置源、`ClearCache` 作用域、指标范围、`TranslateOptions.Context`=Metadata、`WithContext` 可取消、D5 缺陷特征化） | ✅ 默认执行 |
| `tests/audit/race_probe_test.go` | 3 个 race 探针（D1、D4、R1） | ❌ `//go:build auditrace`，需显式 `-tags auditrace -race` |

```bash
# 行为特征化（默认 CI 也会跑）
go test -count=1 ./tests/audit/

# 会触发 race 的探针（v1.3.4 修复后应干净通过，可考虑转正）
go test -tags auditrace -race -count=1 -run TestRace ./tests/audit/
go test -tags auditrace -race -count=1 -run TestRisk ./tests/audit/
```

当前结果（v1.3.3）：`auditrace` 下 3 个用例共报 5 处 `DATA RACE`，与 §3.1/§3.2 的定性一致。

## 附录 B · API 基线用法

```bash
go run ./tools/apibaseline -dir . > /tmp/api.txt
diff -u tools/apibaseline/baseline-v1.3.3.txt /tmp/api.txt   # 期望：仅新增行
```

工具自测（已在临时副本验证）：新增结构体字段、把函数改为变参，均被精确检出，其余行零噪音。

## 附录 C · 审计方法说明

- 审计对象：`main@798e511`（v1.3.3），Go 1.27，Apple M5。
- 探针初版跑在临时 worktree，现已固化为 `tests/audit/`（见附录 A）。
- 证据分级：**已确认**（探针或 `-race` 复现）＞**源码可读事实**（附行号）＞**推断**（未标注即推断）。
- 本轮未验证项：§3.5 的 5 条（U1–U5），需在 P4 前专项验证。
