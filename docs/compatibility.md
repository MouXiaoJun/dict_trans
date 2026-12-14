# 兼容性说明

> 文档头：`status: current` · `owner: maintainer` · `last_verified: 2026-12-13`

## 1. 承诺范围

| 项目 | 承诺 |
| --- | --- |
| import 路径 | `github.com/MouXiaoJun/dict_trans`，不随内部重构变化 |
| 公开 API | 已发布的导出函数 / 类型 / 方法 / 结构体字段保持签名兼容 |
| 行为 | 已文档化的语义保持；未文档化的细节不作为契约 |
| 依赖 | 运行时零第三方依赖；`go.mod` 的 `go` 版本只升不降 |
| 模块布局 | 根 package 只有 `package dict`；若未来引入子包，会先经 ADR |

**不是承诺的部分**：内部文件划分、未导出标识符、日志/错误文案措辞、性能绝对值（只承诺
“无回归”可通过 benchstat 判定）。

## 2. 版本策略

| 版本位 | 触发条件 |
| --- | --- |
| PATCH (v1.x.y) | Bug 修复、安全修复、工程结构治理、文档与 CI。不改公开 API |
| MINOR (v1.x.0) | 新增公开能力，或实质性架构改进；向后兼容 |
| MAJOR (v2.0.0) | 破坏性 API 变更（需要删除/改签名） |

“文件移动影响 git blame 或下游 vendor 布局”**不构成** MINOR 理由——那属于 PATCH 级结构治理。

## 3. 发布前验收清单

每次发布（尤其结构治理类提交）应逐项确认：

| 验收项 | 通过标准 |
| --- | --- |
| 导出符号 | 数量与签名不变（本仓库当前基线：`go doc -all` 规范化后 137 条声明行） |
| Go Doc Diff | 除确有必要的中文/英文注释调整外无差异 |
| 单元测试 | `go test -count=1 ./` 全绿 |
| Race | `go test -count=1 -race ./` 无竞争 |
| Fuzz | `FuzzParseDBTag`、`FuzzMask` 各跑 ≥20s 通过 |
| Benchmark | `benchstat` 同机交替采样，无可复现显著回退 |
| 内存分配 | 核心热路径 `allocs/op` 不变 |
| Examples | `cd examples && go build ./...` |
| CI | Test / Bench / Release（tag）全部通过 |
| 初始化顺序 | 若移动了 `var`/`init()`，确认 `config_global.go` 仍排在 `framework.go` 之前 |

### 性能门禁规则（v1.4.0 起固定）

1. **三方对照**：`v1.3.x 基线` / `当前 Legacy` / `当前 Isolated`，使用同一份 DTO、注册数据、
   缓存状态、调用入口与结果断言。
2. **采样**：`-cpu=1` 与 `-cpu=1,4` 各跑；每项 **≥12 样本**、**3 轮交替**、固定 `-benchtime`。
3. **组合跑只作筛查**：一次跑完全部基准会受热/调度污染（本仓库实测出现过 `+17%` 的假信号）。
   任何被标记（p<0.05 且 Δ>5%）的项必须**按组隔离重测**，报告只采用重测值。
4. **判定**：`allocs/op` 不得增加；`sec/op` 不得出现 `p<0.05 且 Δ>5%` 的可复现回退；
   重测后仍无法判断的，标记**未验证**，不得写成通过。
5. **保留原始输出**：报告需附 benchstat 原始文本。

### 隔离契约（v1.4.0）

- Isolated 实例的枚举 / DB 后端 / 结果缓存 / 配置全部实例独占，**不回落**进程级单例；
  未注册后端返回 `... translator not registered`。
- 实例级 `Clear*` 只切换本实例缓存代次，**不调用**共享 `CustomCache` 的 `Clear()`；
  Legacy 的 `Framework.ClearCache()` 仍保持"清空整个存储"的历史语义。
- 共享同一 `CustomCache` 的 Legacy 与 Isolated 之间**不承诺**强隔离（Legacy 侧清空会影响全部键）。
- `TTL = 0` 时旧代次条目不会自然过期（已接受的生命周期边界，不引入后台清理）。

覆盖率**不是**门禁：本仓库存在运行间波动（同一二进制重复跑会差 1–2 条语句，源于缓存淘汰与
map 遍历顺序），只看趋势不看小数位。

## 4. 已记录的行为变更

### v1.3.2

- `Mask` 对“带 `mask` 格式但不是字符串”的字段（如 `int`）从静默跳过改为**返回错误**；
  单字符姓名由原样返回改为 `*`。两者都是明文泄露，属于安全修复。
- `Mask` 现在会解引用 `*string` / 别名 string 类型；非 nil `interface{}` 装着字符串时报告错误
  （无法就地改写）。
- `Config.Performance.ParallelThreshold` 默认值 100 → 4096（实测交叉点；低于此值并行更慢）。
  显式 `WithParallel()` / `BatchTranslate(items, true)` 行为不变。
- `MaxConcurrency` 接入并行 worker 数；`BatchOptions.Concurrency` 接入单次调用覆盖。
- `GetConfig()` 永不为 nil，`SetConfig(nil)` 恢复默认（此前直接 panic）；
  注册中间件/插件/工厂会发布新配置快照，之后就地修改已设置的 `*Config` 不再生效。
- `dict:` 标签支持整数源字段（与 `enum`/`translate`/`db` 一致，按十进制字符串查表）。
- 并行批量：顶层指针元素也记入 visited 集，“同一指针作为顶层元素重复出现”不再需要调用方去重。

### v1.3.4

- 解包器注册（`RegisterUnWrapper`）改为写时复制：可以与翻译并发调用，行为不变。
- `Framework.Strategies` 的注册/读取加锁：行为不变，只是不再有 data race。
- 注册路径不再持内部锁调用用户代码：`strategy.Name()`、`factory.Type()`、`PreloadManager.Preload`
  的 loader 都在锁外执行。含义：这些回调里可以安全地回调同一个对象（例如在 `Name()` 里查策略），
  且 `Preload` 的 loader 执行期间不再阻塞 `Get`。
- **行为变化（缺陷修复）**：`Framework.Translate` 使用命名默认策略、且该策略即
  `DefaultTranslateStrategy` 时，现在走该 Framework 自己的 manager 与普通翻译路径
  （修复前会绕到 `defaultManager`，通常会得到空结果）。依赖"空结果"的调用方需要复核。

### v1.3.3

- 仅工程结构治理（同包拆文件、测试文件改名、文档归位）。无 API 与行为变更。

## 5. 升级自查

从 v1.3.1 及更早升级到 v1.3.2+ 时检查：

1. 是否有 `Mask(...)` 返回值被忽略？现在可能返回错误（非字符串字段带格式）。
2. 是否有单字符姓名/单字符字段依赖“不脱敏”？
3. 是否依赖 `SetConfig(&cfg)` 之后就地把 `cfg` 改掉再自动生效？（应在改完后重新 `SetConfig`）
4. 生产里是否显式依赖 `TranslateBatch` 在 100 条时并行？（现在阈值 4096，若确实需要并行请显式传 `Parallel: true`）
