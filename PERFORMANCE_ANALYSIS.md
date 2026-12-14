# 性能说明（实测快照 + 复现方法）

> 本文件记录**可复现的测量方式与实际结果**。历史版本里那些没有复现步骤、也没有对应基准代码的数字
> （例如"666.5ns/op"、"并行提升 86.81%"）已删除——它们在当前代码上不成立。

## 怎么跑

```bash
# 全量基准（顺序路径为主）
go test -run xxx -bench . -benchmem ./

# 只看批量
go test -run xxx -bench 'BenchmarkTranslateBatch' -benchmem -count=6 ./

# CPU / 内存剖析
go test -run xxx -bench 'BenchmarkTranslateBatch$' -cpuprofile cpu.out -o dict.test ./
go tool pprof -top -nodecount=20 dict.test cpu.out

# 帧图
go tool pprof -http=:8080 dict.test cpu.out
```

基准代码在 `stress_test.go`。CI 在每个 PR 上用 `benchstat` 对比 base 与 head 并贴到 job summary，
所以**不要**把单次本机数字当成承诺值。

## 实测快照（Apple M5，Go 1.27，同一进程内 `-count=6`，中位数附近）

| 场景 | 耗时 | 分配 |
| --- | --- | --- |
| 单结构体，内存字典（4 个标签字段） | 90–115 ns/op | 16 B / 1 alloc |
| 1000 条切片，顺序 | 105–120 µs/op | 0 alloc |
| 1000 条切片，并行（10 worker） | 130–160 µs/op | 1.9 KB / 16–28 allocs |
| 20000 条切片，顺序 | ~2.9 ms | 0 alloc |
| 20000 条切片，并行 | ~2.4 ms | — |
| 嵌套结构体 | 140–300 ns/op | 0 alloc |
| 枚举字段 | 70–130 ns/op | 16 B / 1 alloc |

本机噪声很大（同一二进制重复跑可差 ±30%），以上区间是多次运行后的范围，不是精确值。

## 结论

1. **反射已经不再是瓶颈**：单次翻译 ~100ns，1000 条 0 分配。继续抠反射（unsafe / 代码生成）
   收益有限，不建议为它重写核心。
2. **并行只在特定场景划算**：每个元素约 100ns 时，worker 调度与共享 visited 锁的开销盖过收益，
   1000–5000 条区间并行比顺序慢。交叉点约 4000 条，因此 `Config.Performance.ParallelThreshold`
   默认 4096。真正让并行划算的是 **I/O 型翻译器**（DB 查询、远程字典）——那时每元素成本是毫秒级。
3. **真正值得投入的是 I/O 与一致性**，不是 CPU：
   - 两阶段预取把 N+1 变成每组一次 `IN` 查询（`WithoutPrefetch` 可关闭）；
   - 结果缓存 TTL / 容量 / 命名空间隔离（`Clear*Cache` 只切换命名空间）；
   - 并发安全（`go test -race` 覆盖并行别名、并发注册配置）。
4. **`Framework.Translate` 比 `Translate` 贵约 2 倍**（每调用一次全局指标锁 + 3 次分配），
   高频路径请直接用 `Translate` / `TranslateWith`。

## 相对的对照组（估算，仅作量级参考）

| 方式 | 单次 | 说明 |
| --- | --- | --- |
| 手写 if-else/map 查表 | ~20–50 ns | 无扩展性、无嵌套/DB/脱敏 |
| 本库内存字典 | ~100 ns | 标签驱动、递归、可并发 |
| 本库 DB 类翻译器 | 首次一次查询，命中后等同内存 | 批量时每组一次 `IN` |
