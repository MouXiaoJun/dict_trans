# 架构说明

> 文档头：`status: current` · `owner: maintainer` · `last_verified: 2026-12-13`（对应 v1.3.3 结构治理）

本库是**单 Package、零第三方运行时依赖**的标签驱动数据转换库。本文说明当前的文件职责分层、
依赖约束，以及新增代码应当落在哪里。设计取舍见 [`adr/`](adr/)。

## 1. 目标与硬约束

| 约束 | 说明 |
| --- | --- |
| 单个 Go Package | 所有权能都在 `package dict` 内；不建子包、不建 `internal/`（理由见 ADR 0001） |
| 公开 API 稳定 | 只做 Bug 修复、安全、Go 版本兼容；不扩大公开面 |
| 零第三方依赖 | 只用标准库；数据库能力通过调用方注入 `*sql.DB` 或自定义翻译器 |
| 翻译尽力而为 | 字典缺失、目标字段不合适都静默跳过；错误只来自翻译器本身 |

## 2. 文件职责

**公开 API 层（入口与类型）**

| 文件 | 职责 |
| --- | --- |
| `doc.go` | 包文档（pkg.go.dev 首页内容） |
| `registry.go` | 字典 / 自定义翻译器的注册与读取（包级 + 实例方法） |
| `translate.go` | `Translate` / `TranslateWith` 入口、结构体与切片遍历、字段回填 |
| `prefetch.go` | 批量前的收集遍历与 DB 预取（N+1 → 每组一次 IN） |
| `batch.go` | `BatchTranslate` 与并行 worker pool |
| `options.go` | 翻译选项：`Option`/`translateOpts`、`TranslateOptions`/`BatchOptions`、`TranslateWithOptions`/`TranslateBatch` |
| `mask.go` | `Mask` / `MaskOf` 入口、脱敏遍历与错误聚合 |
| `enum.go` | 枚举注册与枚举翻译器 |
| `translator.go` | `Translator` 接口与函数适配 |
| `generic.go` | 泛型入口 `TranslateOf` / `BatchTranslateOf` |
| `unwrapper.go` | 包装类型（`Page`/`Result`）解包 |
| `errors.go` | 公开错误值 |

**内部机制（同包、不导出或仅包内使用）**

| 文件 | 职责 |
| --- | --- |
| `manager.go` | `DictManager`、写时复制注册表、`walk`（一次遍历的状态 + 环路 visited） |
| `metacache.go` | 按类型缓存的元数据：`structConfig`/`fieldStep`/`fieldConfig`，遍历步骤预算 |
| `lookup.go` | `lookupManager`（后端 + 缓存装饰器）、`lookupTranslator`、`lookup`/`lookupDirect`/`prefetch`/`preload` |
| `result_cache.go` | 结果缓存封装、命名空间隔离、`cacheGroup` 键编码 |
| `cache_memory.go` | 默认内存缓存实现（TTL、容量） |
| `backend.go` | 三类后端（db / dictTable / dictTableTwo）的可选接口与注册函数 |
| `db_parser.go` | `db:"table=...,key=...,value=..."` 标签解析 |
| `db_translator.go` | `DBTranslator` 接口与函数适配 |
| `dict_table.go` / `dict_table_two.go` | 单表 / 双表字典的 `database/sql` 后端 |
| `table_config.go` | 表结构配置与 SQL 构建（标识符来自配置，值一律参数化） |
| `mask_config.go` | 脱敏元数据、装配错误、嵌套判定 |
| `mask_formats.go` | 内置脱敏算法（phone/idcard/bankcard/email/name/address/…） |
| `config.go` | 配置类型定义（`Config`、`Cache`、`Middleware`、`Plugin`、`TranslateContext`…） |
| `config_global.go` | 全局配置快照（写时复制）、`SetConfig`/`GetConfig`、扩展注册 |
| `metrics.go` | `PerformanceMonitor` / `Metric` |
| `strategy.go` | 翻译策略接口与注册表 |
| `preload.go` | `PreloadManager` 预加载容器 |
| `batch_query.go` | `BatchQueryOptimizer` 批量查询归并 |
| `framework.go` | 高级门面：独立 `DictManager` + 预加载 + 策略 + 指标 |

## 3. 依赖方向

同包内没有 import 图约束，靠**职责方向**约束（从左到右只能单向依赖）：

```
入口(translate/batch/mask)
   ├─> 元数据/遍历(metacache, manager.walk)
   ├─> 查找与缓存(lookup, result_cache, cache_memory)
   │      └─> 后端适配(backend, dict_table*, db_parser, table_config)
   ├─> 脱敏(mask_config, mask_formats)
   └─> 配置快照(config_global)
高级门面(framework) 只调用入口层 + 预加载 + 策略 + 指标
```

规则：

1. **入口层不直接碰后端**。所有 DB 类访问经 `lookupManager`，缓存与命名空间只在那一处处理。
2. **元数据只读**。`structConfig`/`maskConfig` 构建后不可变；注册翻译器会清空配置缓存。
3. **配置只读快照**。读配置一律 `GetConfig()`；写只有 `SetConfig`/注册函数（写时复制）。
4. **脱敏与翻译互不调用**。两者复用遍历思想，但规则与错误语义独立。

## 4. 初始化顺序

- 包级变量按依赖分析初始化，跨文件**同名排序**只影响无依赖时的顺序。
- 全包仅有两个 `init()`：`config_global.go` 建立默认配置快照，`framework.go` 建立默认
  `Framework`。`config_global.go` 文件名排在 `framework.go` 之前，保证 framework 初始化时
  `GetConfig()` 已经可用。**新增 `init()` 时注意这条链。**
- 结构治理只移动声明时，用「旧文件块集合 == 新文件块集合」的机器校验确认没有改动代码。

## 5. 并发模型

| 对象 | 机制 |
| --- | --- |
| 字典 / 自定义翻译器 / 脱敏格式 | 写时复制注册表（`atomic.Pointer[registry]`），读无锁 |
| 枚举 | 写时复制（`atomic.Pointer[map]`） |
| 全局配置 | 写时复制快照（`atomic.Pointer[Config]`），`GetConfig` 永不为 nil |
| 每个类型元数据 | `RWMutex` + 双重检查 |
| 结果缓存 | 每类一份 `resultCache`，随后端替换整体换命名空间 |
| 每次翻译 | `walk` 私有状态；并行时共享 visited 集（带锁） |

已知边界（不要在调用方假设更多）：枚举、DB 后端与结果缓存、全局配置是**进程级共享**，
`NewDictManager()` 只隔离字典 / 自定义翻译器 / 脱敏格式。详见 [README 的隔离边界表](../README.md#instance-isolation-boundary)。

## 6. 新增代码放哪里

| 你想加的东西 | 应该放 |
| --- | --- |
| 新的入口函数 / 标签类型 | `translate.go` + `metacache.go`（元数据）+ 必要时 `registry.go` |
| 新的数据源适配 | `backend.go`（接口与注册）+ 新文件 `xxx_backend.go`；查询归一到 `lookup.go` |
| 新的脱敏格式 | 内置格式表 `mask_formats.go`；用户自定义走 `RegisterMaskFormat` |
| 新的缓存策略 | `cache_memory.go` 或经 `Cache` 接口在调用方实现 |
| 高级封装 / 观测 | `framework.go`、`metrics.go`、`strategy.go` |

新增文件时请同步更新本文的职责表，否则文档会再次漂移。

## 7. 验证手段

| 项目 | 命令 |
| --- | --- |
| 公开 API 无变化 | `go doc -all . > /tmp/after.txt` 后与基线比对 |
| 行为无变化（重构） | `go test -count=1 -race ./` + 块集合一致性校验 |
| 性能无回退 | `benchstat before.txt after.txt`（同一机器、同一 Go 版本、交替采样） |
| 模糊测试 | `go test -run xxx -fuzz FuzzMask`、`-fuzz FuzzParseDBTag` |
| 兼容性清单 | [compatibility.md](compatibility.md) |
