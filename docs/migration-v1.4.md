# v1.4.0 迁移指南（从 v1.3.x 升级）

> 文档头：`status: draft for review` · `owner: maintainer` · `last_verified: 2026-12-13`

## 0. 一句话结论

**不使用新 API 的项目无需改动**：包级 API、`NewDictManager`、`NewFramework(cfg)` 的行为与
v1.3.4 一致。v1.4.0 只新增能力（隔离实例 + 3 个门面方法），公开面从 0 增长到批准的 20 项。

## 1. 你会得到什么

| 能力 | 入口 |
| --- | --- |
| 完整隔离实例（枚举 / DB 后端 / 结果缓存 / 配置） | `NewIsolatedManager(ManagerOptions)` |
| 实例级注册（枚举、三类后端、解包器） | `m.RegisterEnum` / `RegisterDBTranslator` / `RegisterDictTableTranslator` / `RegisterDictTableTwoTranslator` / `RegisterUnWrapper` |
| 实例级配置与缓存管理 | `m.SetConfig` / `m.GetConfig` / `m.Enable*Cache` / `m.Clear*Cache` |
| 门面组合隔离实例 + 预加载 | `NewFrameworkWithManager` / `f.Manager()` / `f.Preload` |

## 2. 两种模式怎么选

| 你的情况 | 用哪个 |
| --- | --- |
| 单进程单数据源，启动期注册字典/后端 | `NewDictManager()`（Legacy，行为同 v1.3.4） |
| 多租户 / 多数据源 / 每实例不同缓存策略 | `NewIsolatedManager(...)` |
| 需要预加载、指标、策略扩展 | 再包一层：`NewFrameworkWithManager(m)` |

Legacy 与 Isolated 的差异（**重点**）：

| 状态 | Legacy | Isolated |
| --- | --- | --- |
| 字典 / 自定义翻译器 / 脱敏格式 / 解包器 | 实例级 | 实例级 |
| 枚举 | 进程级共享 | 实例独占 |
| DB 后端 + 结果缓存 | 进程级共享 | 实例独占 |
| 配置 | 读全局 | 实例快照 |
| 包级 `Register*` / `SetConfig` 是否影响它 | 是 | **否** |

## 3. 迁移步骤（以多租户为例）

```go
// 旧：所有租户共享一套注册
dict.RegisterEnum("src", map[string]string{"app": "App 下单"})
dict.RegisterDictTableTranslator(dict.CreateDictTableTranslatorFromDB(db, "sys_dict"))

// 新：每租户一个隔离实例
m, err := dict.NewIsolatedManager(dict.ManagerOptions{})
if err != nil { return err }
err = m.RegisterEnum("src", map[string]string{"app": "App 下单"})
err = m.RegisterDictTableTranslator(dict.CreateDictTableTranslatorFromDB(tenantDB, "sys_dict"))
```

检查清单：

1. **枚举**：原来靠"键前缀"区分的多租户枚举，可以改成实例级注册；包级注册不再影响实例。
2. **DB 后端**：每个租户注册自己的后端；未注册时翻译会报
   `dictTable translator not registered`（不会回落全局）。
3. **配置**：`m.SetConfig(cfg)` 会做结构化复制并**保守失效**三类缓存；`m.GetConfig()` 返回副本。
4. **解包器**：`m.RegisterUnWrapper` 只作用于该实例；原来用包级 `RegisterUnWrapper` 的代码保持原行为。
5. **预加载**：`NewFramework(cfg)` 的老写法仍按 `cfg.PreloadDicts` 工作；隔离实例用
   `NewFrameworkWithManager(m)` + `f.Preload(...)`（或把 `PreloadDicts` 写进 `m` 的配置再 `f.Init()`）。

## 4. 行为变化与注意事项

| 项 | 说明 |
| --- | --- |
| 新增 20 项公开声明 | 无删除、无签名变更；`go doc` 基线可用 `tools/apibaseline` 比对 |
| Legacy 实例的 `m.RegisterEnum` / `m.RegisterDBTranslator` / `m.Enable*Cache` / `m.Clear*Cache` | **等价包级操作**（后端共享），godoc 已写明；解包器例外，始终作用于本实例 |
| 实例级 `Clear*`（Isolated） | 只切换本实例缓存代次，**不会**清空共享 `CustomCache`；Legacy 的 `Framework.ClearCache()` 仍会清空整个存储（历史语义） |
| `TTL = 0` | 不新增后台清理；旧代次的外部缓存条目不会自然过期，属已记录的生命周期边界 |
| 预加载快照 vs 预热 | 快照成功即完整覆盖（删除的键会消失）；预热不保证清掉旧条目，需要时显式 `ClearDictTableCache()` |
| 零值 `DictManager` | 不可用（内部 map 未初始化）；`NewFrameworkWithManager(&dict.DictManager{})` 会返回错误 |

## 5. 回滚

v1.4.0 未改动 v1.3.4 的任何公开签名与 Legacy 语义，因此**回滚只需把依赖版本改回 v1.3.4**；
用 Isolated 写的代码回滚时需要改回包级注册（隔离能力是 v1.4.0 才有的）。

## 6. 快速验证

```bash
go run ./examples/isolated          # 多租户隔离示例
go test -race ./...                 # 库 + tests/audit
cd tests/integration && go vet -tags integration ./...
```
