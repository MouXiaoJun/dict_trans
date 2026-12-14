// Package audit 是 v1.4.0 架构评估的**行为特征化测试**（characterization tests）：
// 它断言"当前 Legacy 模式"下运行时状态的实际归属，用于在架构改造前后做对照。
//
// 约定：
//   - 只使用公开 API（外部测试包），不碰内部实现。
//   - 断言的是 **Legacy 模式** 的既有行为；v1.4.0 新增 Isolated 模式后，
//     这些断言必须继续成立（Legacy 兼容），Isolated 的相反行为另写 *_isolated_test.go。
//   - 单独成包：`go test ./tests/audit/` 是独立进程，不会污染库自身的测试。
//   - 会主动触发 race 的探针不在本文件（见 race_probe_test.go，带 auditrace 构建标签）。
package audit

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	dict "github.com/MouXiaoJun/dict_trans"
)

// ---------------- 测试替身 ----------------

type countingBackend struct {
	single int64
	batch  int64
	load   int64
	data   map[string]map[string]string
}

func newBackend() *countingBackend {
	return &countingBackend{data: map[string]map[string]string{"sex": {"1": "男", "2": "女"}}}
}

func (b *countingBackend) QueryDict(dictType, dictKey string) (string, error) {
	atomic.AddInt64(&b.single, 1)
	return b.data[dictType][dictKey], nil
}

func (b *countingBackend) QueryDictBatch(_ context.Context, dictType string, keys []string) (map[string]string, error) {
	atomic.AddInt64(&b.batch, 1)
	out := map[string]string{}
	for _, k := range keys {
		if v, ok := b.data[dictType][k]; ok {
			out[k] = v
		}
	}
	return out, nil
}

func (b *countingBackend) LoadDict(_ context.Context, dictType string) (map[string]string, error) {
	atomic.AddInt64(&b.load, 1)
	return b.data[dictType], nil
}

func (b *countingBackend) queries() int64 {
	return atomic.LoadInt64(&b.single) + atomic.LoadInt64(&b.batch) + atomic.LoadInt64(&b.load)
}

type mwFunc func(*dict.TranslateContext)

func (f mwFunc) BeforeTranslate(ctx *dict.TranslateContext) error { f(ctx); return nil }
func (f mwFunc) AfterTranslate(*dict.TranslateContext) error      { return nil }

type dictRow struct {
	Status     string `dict:"audit_status" dictField:"StatusName"`
	StatusName string
}

type enumRow struct {
	Pri     string `enum:"audit_pri" dictField:"PriName"`
	PriName string
}

type tableRow struct {
	Sex     string `dictTable:"sex" dictField:"SexName"`
	SexName string
}

// ---------------- Legacy 行为：注册表 ----------------

// Legacy 模式下，字典注册表是实例级的。
func TestLegacyDictRegistryIsPerManager(t *testing.T) {
	a, b := dict.NewDictManager(), dict.NewDictManager()
	a.RegisterDict("audit_status", map[string]string{"1": "启用"})

	ra, rb := &dictRow{Status: "1"}, &dictRow{Status: "1"}
	if err := a.Translate(ra); err != nil {
		t.Fatal(err)
	}
	if err := b.Translate(rb); err != nil {
		t.Fatal(err)
	}
	if ra.StatusName != "启用" {
		t.Fatalf("A 应翻译出来: %q", ra.StatusName)
	}
	if rb.StatusName != "" {
		t.Fatalf("B 不应看到 A 的字典（Legacy 隔离）: %q", rb.StatusName)
	}
}

// Legacy 模式下，枚举是进程级共享的。
func TestLegacyEnumsAreProcessWide(t *testing.T) {
	dict.RegisterEnum("audit_pri", map[string]string{"h": "高"})
	a, b := dict.NewDictManager(), dict.NewDictManager()

	ra, rb := &enumRow{Pri: "h"}, &enumRow{Pri: "h"}
	if err := a.Translate(ra); err != nil {
		t.Fatal(err)
	}
	if err := b.Translate(rb); err != nil {
		t.Fatal(err)
	}
	if ra.PriName != "高" || rb.PriName != "高" {
		t.Fatalf("枚举应被两个实例共享（Legacy）: A=%q B=%q", ra.PriName, rb.PriName)
	}
}

// ---------------- Legacy 行为：DB 后端与结果缓存 ----------------

// Legacy 模式下，DB 后端只有一份；后注册的覆盖先注册的（last write wins）。
func TestLegacyBackendIsSingleAndLastWriteWins(t *testing.T) {
	first, second := newBackend(), newBackend()
	second.data["sex"]["1"] = "男(second)"

	dict.RegisterDictTableTranslator(first)
	dict.ClearDictTableCache()
	dict.RegisterDictTableTranslator(second)
	dict.ClearDictTableCache()
	t.Cleanup(dict.ClearDictTableCache)

	a, b := dict.NewDictManager(), dict.NewDictManager()
	ra := &tableRow{Sex: "1"}
	if err := a.Translate(ra); err != nil {
		t.Fatal(err)
	}
	if ra.SexName != "男(second)" {
		t.Fatalf("后端应后写覆盖: %q", ra.SexName)
	}
	if atomic.LoadInt64(&first.single) != 0 {
		t.Fatalf("旧后端不应被调用: %d", first.single)
	}

	// 缓存也是共享的：B 直接命中 A 写入的条目
	before := second.queries()
	rb := &tableRow{Sex: "1"}
	if err := b.Translate(rb); err != nil {
		t.Fatal(err)
	}
	if second.queries() != before {
		t.Fatalf("B 应命中 A 写入的全局缓存，实际多查了 %d 次", second.queries()-before)
	}
	if rb.SexName != "男(second)" {
		t.Fatalf("B 翻译结果: %q", rb.SexName)
	}
}

// Legacy 模式下，包级 Clear*Cache 影响所有实例。
func TestLegacyClearCacheAffectsAllManagers(t *testing.T) {
	be := newBackend()
	dict.RegisterDictTableTranslator(be)
	dict.ClearDictTableCache()
	t.Cleanup(dict.ClearDictTableCache)

	a, b := dict.NewDictManager(), dict.NewDictManager()
	if err := a.Translate(&tableRow{Sex: "1"}); err != nil {
		t.Fatal(err)
	}
	before := be.queries()

	dict.ClearDictTableCache() // 由 A 侧触发，实际是进程级

	if err := b.Translate(&tableRow{Sex: "1"}); err != nil {
		t.Fatal(err)
	}
	if be.queries() == before {
		t.Fatal("包级 Clear 应让所有实例重新回源（Legacy 行为）")
	}
}

// ---------------- Legacy 行为：全局配置 ----------------

// Legacy 模式下配置是进程级：一个实例改变不了的"自己的"容量，改了就是大家改。
func TestLegacyConfigIsProcessWide(t *testing.T) {
	old := dict.GetConfig()
	t.Cleanup(func() { dict.SetConfig(old) })

	cfg := *old
	cfg.Cache.MaxEntries = 1
	dict.SetConfig(&cfg)

	be := newBackend()
	dict.RegisterDictTableTranslator(be)
	dict.ClearDictTableCache()
	t.Cleanup(dict.ClearDictTableCache)

	a := dict.NewDictManager()
	_ = a.Translate(&tableRow{Sex: "1"})
	_ = a.Translate(&tableRow{Sex: "2"}) // 容量 1，把 "1" 挤掉

	before := be.queries()
	b := dict.NewDictManager()
	if err := b.Translate(&tableRow{Sex: "1"}); err != nil {
		t.Fatal(err)
	}
	if be.queries() == before {
		t.Fatal("全局 MaxEntries=1 应对所有实例生效（Legacy 行为）")
	}
}

// SetConfig 是**完整替换**：之后注册的中间件会被后续 SetConfig 覆盖（不属于并发缺陷）。
func TestLegacySetConfigReplacesRegistrations(t *testing.T) {
	old := dict.GetConfig()
	t.Cleanup(func() { dict.SetConfig(old) })

	base := *old
	base.Extensions.Middlewares = nil
	dict.SetConfig(&base)

	dict.RegisterMiddleware(mwFunc(func(*dict.TranslateContext) {}))
	if n := len(dict.GetConfig().Extensions.Middlewares); n != 1 {
		t.Fatalf("注册后应有 1 个中间件: %d", n)
	}

	dict.SetConfig(&base) // 完整替换
	if n := len(dict.GetConfig().Extensions.Middlewares); n != 0 {
		t.Fatalf("SetConfig 是完整替换，注册项应被覆盖: %d", n)
	}
}

// ---------------- Legacy 行为：Framework ----------------

// Legacy 模式下 Framework 的翻译期行为来自全局配置，而 Init 类行为来自它自己的 config。
func TestLegacyFrameworkConfigSplit(t *testing.T) {
	var globalCalls, fwCalls int64
	dict.RegisterMiddleware(mwFunc(func(*dict.TranslateContext) { atomic.AddInt64(&globalCalls, 1) }))
	t.Cleanup(func() {
		cfg := *dict.GetConfig()
		cfg.Extensions.Middlewares = nil
		dict.SetConfig(&cfg)
	})

	be := newBackend()
	dict.RegisterDictTableTranslator(be)
	dict.ClearDictTableCache()
	t.Cleanup(dict.ClearDictTableCache)

	cfg := *dict.GetConfig()
	cfg.Extensions.Middlewares = []dict.Middleware{mwFunc(func(*dict.TranslateContext) { atomic.AddInt64(&fwCalls, 1) })}
	cfg.Performance.PreloadDicts = []string{"sex"}

	f := dict.NewFramework(&cfg)
	if err := f.Init(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cfg2 := *dict.GetConfig()
		cfg2.Performance.PreloadDicts = nil
		dict.SetConfig(&cfg2)
	})

	if _, ok := f.Preloaded("sex", "1"); !ok {
		t.Fatal("PreloadDicts 来自 f.config，应当生效（Legacy）")
	}

	if err := f.Translate(&tableRow{Sex: "1"}); err != nil {
		t.Fatal(err)
	}
	if got := atomic.LoadInt64(&globalCalls); got != 1 {
		t.Fatalf("翻译期中间件应来自全局配置: %d", got)
	}
	if got := atomic.LoadInt64(&fwCalls); got != 0 {
		t.Fatalf("f.config 里的中间件不参与翻译（Legacy 分裂）: %d", got)
	}
}

// Legacy 模式下 Framework.ClearCache 不触及 DB 结果缓存。
func TestLegacyFrameworkClearCacheDoesNotTouchResultCache(t *testing.T) {
	be := newBackend()
	dict.RegisterDictTableTranslator(be)
	dict.ClearDictTableCache()
	t.Cleanup(dict.ClearDictTableCache)

	f := dict.NewFramework(nil)
	if err := f.Translate(&tableRow{Sex: "1"}); err != nil {
		t.Fatal(err)
	}
	before := be.queries()
	if err := f.ClearCache(); err != nil {
		t.Fatal(err)
	}
	if err := f.Translate(&tableRow{Sex: "1"}); err != nil {
		t.Fatal(err)
	}
	if be.queries() != before {
		t.Fatal("Framework.ClearCache 不应触及 DB 结果缓存（Legacy 行为，v1.4.0 需明确作用域）")
	}
}

// Legacy 模式下指标只统计 Framework 路径。
func TestLegacyMetricsOnlyOnFrameworkPath(t *testing.T) {
	dict.RegisterDict("audit_status", map[string]string{"1": "启用"})
	f := dict.NewFramework(nil)
	f.RegisterDict("audit_status", map[string]string{"1": "启用"})

	_ = dict.Translate(&dictRow{Status: "1"}) // 包级路径
	if n := len(f.GetMetrics()); n != 0 {
		t.Fatalf("包级 Translate 不应产生 Framework 指标: %d", n)
	}
	_ = f.Translate(&dictRow{Status: "1"})
	if n := len(f.GetMetrics()); n == 0 {
		t.Fatal("Framework.Translate 应记录指标")
	}
}

// TranslateOptions.Context 是中间件可见的 Metadata（不是 context.Context）。
func TestLegacyTranslateOptionsContextIsMetadata(t *testing.T) {
	seen := map[string]any{}
	cfg := *dict.GetConfig()
	cfg.Extensions.Middlewares = []dict.Middleware{mwFunc(func(ctx *dict.TranslateContext) {
		for k, v := range ctx.Metadata {
			seen[k] = v
		}
	})}
	dict.SetConfig(&cfg)
	t.Cleanup(func() {
		c := *dict.GetConfig()
		c.Extensions.Middlewares = nil
		dict.SetConfig(&c)
	})

	dict.RegisterDict("audit_status", map[string]string{"1": "启用"})
	if err := dict.TranslateWithOptions(&dictRow{Status: "1"}, &dict.TranslateOptions{
		Context: map[string]any{"trace_id": "t-1"},
	}); err != nil {
		t.Fatal(err)
	}
	if seen["trace_id"] != "t-1" {
		t.Fatalf("TranslateOptions.Context 应作为 Metadata 传给中间件: %#v", seen)
	}
}

// 真正的取消语义在 WithContext 上（与 TranslateOptions 是两条入口）。
func TestLegacyWithContextCancels(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	dict.RegisterDict("audit_status", map[string]string{"1": "启用"})
	err := dict.TranslateWith(&dictRow{Status: "1"}, dict.WithContext(ctx))
	if err == nil {
		t.Fatal("WithContext(已取消) 应返回 ctx 错误")
	}
}

// D5 回归（v1.3.4 修复）：命名默认策略必须走 Framework 自己的 manager，
// 并且与普通翻译路径共享同一套语义（中间件 / 选项 / 错误 / 指标一次）。
func TestDefaultStrategyUsesFrameworkManager(t *testing.T) {
	// 只注册在 f.manager 上的字典名：若仍走 defaultManager，结果会是空
	type d5Row struct {
		Code     string `dict:"audit_d5_only_on_framework" dictField:"CodeName"`
		CodeName string
	}
	var middlewareCalls int64
	cfg := *dict.GetConfig()
	cfg.Extensions.Middlewares = []dict.Middleware{mwFunc(func(ctx *dict.TranslateContext) {
		atomic.AddInt64(&middlewareCalls, 1)
		if ctx.Metadata["trace_id"] != "t-d5" { // 选项必须继续生效
			t.Errorf("Metadata 未传到中间件: %#v", ctx.Metadata)
		}
	})}
	dict.SetConfig(&cfg)
	t.Cleanup(func() {
		c := *dict.GetConfig()
		c.Extensions.Middlewares = nil
		dict.SetConfig(&c)
	})

	f := dict.NewFramework(nil)
	f.RegisterDict("audit_d5_only_on_framework", map[string]string{"1": "启用"})
	f.Strategies.SetDefaultStrategy(&dict.DefaultTranslateStrategy{})

	r := &d5Row{Code: "1"}
	err := f.Translate(r, &dict.TranslateOptions{
		Strategy: "any", // 解析到上面的内置默认策略
		Context:  map[string]any{"trace_id": "t-d5"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if r.CodeName != "启用" {
		t.Fatalf("命名默认策略应使用 f.manager 的字典，得到 %q", r.CodeName)
	}
	if atomic.LoadInt64(&middlewareCalls) != 1 {
		t.Fatalf("中间件应如同普通路径被执行一次，实际 %d", middlewareCalls)
	}
	if m := f.GetMetrics()["translate"]; m == nil || m.Count != 1 {
		t.Fatalf("指标应只记录一次: %+v", m)
	}
}

// D5 回归：默认策略路径上的翻译器错误必须正常返回（不能被策略层吞掉）。
func TestDefaultStrategyPropagatesErrors(t *testing.T) {
	boom := errors.New("boom")
	f := dict.NewFramework(nil)
	type row struct {
		Code     string `translate:"audit_d5_boom" dictField:"CodeName"`
		CodeName string
	}
	f.RegisterTranslator("audit_d5_boom", dict.TranslatorFunc(func(any, string, string) (string, error) {
		return "", boom
	}))
	f.Strategies.SetDefaultStrategy(&dict.DefaultTranslateStrategy{})

	err := f.Translate(&row{Code: "1"}, &dict.TranslateOptions{Strategy: "any"})
	if !errors.Is(err, boom) {
		t.Fatalf("错误应原样返回，得到 %v", err)
	}
}

// D5 回归：自定义策略仍保留扩展语义（用户自己决定翻译什么）。
func TestCustomStrategyKeepsExtensionSemantics(t *testing.T) {
	f := dict.NewFramework(nil)
	f.Strategies.RegisterStrategy(customStrategy{})
	r := &customRow{Code: "1"}
	if err := f.Translate(r, &dict.TranslateOptions{Strategy: "custom-audit"}); err != nil {
		t.Fatal(err)
	}
	if r.CodeName != "custom:1" {
		t.Fatalf("自定义策略应完全接管: %q", r.CodeName)
	}
}

type customRow struct {
	Code     string `dict:"audit_custom_strategy" dictField:"CodeName"`
	CodeName string
}

type customStrategy struct{}

func (customStrategy) Name() string { return "custom-audit" }

func (customStrategy) Translate(ctx *dict.TranslateContext) error {
	if r, ok := ctx.SourceValue.(*customRow); ok {
		r.CodeName = "custom:" + r.Code
		ctx.Result = r.CodeName
	}
	return nil
}

// D5 回归：命名默认策略路径上，Parallel 选项必须真正生效（与普通路径一致）。
func TestDefaultStrategyHonorsParallelOption(t *testing.T) {
	probe := newAuditProbe(2) // 2 个并发会合即放行：确定性观测，不依赖机器核数/调度
	f := dict.NewFramework(nil)
	f.RegisterTranslator("audit_d5_parallel", probe.translator())
	f.Strategies.SetDefaultStrategy(&dict.DefaultTranslateStrategy{})

	type row struct {
		Code     string `translate:"audit_d5_parallel" dictField:"CodeName"`
		CodeName string
	}
	items := make([]row, 1024)
	for i := range items {
		items[i].Code = "x"
	}
	if err := f.Translate(&items, &dict.TranslateOptions{Strategy: "named", Parallel: true}); err != nil {
		t.Fatal(err)
	}
	if got := probe.peak(); got < 2 {
		t.Fatalf("命名默认策略路径未应用 Parallel：并发峰值 = %d", got)
	}
	if items[0].CodeName != "ok" {
		t.Fatalf("翻译未生效: %q", items[0].CodeName)
	}
}

// D5 回归：命名默认策略路径上，SkipCache 必须真正绕过结果缓存。
func TestDefaultStrategyHonorsSkipCacheOption(t *testing.T) {
	be := newBackend()
	dict.RegisterDictTableTranslator(be)
	dict.ClearDictTableCache()
	t.Cleanup(dict.ClearDictTableCache)

	f := dict.NewFramework(nil)
	f.Strategies.SetDefaultStrategy(&dict.DefaultTranslateStrategy{})

	if err := f.Translate(&tableRow{Sex: "1"}, &dict.TranslateOptions{Strategy: "named"}); err != nil {
		t.Fatal(err)
	}
	before := be.queries()

	// 带 SkipCache：即使缓存里有值也必须重新回源
	r := &tableRow{Sex: "1"}
	if err := f.Translate(r, &dict.TranslateOptions{Strategy: "named", SkipCache: true}); err != nil {
		t.Fatal(err)
	}
	if be.queries() == before {
		t.Fatal("命名默认策略路径未应用 SkipCache：仍然命中缓存")
	}
	if r.SexName != "男" {
		t.Fatalf("翻译结果: %q", r.SexName)
	}
}

// auditProbe 用栅栏会合**确定性**观测并发度（忙等写法在少核 CI 上会偶发观测不到并发）。
type auditProbe struct {
	want    int64
	arrived int64
	once    sync.Once
	gate    chan struct{}
	inF     int64
	peakV   int64
}

func newAuditProbe(want int) *auditProbe {
	return &auditProbe{want: int64(want), gate: make(chan struct{})}
}

func (p *auditProbe) translator() dict.Translator {
	return dict.TranslatorFunc(func(any, string, string) (string, error) {
		cur := atomic.AddInt64(&p.inF, 1)
		for {
			old := atomic.LoadInt64(&p.peakV)
			if cur <= old || atomic.CompareAndSwapInt64(&p.peakV, old, cur) {
				break
			}
		}
		if atomic.AddInt64(&p.arrived, 1) >= p.want {
			p.once.Do(func() { close(p.gate) })
		}
		select {
		case <-p.gate:
		case <-time.After(2 * time.Second):
		}
		atomic.AddInt64(&p.inF, -1)
		return "ok", nil
	})
}

func (p *auditProbe) peak() int64 { return atomic.LoadInt64(&p.peakV) }
