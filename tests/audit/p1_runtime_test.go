// P1 运行时绑定与配置所有权（v1.4.0）的契约测试。
// 只使用公开 API；与 Legacy 特征化测试（behavior_test.go）分开，便于逐阶段验收。
package audit

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	dict "github.com/MouXiaoJun/dict_trans"
)

// typedNilCache 用于验证"接口非 nil 但底层是 nil 指针"的 typed nil 检查。
type typedNilCache struct{}

func (*typedNilCache) Get(string) (string, bool)     { return "", false }
func (*typedNilCache) Set(string, string, int) error { return nil }
func (*typedNilCache) Delete(string) error           { return nil }
func (*typedNilCache) Clear() error                  { return nil }

func TestP1IsolatedManagerConstruct(t *testing.T) {
	m, err := dict.NewIsolatedManager(dict.ManagerOptions{})
	if err != nil {
		t.Fatalf("空选项应可构造: %v", err)
	}
	cfg := m.GetConfig()
	if cfg == nil {
		t.Fatal("GetConfig 不应返回 nil")
	}
	if cfg.Performance.BatchQueryThreshold <= 0 || cfg.Cache.MaxEntries <= 0 {
		t.Fatalf("应使用默认配置: %+v", cfg.Performance)
	}
	// 字典隔离在 P2 之前就已成立（registry 本来就是实例级）
	m.RegisterDict("p1_status", map[string]string{"1": "启用"})
	type row struct {
		Status     string `dict:"p1_status" dictField:"StatusName"`
		StatusName string
	}
	r := &row{Status: "1"}
	if err := m.Translate(r); err != nil || r.StatusName != "启用" {
		t.Fatalf("实例翻译失败: %q %v", r.StatusName, err)
	}
}

func TestP1ConfigValidation(t *testing.T) {
	cases := []struct {
		name string
		cfg  func() *dict.Config
	}{
		{"negative ttl", func() *dict.Config { c := *dict.GetConfig(); c.Cache.TTL = -1; return &c }},
		{"negative batch threshold", func() *dict.Config {
			c := *dict.GetConfig()
			c.Performance.BatchQueryThreshold = -1
			return &c
		}},
		{"negative parallel threshold", func() *dict.Config {
			c := *dict.GetConfig()
			c.Performance.ParallelThreshold = -1
			return &c
		}},
		{"negative max concurrency", func() *dict.Config {
			c := *dict.GetConfig()
			c.Performance.MaxConcurrency = -1
			return &c
		}},
		{"nil middleware element", func() *dict.Config {
			c := *dict.GetConfig()
			c.Extensions.Middlewares = []dict.Middleware{nil}
			return &c
		}},
		{"nil plugin element", func() *dict.Config {
			c := *dict.GetConfig()
			c.Extensions.Plugins = []dict.Plugin{nil}
			return &c
		}},
		{"empty factory key", func() *dict.Config {
			c := *dict.GetConfig()
			c.Extensions.TranslatorFactories = map[string]dict.TranslatorFactory{"": fakeFactory{}}
			return &c
		}},
		{"typed nil cache", func() *dict.Config {
			c := *dict.GetConfig()
			c.Cache.CustomCache = (*typedNilCache)(nil)
			return &c
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m, err := dict.NewIsolatedManager(dict.ManagerOptions{Config: tc.cfg()})
			if err == nil {
				t.Fatal("非法配置应返回错误")
			}
			if m != nil {
				t.Fatal("非法配置不应返回半初始化实例")
			}
			if !errors.Is(err, dict.ErrInvalidConfig) {
				t.Fatalf("错误应包装 ErrInvalidConfig: %v", err)
			}
		})
	}

	// 合法边界：MaxEntries <= 0 仍是"不限容量"，TTL = 0 表示不过期
	legal := *dict.GetConfig()
	legal.Cache.MaxEntries = -1
	legal.Cache.TTL = 0
	legal.Performance.BatchQueryThreshold = 0
	legal.Performance.ParallelThreshold = 0
	legal.Performance.MaxConcurrency = 0
	if _, err := dict.NewIsolatedManager(dict.ManagerOptions{Config: &legal}); err != nil {
		t.Fatalf("合法边界不应报错: %v", err)
	}
}

type fakeFactory struct{}

func (fakeFactory) Type() string                                   { return "fake" }
func (fakeFactory) Create(map[string]any) (dict.Translator, error) { return nil, nil }

func TestP1InstanceConfigIsolation(t *testing.T) {
	old := dict.GetConfig()
	t.Cleanup(func() { dict.SetConfig(old) })

	m, err := dict.NewIsolatedManager(dict.ManagerOptions{})
	if err != nil {
		t.Fatal(err)
	}
	instCfg := m.GetConfig()
	instCfg.Cache.TTL = 111
	if err := m.SetConfig(instCfg); err != nil {
		t.Fatal(err)
	}

	// 包级配置不影响实例
	global := *old
	global.Cache.TTL = 222
	dict.SetConfig(&global)
	if got := m.GetConfig().Cache.TTL; got != 111 {
		t.Fatalf("包级 SetConfig 不应影响 Isolated 实例，TTL=%d", got)
	}

	// 实例配置不影响包级
	if got := dict.GetConfig().Cache.TTL; got != 222 {
		t.Fatalf("实例 SetConfig 不应影响包级，TTL=%d", got)
	}

	// GetConfig 返回副本：改了不生效
	again := m.GetConfig()
	again.Cache.TTL = 999
	if got := m.GetConfig().Cache.TTL; got != 111 {
		t.Fatalf("GetConfig 应返回副本，TTL=%d", got)
	}

	// SetConfig(nil) 恢复默认，且不影响包级
	if err := m.SetConfig(nil); err != nil {
		t.Fatal(err)
	}
	if got := m.GetConfig().Cache.TTL; got != 0 {
		t.Fatalf("SetConfig(nil) 应恢复默认，TTL=%d", got)
	}
	if got := dict.GetConfig().Cache.TTL; got != 222 {
		t.Fatalf("SetConfig(nil) 不应影响包级，TTL=%d", got)
	}

	// 非法配置不改变当前配置
	before := m.GetConfig().Cache.TTL
	bad := m.GetConfig()
	bad.Cache.TTL = -5
	if err := m.SetConfig(bad); err == nil || !errors.Is(err, dict.ErrInvalidConfig) {
		t.Fatalf("非法配置应返回 ErrInvalidConfig: %v", err)
	}
	if after := m.GetConfig().Cache.TTL; after != before {
		t.Fatalf("校验失败不应改变配置: %d -> %d", before, after)
	}
}

func TestP1LegacySeesGlobalConfig(t *testing.T) {
	old := dict.GetConfig()
	t.Cleanup(func() { dict.SetConfig(old) })

	m := dict.NewDictManager()
	cfg := *old
	cfg.Cache.TTL = 4242
	dict.SetConfig(&cfg)

	if got := m.GetConfig().Cache.TTL; got != 4242 {
		t.Fatalf("Legacy 实例应读取全局配置，TTL=%d", got)
	}
	// Legacy 的实例级 SetConfig 等价于包级（先校验+复制）
	next := m.GetConfig()
	next.Cache.TTL = 4343
	if err := m.SetConfig(next); err != nil {
		t.Fatal(err)
	}
	if got := dict.GetConfig().Cache.TTL; got != 4343 {
		t.Fatalf("Legacy 的 m.SetConfig 应等价包级，包级 TTL=%d", got)
	}
}

// 实例配置必须被真正消费（不只是存起来）：MaxConcurrency=1 时并行批量不得并发。
func TestP1InstanceConfigIsConsumed(t *testing.T) {
	m, err := dict.NewIsolatedManager(dict.ManagerOptions{})
	if err != nil {
		t.Fatal(err)
	}
	cfg := m.GetConfig()
	cfg.Performance.MaxConcurrency = 1
	if err := m.SetConfig(cfg); err != nil {
		t.Fatal(err)
	}

	probe := newAuditProbe(2) // 若真并发，两个调用会在栅栏处会合
	m.RegisterTranslator("p1_slow", probe.translator())
	type row struct {
		Code     string `translate:"p1_slow" dictField:"CodeName"`
		CodeName string
	}
	items := make([]row, 4096)
	for i := range items {
		items[i].Code = "x"
	}
	if err := m.TranslateBatch(&items, &dict.BatchOptions{Parallel: true, BatchQuery: false}); err != nil {
		t.Fatal(err)
	}
	if got := probe.peak(); got != 1 {
		t.Fatalf("实例配置 MaxConcurrency=1 应生效，并发峰值=%d", got)
	}
	if items[0].CodeName != "ok" {
		t.Fatalf("翻译未生效: %q", items[0].CodeName)
	}
}

func TestP1ConcurrentSetAndGetConfig(t *testing.T) {
	m, err := dict.NewIsolatedManager(dict.ManagerOptions{})
	if err != nil {
		t.Fatal(err)
	}
	base := m.GetConfig()
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			c := *base
			c.Cache.TTL = i
			_ = m.SetConfig(&c)
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			_ = m.GetConfig()
		}
	}()
	wg.Wait()
}

var _ = atomic.LoadInt64

// GetConfig 返回的副本不得回写：Legacy 与 Isolated 都要验证（改返回值不影响运行时）。
func TestP1GetConfigReturnsCopyBothModes(t *testing.T) {
	old := dict.GetConfig()
	t.Cleanup(func() { dict.SetConfig(old) })

	global := *old
	global.Cache.TTL = 500
	dict.SetConfig(&global)

	legacy := dict.NewDictManager()
	// Isolated 用显式配置（ManagerOptions{} 表示"库默认值"，不继承当前全局配置）
	if _, err := dict.NewIsolatedManager(dict.ManagerOptions{}); err != nil {
		t.Fatal(err)
	}
	iso, err := dict.NewIsolatedManager(dict.ManagerOptions{Config: &global})
	if err != nil {
		t.Fatal(err)
	}

	for name, m := range map[string]*dict.DictManager{"legacy": legacy, "isolated": iso} {
		got := m.GetConfig()
		if got.Cache.TTL != 500 {
			t.Fatalf("%s: 初始 TTL 应为 500，得到 %d", name, got.Cache.TTL)
		}
		got.Cache.TTL = 999
		got.Performance.MaxConcurrency = 12345
		if after := m.GetConfig().Cache.TTL; after != 500 {
			t.Fatalf("%s: 修改 GetConfig 返回值不应生效，TTL=%d", name, after)
		}
	}
	// Legacy 的副本修改更不能影响全局
	if got := dict.GetConfig().Cache.TTL; got != 500 {
		t.Fatalf("修改 Legacy 实例 GetConfig 的返回值不应影响包级配置，TTL=%d", got)
	}
}

// 结构化复制：slice / map 各复制一层；外部修改原对象不得影响实例配置。
func TestP1ConfigStructuralCopy(t *testing.T) {
	src := *dict.GetConfig()
	src.Performance.PreloadDicts = []string{"a", "b"}
	src.Extensions.Middlewares = []dict.Middleware{mwFunc(func(*dict.TranslateContext) {})}
	src.Extensions.TranslatorFactories = map[string]dict.TranslatorFactory{"f": fakeFactory{}}
	src.Custom = map[string]any{"k": "v"}
	src.Cache.TTL = 77

	m, err := dict.NewIsolatedManager(dict.ManagerOptions{Config: &src})
	if err != nil {
		t.Fatal(err)
	}

	// 构造后修改调用方对象
	src.Performance.PreloadDicts[0] = "mutated"
	src.Extensions.Middlewares[0] = nil
	src.Extensions.TranslatorFactories["f"] = nil
	src.Custom["k"] = "mutated"
	src.Cache.TTL = 0

	got := m.GetConfig()
	if got.Performance.PreloadDicts[0] != "a" {
		t.Fatalf("PreloadDicts 未复制: %v", got.Performance.PreloadDicts)
	}
	if got.Extensions.Middlewares[0] == nil {
		t.Fatal("Middlewares 未复制")
	}
	if got.Extensions.TranslatorFactories["f"] == nil {
		t.Fatal("TranslatorFactories 未复制")
	}
	if got.Custom["k"] != "v" {
		t.Fatalf("Custom 未复制: %v", got.Custom)
	}
	if got.Cache.TTL != 77 {
		t.Fatalf("TTL 应保持构造时的值: %d", got.Cache.TTL)
	}

	// SetConfig 同样要复制输入对象
	next := *dict.GetConfig()
	next.Cache.TTL = 88
	next.Custom = map[string]any{"x": 1}
	if err := m.SetConfig(&next); err != nil {
		t.Fatal(err)
	}
	next.Cache.TTL = 0
	next.Custom["x"] = 2
	after := m.GetConfig()
	if after.Cache.TTL != 88 || after.Custom["x"] != 1 {
		t.Fatalf("SetConfig 输入对象未复制: TTL=%d Custom=%v", after.Cache.TTL, after.Custom)
	}
}
