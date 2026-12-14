# 路线图（非承诺）

> 文档头：`status: draft` · `owner: maintainer` · `last_verified: 2026-12-13`
>
> 本页只表达当前意向，**不是发布承诺**。有实际需求再动，不为凑版本号开发。

## 定位

**Go 的零依赖、标签驱动的字段转换与数据治理库**：字典/枚举/DB 字典翻译 + 脱敏，跑在热路径上，
不试图成为业务框架。维护模式优先：Bug、安全、Go 版本兼容。

## v1.3.3 — 工程结构治理（进行中）

- 同包职责拆分（`dict.go`/`backend.go`/`optimizer.go`/`config.go`/`mask.go` → 19 个文件 + `doc.go`）
- 测试命名治理，文档归入 `docs/`，新增 architecture / compatibility / roadmap + ADR
- 约束：公开 API 与行为零变化

## v1.4.0 评估（进行中，不实施）

架构评估已完成：[architecture-assessment-v1.4.md](architecture-assessment-v1.4.md)，
结论记录在 [adr/0002-runtime-state-ownership.md](adr/0002-runtime-state-ownership.md)（状态：提议，待 Owner 决策）。

要点：`DictManager` 成为运行时状态（枚举 / DB 后端 / 结果缓存 / 配置视图）的唯一所有者，
包级 API 继续作为默认实例的薄委托，`Framework` 收敛为门面。评估同时确认了 5 个缺陷
（unwrapper 竞态、`SetConfig` 别名 race、注册丢失更新、策略注册无锁、默认策略走错管理器）。

## 待评估（无排期）

以下按“需要先回答的问题”列出，先说清边界再动手。

### A. 实例隔离补全（已并入上面的 v1.4.0 评估）

现状：`NewDictManager()` 只隔离字典/自定义翻译器/脱敏格式；枚举、DB 后端与结果缓存、
全局配置都是进程级共享（见 [architecture.md §5](architecture.md#5-并发模型)）。

先回答：

1. 多租户场景是否真的需要**每租户不同 DB 字典源**？如果需要，是否接受把 `lookupManager`
   挂到 `DictManager` 上，从而改变 `RegisterDictTableTranslator` 这类包级函数的语义？
2. 枚举是否值得变成实例级？这会引入“两套注册 API”的兼容负担。

### B. 统一执行链路

现状：`Framework.Translate` → `TranslateWithOptions` → `TranslateWith` 三层，`Framework` 的
`config` 与全局配置并存，`Plugin.Execute` 与 translator factory 未接入。

先回答：能否只保留“全局配置 + 可选 Framework 门面”，把 Framework 的独立 config 收敛掉？

### C. 真实数据库集成测试

现状：`sql_backend_test.go` 用自带假 driver 覆盖 SQL 生成与扫描路径；没有连真实 MySQL/PostgreSQL。

触发条件：出现“驱动差异导致的字段类型/占位符/事务行为”问题，或准备支持多方言。
届时建 `tests/integration/`（独立包 + build tag + 环境变量开关）。

### D. 生态集成（按需，独立仓库优先）

GORM/Gin 中间件、Redis 缓存适配。倾向独立模块（`dict-trans-redis` 之类），保持核心零依赖。

### E. 明确不做

- 代码生成（维护成本与用户构建复杂度不划算，当前反射已 ~100ns/次、0 分配）
- AI 翻译（与“确定性字段转换”定位冲突）
- 重量级依赖（ORM、Web 框架）进核心

## 记录在案的已知问题（本轮不修）

| 问题 | 状态 |
| --- | --- |
| 覆盖率存在 1–2 条语句的运行间波动（缓存淘汰 + map 遍历顺序） | 已记录，见 [compatibility.md §3](compatibility.md#3-发布前验收清单) |
| `Performance.DBPoolSize` 已标 Deprecated，但仍留在结构体里 | 兼容保留，等 MAJOR 再删 |
| `TranslateOptions.BatchMode` 未接入 | 兼容保留 |
| `StrategyManager` / `PreloadManager` 的注册方法无锁（仅启动期使用） | 已记录，未修 |
