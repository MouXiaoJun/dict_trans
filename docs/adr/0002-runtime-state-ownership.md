# ADR 0002：运行时隔离契约 —— Legacy / Isolated 两种显式模式

- 状态：**已接受（Accepted，rev5）—— 契约（[api-contract-v1.4.md](../api-contract-v1.4.md) rev3）已定稿，进入 P1–P5 实施**
- 日期：2026-12-13（rev1）/ rev2（Legacy/Isolated 显式模式）/ rev3（缓存作用域与 API 草案）/ rev4（四项决策定稿）/ **rev5（Accepted：三轮复审通过，契约 rev3 定稿）**
- 相关：[架构可行性评估 rev3](../architecture-assessment-v1.4.md)、[ADR 0001](0001-stay-single-package.md)、[roadmap](../roadmap.md)
- 决策者：maintainer（Owner 已批，三轮复审通过）

## 背景

v1.3.3 完成文件级结构治理后，审计确认真正影响业务数据的状态（枚举、DB 后端、结果缓存、
全局配置）全部是进程级；`NewDictManager()` 只隔离了字典 / 自定义翻译器 / 脱敏格式。
`Framework` 又持有第二份配置，形成"一半全局、一半实例"的语义。

rev1 的方案是"每个组件可空、为空则回落全局"。复审指出该设计不可接受：
**只要遗漏某个组件的初始化，独立实例就会在不知情时访问全局数据源**，
对多租户场景尤其危险——隔离必须是可信的契约，而不是取决于调用方是否配齐。

## 决策

**采用两种显式运行模式，共用一套核心执行引擎。**

| | Legacy | Isolated |
| --- | --- | --- |
| 入口 | `NewDictManager()`（现有） | `NewIsolatedManager(ManagerOptions)`（新增） |
| 枚举 / DB 后端 / 结果缓存 / 配置 | 共享进程级单例 | 全部独立（空集即空集，未注册即报错） |
| 隐式回落全局 | 保留历史行为 | **禁止** |
| 包级 `Register*` / `SetConfig` 是否影响它 | 是 | 否 |

配套规则：

1. **模式在构造时一次性显式绑定**到字段（Legacy 直接指向全局单例），读路径不写
   `nil → 全局` 的分支。
2. `DictManager` 是运行时状态的唯一所有者；包级 API 继续是 `defaultManager` 的薄委托。
3. `Framework` 自身**不持有翻译期配置**；它组合一个 `DictManager`，配置归该 manager。
   `NewFramework(cfg)` 保持现有行为（Legacy 绑定）；新增 `NewFrameworkWithManager` 组合隔离实例。
4. **缓存失效作用域**（rev3 修正）：
   - **Isolated** 的 `Clear*` 只切换本实例的缓存代次，绝不对共享 `CustomCache` 调用 `Clear()`；
   - **Legacy** 的后端是进程级共享的，因此 Legacy manager 的实例级 `Clear*` **等价于包级调用**，
     **影响所有 Legacy 实例**——不得承诺"只影响本实例"；
   - 若 Legacy Framework 与 Isolated manager 共用同一个外部 `CustomCache`，
     Legacy 的 `Framework.ClearCache()` 仍可能调用整个存储的 `Clear()`，
     命名空间机制无法阻止底层存储被整体清空。**这是必须文档化的共享责任边界**，
     并纳入 §验收矩阵（见评估 §7.1 第 3/4 项的加强版）。
5. **配置快照**：Isolated 构造/设置时做结构化复制；旧 `SetConfig` 契约保持不变
   （完整替换、调用方不得就地修改）。不对 `map[string]any` 做通用深拷贝。
6. **D5 修复**：Framework 解析到内置默认策略时走与普通翻译完全相同的一次调用
   （选项 / 中间件 / 错误 / 指标语义一致）；`DefaultTranslateStrategy.Translate` 直接调用时
   使用 `ctx.Manager`，未设置则回落 `defaultManager`。
7. **缺陷与契约变更分开发布**：v1.3.4 只修 D1（解包器竞态）、D4（策略注册无锁）、
   D5（默认策略路径）；v1.4.0 一次交付完整隔离能力，不发布"只隔离一部分"的中间版本。
8. **死配置**（`Cache.Type`、`DBPoolSize`、`TranslatorFactories`、`Plugin.Execute`、
   `BatchMode`）只标 Deprecated，v1.x 不删除。
9. **观测与取消**：`TranslateOptions.Context` 明确为中间件 Metadata（N1），指标保持
   Framework 范围（N2）；热路径不承担观测开销。
10. **不删除 `f.cache`**（rev3 修正）：它是 Legacy `ClearCache` 语义的兼容实现，
    v1.4.0 只新增 Isolated 语义，不强制移除既有私有字段。
11. **不新增 `TranslateContext.Manager`**（rev3 修正）：D5 已用"识别内置默认策略并重定向"
    解决，公开结构体加字段会破坏下游非键值字面量，收益不足。
12. **不允许"部分隔离"作为 Isolated 交付**（rev3 修正）：Isolated 要么完整隔离
    （枚举 / 后端 / 缓存 / 配置 / 解包器全部实例化），要么不发布；不存在"只隔离配置与缓存"
    的降级形态。

## 公开 API 草案（Owner 已确认形态）

```go
// 隔离实例
type ManagerOptions struct {
    Config *Config // 仅此一项；不设重复的注册入口
}

func NewIsolatedManager(options ManagerOptions) (*DictManager, error)

// 实例级注册（与包级同名，方法集扩张已知并接受）
func (m *DictManager) RegisterEnum(name string, enum map[string]string)
func (m *DictManager) RegisterDBTranslator(translator DBTranslator)
func (m *DictManager) RegisterDictTableTranslator(translator DictTableTranslator)
func (m *DictManager) RegisterDictTableTwoTranslator(translator DictTableTwoTranslator)
func (m *DictManager) RegisterUnWrapper(unwrapper UnWrapper)

// 实例级配置
func (m *DictManager) SetConfig(config *Config) // 结构化快照
func (m *DictManager) GetConfig() *Config

// 实例级缓存开关与失效（沿用现有命名，不引入通用 kind 参数）
func (m *DictManager) EnableDBCache(enabled bool)
func (m *DictManager) EnableDictTableCache(enabled bool)
func (m *DictManager) EnableDictTableTwoCache(enabled bool)
func (m *DictManager) ClearDBCache()
func (m *DictManager) ClearDictTableCache()
func (m *DictManager) ClearDictTableTwoCache()

// Framework：只收 Manager，不再接受第二份 Config（避免重新引入双配置源）
func NewFrameworkWithManager(manager *DictManager) (*Framework, error) // nil/无效 manager 返回错误，禁止回落 Legacy
func (f *Framework) Manager() *DictManager
func (f *Framework) Preload(dictTypes ...string) error
```

完整签名、错误与 nil 语义、校验规则、作用域表见 [API 契约 rev2](../api-contract-v1.4.md)。
其中两处按二轮决策修正：**解包器本来就是实例级状态**（Legacy 的 `RegisterUnWrapper` 作用于本实例），
实例级 `Register*` / `SetConfig` 一律返回 `error` 并拒绝 nil / typed nil / 非法输入。

## 依据

- 隔离的本质是"同一套代码、换一整套状态"。只有把状态的所有权一次性交给 manager，
  `Framework` 与包级 API 才能共享同一套语义；逐组件回落会让"独立"变成不可证明的属性。
- 两模式而非一个模式，是为了在不破坏现有行为的前提下提供真正的隔离能力：
  Legacy 保持历史契约，Isolated 才承诺完整隔离。
- 不引入 Engine/Resolver 抽象：隔离用"所有者 + 显式绑定"表达，不需要新接口层。

## 备选方案（含 rev1 废弃项）

| 方案 | 结论 |
| --- | --- |
| rev1：组件可空、为空回落全局 | **废弃**。遗漏初始化即静默访问全局数据源，隔离不可信 |
| 单一模式（所有 manager 都隔离） | 破坏现有行为（枚举/后端/配置无法全局注册），否决 |
| Framework 配置收敛到全局 | 丢失实例能力，与多业务/多数据源目标冲突，否决 |
| 引入 Engine 抽象 + 依赖注入 | 造第二套执行引擎，违反约束，否决 |
| 只加 `SetBackend` 之类全局替换 | 无法多实例并存，否决 |

## 后果

**正面**

- 隔离成为可验证的契约：12 项验收矩阵逐条断言，而不是靠文档提醒。
- 一次改造同时解决枚举 / 后端 / 缓存 / 配置四项限制；Framework 语义可一句话说清。
- Legacy 路径零迁移；Isolated 是纯新增。

**负面 / 需要承担**

- 公开面扩大（约 9 项新增，见评估 §5.2），需要长期维护两套绑定与对应测试矩阵。
- `Framework` 对象同时存在两个构造入口，文档与示例需要明确分工。
- 缓存命名空间 + 实例级失效需要新的测试维度（共享 `CustomCache` 的隔离性）。
- 维护成本上升：每个实例化能力都要有 Legacy/Isolated 双向测试。

## 验收状态

- 三轮评审意见已全部落入契约 rev3：作用域按真实所有权、错误契约（两个哨兵 + `%w`）、
  nil / typed nil / 零值 manager 拒绝、可变 map 复制、缓存代次语义、预加载快照 vs 预热。
- 本 ADR 转为 Accepted；实现按 P1–P5 推进，**每阶段独立 PR、独立验收**，
  不发布部分隔离的中间版本。

## 实施前置条件

1. v1.3.4 先修掉 D1/D4/D5（含把 race 探针转正为默认 CI）。
2. `tools/apibaseline` 基线确立，v1.4.0 期间每次提交都跑 diff。
3. 性能判据预先写死：`allocs/op` 不增加；交替采样不得出现 `p<0.05 且 Δ>5%` 回退；
   **Legacy 与 Isolated 分别测量**。
4. 验收矩阵 12 项全部可执行（现已有 Legacy 部分 12 条特征化测试作为基线）。

## 重新评估的触发条件

- 若 Owner 不接受新增 API 面，则退回"仅修缺陷 + 文档约束"，隔离能力放弃。
- 若业务确认只需单数据源且枚举天然全局，可只实现配置与缓存两项实例化。
- 若 v1.4.0 实施中发现 Isolated 路径性能不可接受，则**暂停发布 v1.4.0**并回到设计阶段；
  不以"只隔离配置与缓存"的部分隔离形态交付（见决策 12）。
