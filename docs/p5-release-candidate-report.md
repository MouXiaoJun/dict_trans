# v1.4.0 P5 发布候选验收报告

> 文档头：`status: accepted`（v1.4.0 已于 2026-12-13 发布；性能门禁按 Owner 决定暂不重跑） · `owner: maintainer` · `last_verified: 2026-12-13`
> 前置：P4 验收报告（`docs/p4-acceptance-report.md`）—— 9 项门禁通过（含 MySQL 与 5 分钟 soak 的 CI 实跑）。

## 1. 本轮交付

| 交付物 | 说明 |
| --- | --- |
| `docs/migration-v1.4.md` | 迁移指南：Legacy 零迁移、Isolated 迁移步骤与检查清单、行为变化、回滚 |
| `docs/release-notes-v1.4.0.md` | 发布说明（候选）：20 项新增 API、隔离保证、缺陷修复、兼容性与已知限制 |
| `examples/isolated/` + README | 多租户隔离示例（两个实例互不干扰、包级注册不污染、Framework 组合、拒绝 nil/零值） |
| `docs/compatibility.md` | 新增**性能门禁规则**（三方对照、分组采样、重测规则、未验证口径）与**隔离契约** |
| `docs/p5-release-candidate-report.md` | 本文件 |

## 2. 功能与契约验收（复用 P4 结果并复跑）

| 项 | 结果 | 证据 |
| --- | --- | --- |
| 公开 API 基线 | **通过** | `apibaseline`：+20 行、其余 0 差异 |
| 隔离矩阵 14 项 | **通过** | `tests/audit`（57 用例 + soak） |
| 原子发布 / 缓存代次 | **通过** | 原子发布单测 + 在途 × 配置/清理/换后端 |
| Legacy 兼容 | **通过** | 12 条特征化 + `NewFramework(cfg)` 历史语义 |
| Race | **通过** | `go test -race ./...` 全绿 |
| Fuzz | **通过** | `FuzzMask` / `FuzzParseDBTag` |
| MySQL 8.4 | **通过（CI）** | `mysql-integration` job，3 用例 PASS |
| Soak 5 分钟 | **通过（CI + 本地）** | CI 78,670,462 次迭代 / 本地 106,107,425 次，0 错误 |
| 跨平台 | **通过** | Linux / macOS / Windows CI |
| 示例 | **通过** | `cd examples && go build ./...`；`go run ./isolated` 输出符合预期 |

## 3. 性能门禁：**未验证**（本机环境不可用）

按 v1.4.0 固定规则（三方对照、按组采样、每项 ≥12 样本、3 轮交替、`-cpu=1`）在
本机执行了多轮，但**机器负载持续偏高**，方差不可接受：

| 轮次 | 现象 |
| --- | --- |
| 早期（load 较低） | base↔Legacy：Memory ~、Nested ~、Framework **−7.7%**；Legacy↔Isolated：+1.76%（geomean） |
| P5 最终轮 | base↔Legacy：Framework **+7.8%**（p=0.010）；Legacy↔Isolated：Nested +12.2%（±83%）、Prefetch +4.1% |
| P5 重测（隔离组） | Nested ~（p=0.578）、Prefetch ~（p=0.341），方差仍 ±13~19% |

`uptime` 显示 load average ≈ 9.6，同机还有其他任务。按既定口径：

> **高方差导致无法判断时标记未验证，不直接判通过。**

因此本轮性能门禁标记为 **未验证**，不写成通过，也不判失败。已确认的事实：

- `allocs/op` 与 `B/op` 在三方之间**逐项一致**（这部分与负载无关，可判通过）。
- 两次低负载运行显示"无显著回退、部分项更快"；一次高负载运行显示相反方向 —— 即结论随环境翻转。

**放行建议**：在安静环境（或 CI 专用 runner）重跑一次固定规则的三方对照，取 `benchstat` 原始输出作为
发布依据。给出建议命令见 §5。

## 4. 发布检查清单

| 项 | 状态 |
| --- | --- |
| API 与契约文档一致（20 项） | ✅ |
| CHANGELOG 有 v1.4.0 条目 | ✅（`[Unreleased] — v1.4.0`，发布时改日期） |
| 迁移指南 | ✅ |
| 示例可运行 | ✅ |
| MySQL / soak / 跨平台 CI | ✅ |
| 性能门禁 | ⏳ **未验证（需安静环境重跑）** |
| ADR 状态 | ✅ Accepted（ADR 0002 rev5） |
| 文档链接 | ✅ 0 broken |
| Tag / Release | ⏸ 未执行（需 Owner 批准） |

## 5. 建议的发布前最后一步

```bash
# 1) 安静环境下三方对照（每次只跑一组，>=12 样本，3 轮交替）
git worktree add /tmp/v134 v1.3.4 && cp p4_bench_test.go /tmp/v134/
#   基线
(cd /tmp/v134 && go test -run xxx -bench '^(BenchmarkP4LegacyMemory|BenchmarkP4LegacyNested|BenchmarkP4LegacyDBHit|BenchmarkP4LegacyDBMiss|BenchmarkP4LegacyClearAndTranslate|BenchmarkP4LegacyPrefetch|BenchmarkP4LegacyFramework)$' -benchmem -benchtime=300ms -count=6 -cpu=1 . | tee /tmp/bench-base.txt)
#   候选 Legacy / Isolated（同命令，文件名不同）
# 2) benchstat 对比，保留原始输出
benchstat /tmp/bench-base.txt /tmp/bench-legacy.txt
benchstat /tmp/bench-legacy.txt /tmp/bench-isolated.txt
```

判定：`allocs/op` 不得增加；不得出现 `p<0.05 且 Δ>5%` 的可复现回退；仍无法判断则继续标记未验证。

## 6. 剩余风险

| 风险 | 说明 |
| --- | --- |
| 性能结论依赖环境 | 见 §3；不建议在负载高的机器上下发布结论 |
| `TTL = 0` 旧代次外部缓存条目 | 已接受的生命周期边界，无后台清理 |
| 共享 `CustomCache` 的 Legacy/Isolated 混用 | Legacy 侧 `ClearCache()` 仍会清空整个存储（已文档化，不承诺强隔离） |
| `dictTableTwo` 两次往返 | 业务语义需要，未优化 |
| 指标仅 Framework 路径 | 设计选择（热路径不承担观测开销） |

## 7. 结论

功能、隔离、兼容、真实数据库、长时并发、跨平台均已验证通过；
**唯一未验证项是三方性能门禁**，原因是测量环境负载过高、结论不稳定。
建议：在安静环境按 §5 重跑并附原始输出。

**Owner 决定（2026-12-13）**：性能重跑**暂不执行**，v1.4.0 按现有证据发布；
该项保持"未验证"记录，作为后续版本继续跟踪的前置事项，不影响已发布内容。
