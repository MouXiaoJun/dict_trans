# v1.4.0 Release Notes（发布候选草稿）

> 状态：**已发布**（v1.4.0，2026-12-13）· 若与 `CHANGELOG.md` 冲突，以 CHANGELOG 为准

## 主题：运行时实例隔离（Legacy / Isolated 两种显式模式）

v1.4.0 解决的是**状态所有权**问题：同一套执行引擎，可以绑两套完全不同的运行时状态。
默认路径（Legacy）行为与 v1.3.4 完全一致；隔离能力全部通过新增入口获得。

## 新增（20 项公开声明，无删除、无签名变更）

```go
// 构造与配置
type ManagerOptions struct{ Config *Config }
func NewIsolatedManager(ManagerOptions) (*DictManager, error)
func (m *DictManager) SetConfig(*Config) error
func (m *DictManager) GetConfig() *Config

// 实例级注册
func (m *DictManager) RegisterEnum(string, map[string]string) error
func (m *DictManager) RegisterDBTranslator(DBTranslator) error
func (m *DictManager) RegisterDictTableTranslator(DictTableTranslator) error
func (m *DictManager) RegisterDictTableTwoTranslator(DictTableTwoTranslator) error
func (m *DictManager) RegisterUnWrapper(UnWrapper) error

// 实例级缓存
func (m *DictManager) EnableDBCache(bool)
func (m *DictManager) EnableDictTableCache(bool)
func (m *DictManager) EnableDictTableTwoCache(bool)
func (m *DictManager) ClearDBCache()
func (m *DictManager) ClearDictTableCache()
func (m *DictManager) ClearDictTableTwoCache()

// 门面
func NewFrameworkWithManager(*DictManager) (*Framework, error)
func (f *Framework) Manager() *DictManager
func (f *Framework) Preload(dictTypes ...string) error

// 错误
var ErrInvalidConfig error
var ErrInvalidRegistration error
```

## 隔离保证（Isolated）

| 状态 | 行为 |
| --- | --- |
| 枚举 / 三类 DB 后端 / 结果缓存 / 配置 | **实例独占**，不回落进程级单例 |
| 未注册后端 | 返回 `... translator not registered`，绝不读全局后端 |
| 配置 | 构造与 `SetConfig` 都做结构化复制；`GetConfig` 返回副本 |
| 缓存代次 | 配置、策略、三类后端属于同一代，**一次原子发布**；在途旧请求只写旧代次 |
| 缓存清理 | 实例级 `Clear*` 只切换本实例命名空间，不调用共享存储的 `Clear()` |
| 字典 / 枚举 map | 注册时复制、读取返回副本（Legacy 保持引用语义） |
| 解包器 | 始终作用于所属实例 |

## 缺陷修复（v1.3.4 之后）

| 编号 | 问题 |
| --- | --- |
| P0-01 | 重新注册后端会退回初始缓存策略（旧存储 / 旧 TTL） |
| P0-02 | 配置发布与三个缓存代次不是一次原子操作，读者可能看到混合代次 |
| — | `prefetch` 收集阶段未固定快照，Isolated 批量预取退化为逐行查询（基准 +42.9% → 修复后 ~） |

## 兼容性

- **Legacy 零迁移**：包级 API、`NewDictManager`、`NewFramework(cfg)` 行为不变
  （含插件拿原始 `Custom` map、`PreloadDicts` 不跳过空名等历史细节）。
- 依赖 `Framework` 内部"双配置源"细节的用法不受影响（该细节被保留，只有新增入口改变语义）。
- 回滚：改回 v1.3.4 即可（Isolated 相关代码需一并回退）。

## 验收摘要（详见 `docs/p4-acceptance-report.md`）

| 项 | 结果 |
| --- | --- |
| API 基线 | `tools/apibaseline`：+20 行、其余 0 差异 |
| 隔离矩阵 | 14 项全部通过（`tests/audit`） |
| 原子发布 / 代次 | 确定性用例 + 在途 × 配置/清理/换后端 |
| 三方性能 | 无 >5% 可复现回退；Legacy↔Isolated geomean +1.76%；allocs 一致 |
| MySQL 8.4（真实库） | CI service container 实跑，3 用例 PASS |
| Soak（5 分钟，-race） | 78,670,462 次迭代、0 错误 |
| 跨平台 | Linux / macOS / Windows CI 通过 |
| Fuzz | `FuzzMask` / `FuzzParseDBTag` 通过 |

## 已知限制

- `TTL = 0` 时旧代次的外部缓存条目不会自然过期（不引入后台清理）。
- `TranslateOptions.Context` 仍是中间件 Metadata，不是 `context.Context`。
- 指标只统计 `Framework` 路径。
- `dictTableTwo` 每次未命中需要类型表 + 数据表两次往返。
