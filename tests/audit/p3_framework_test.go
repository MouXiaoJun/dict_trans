// P3 Framework 兼容接入的契约测试：只组合 manager，不维护第二份翻译期配置。
package audit

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"

	dict "github.com/MouXiaoJun/dict_trans"
)

// loadableBackend 同时实现 Context/Batch/Loader，便于测预加载。
type loadableBackend struct {
	data   map[string]map[string]string
	loads  int64
	failOn string
	shared bool // true 时 LoadDict 直接返回内部 map（用于验证快照所有权）
}

func newLoadable() *loadableBackend {
	return &loadableBackend{data: map[string]map[string]string{"p3_sex": {"1": "男", "2": "女"}}}
}

func (b *loadableBackend) QueryDict(dictType, dictKey string) (string, error) {
	return b.data[dictType][dictKey], nil
}

func (b *loadableBackend) QueryDictBatch(_ context.Context, dictType string, keys []string) (map[string]string, error) {
	out := map[string]string{}
	for _, k := range keys {
		if v, ok := b.data[dictType][k]; ok {
			out[k] = v
		}
	}
	return out, nil
}

func (b *loadableBackend) LoadDict(_ context.Context, dictType string) (map[string]string, error) {
	atomic.AddInt64(&b.loads, 1)
	if b.failOn != "" && b.failOn == dictType {
		return nil, fmt.Errorf("boom")
	}
	if b.shared {
		return b.data[dictType], nil
	}
	out := map[string]string{}
	for k, v := range b.data[dictType] {
		out[k] = v
	}
	return out, nil
}

type recPlugin struct {
	initCalls int64
	got       map[string]any
	mutate    bool
}

func (p *recPlugin) Name() string { return "rec" }
func (p *recPlugin) Init(cfg map[string]any) error {
	atomic.AddInt64(&p.initCalls, 1)
	p.got = cfg
	if p.mutate {
		cfg["injected"] = "dirty"
	}
	return nil
}
func (p *recPlugin) Execute(*dict.TranslateContext) error { return nil }

func TestP3FrameworkWithManagerValidation(t *testing.T) {
	if _, err := dict.NewFrameworkWithManager(nil); err == nil {
		t.Fatal("nil manager 应返回错误")
	} else if !errors.Is(err, dict.ErrInvalidRegistration) {
		t.Fatalf("应包装 ErrInvalidRegistration: %v", err)
	}
	if _, err := dict.NewFrameworkWithManager(&dict.DictManager{}); err == nil {
		t.Fatal("未初始化零值 manager 应返回错误")
	}
	m, err := dict.NewIsolatedManager(dict.ManagerOptions{})
	if err != nil {
		t.Fatal(err)
	}
	f, err := dict.NewFrameworkWithManager(m)
	if err != nil {
		t.Fatal(err)
	}
	if f.Manager() != m {
		t.Fatal("Manager() 应返回组合的原始实例")
	}
}

func TestP3InitReadsManagerConfig(t *testing.T) {
	be := newLoadable()
	plugin := &recPlugin{}
	m, err := dict.NewIsolatedManager(dict.ManagerOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.RegisterDictTableTranslator(be); err != nil {
		t.Fatal(err)
	}
	cfg := m.GetConfig()
	cfg.Extensions.Plugins = []dict.Plugin{plugin}
	cfg.Performance.PreloadDicts = []string{"p3_sex"}
	cfg.Custom = map[string]any{"tenant": "t1"}
	if err := m.SetConfig(cfg); err != nil {
		t.Fatal(err)
	}

	f, err := dict.NewFrameworkWithManager(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Init(); err != nil {
		t.Fatal(err)
	}
	if atomic.LoadInt64(&plugin.initCalls) != 1 {
		t.Fatalf("Init 应读取 manager 配置中的 Plugins，实际 %d", plugin.initCalls)
	}
	if plugin.got["tenant"] != "t1" {
		t.Fatalf("插件应收到 Custom 内容: %v", plugin.got)
	}
	if v, ok := f.Preloaded("p3_sex", "2"); !ok || v != "女" {
		t.Fatalf("Init 应读取 manager 配置中的 PreloadDicts: %q %v", v, ok)
	}
	if atomic.LoadInt64(&be.loads) != 1 {
		t.Fatalf("预加载应走所属 manager 的字典表后端，loads=%d", be.loads)
	}
}

// Plugin.Init 拿到的是 Custom 的副本，不得修改内部配置。
func TestP3PluginGetsCopyOfCustom(t *testing.T) {
	plugin := &recPlugin{mutate: true}
	m, err := dict.NewIsolatedManager(dict.ManagerOptions{})
	if err != nil {
		t.Fatal(err)
	}
	cfg := m.GetConfig()
	cfg.Extensions.Plugins = []dict.Plugin{plugin}
	cfg.Custom = map[string]any{"tenant": "t1"}
	if err := m.SetConfig(cfg); err != nil {
		t.Fatal(err)
	}
	f, err := dict.NewFrameworkWithManager(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Init(); err != nil {
		t.Fatal(err)
	}
	if _, dirty := m.GetConfig().Custom["injected"]; dirty {
		t.Fatal("插件不应能修改内部配置的 Custom")
	}
}

// Isolated 的预加载快照要复制 LoadDict 返回的 map。
func TestP3PreloadSnapshotOwnership(t *testing.T) {
	be := newLoadable()
	be.shared = true // 后端返回自己的内部 map
	m, err := dict.NewIsolatedManager(dict.ManagerOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.RegisterDictTableTranslator(be); err != nil {
		t.Fatal(err)
	}
	f, err := dict.NewFrameworkWithManager(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Preload("p3_sex"); err != nil {
		t.Fatal(err)
	}
	// 后端随后修改自己的数据，已发布快照不应变化
	be.data["p3_sex"]["1"] = "被后端改掉"
	if v, ok := f.Preloaded("p3_sex", "1"); !ok || v != "男" {
		t.Fatalf("快照应复制后端 map，实际 %q %v", v, ok)
	}
}

// 预加载失败保留旧快照；多字典依次加载，此前成功的保留。
func TestP3PreloadFailureKeepsSnapshot(t *testing.T) {
	be := newLoadable()
	be.data["p3_bad"] = map[string]string{"1": "旧"}
	m, err := dict.NewIsolatedManager(dict.ManagerOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.RegisterDictTableTranslator(be); err != nil {
		t.Fatal(err)
	}
	f, err := dict.NewFrameworkWithManager(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Preload("p3_sex", "p3_bad"); err != nil {
		t.Fatal(err)
	}
	be.failOn = "p3_bad"
	err = f.Preload("p3_bad")
	if err == nil {
		t.Fatal("加载失败应返回错误")
	}
	if v, ok := f.Preloaded("p3_bad", "1"); !ok || v != "旧" {
		t.Fatalf("失败应保留旧快照: %q %v", v, ok)
	}
}

// 后端不支持预加载时的错误措辞。
func TestP3PreloadUnsupported(t *testing.T) {
	m, err := dict.NewIsolatedManager(dict.ManagerOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// 只实现 QueryDict，不实现 DictTableLoader
	if err := m.RegisterDictTableTranslator(isoTwoTranslator{val: "x"}); err != nil {
		t.Fatal(err)
	}
	f, err := dict.NewFrameworkWithManager(m)
	if err != nil {
		t.Fatal(err)
	}
	err = f.Preload("p3_sex")
	if err == nil || !contains(err.Error(), "does not support preload") {
		t.Fatalf("应提示不支持预加载: %v", err)
	}

	// 完全未注册后端
	m2, err := dict.NewIsolatedManager(dict.ManagerOptions{})
	if err != nil {
		t.Fatal(err)
	}
	f2, err := dict.NewFrameworkWithManager(m2)
	if err != nil {
		t.Fatal(err)
	}
	if err := f2.Preload("p3_sex"); err == nil || !contains(err.Error(), "not registered") {
		t.Fatalf("应提示后端未注册: %v", err)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

// ClearCache：Isolated 只换代次、不调用共享存储的 Clear；Legacy 保持历史语义。
func TestP3ClearCacheScope(t *testing.T) {
	store := newRecCache()
	be := newCtl(map[string]map[string]string{"p3_sex": {"1": "男"}})
	base := *dict.GetConfig()
	base.Cache.Enabled = true
	base.Cache.TTL = 60
	base.Cache.CustomCache = store

	m, err := dict.NewIsolatedManager(dict.ManagerOptions{Config: &base})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.RegisterDictTableTranslator(be); err != nil {
		t.Fatal(err)
	}
	f, err := dict.NewFrameworkWithManager(m)
	if err != nil {
		t.Fatal(err)
	}
	type row struct {
		Sex     string `dictTable:"p3_sex" dictField:"SexName"`
		SexName string
	}
	if err := f.Translate(&row{Sex: "1"}); err != nil {
		t.Fatal(err)
	}
	data, _ := store.snapshot()
	if len(data) == 0 {
		t.Fatal("应已写入共享缓存")
	}

	if err := f.ClearCache(); err != nil {
		t.Fatal(err)
	}
	after, _ := store.snapshot()
	if len(after) == 0 {
		t.Fatal("Isolated 的 ClearCache 不得清空共享存储")
	}
	// 换代次后必须回源
	before := be.queries()
	if err := f.Translate(&row{Sex: "1"}); err != nil {
		t.Fatal(err)
	}
	if be.queries() == before {
		t.Fatal("ClearCache 后应回源")
	}

	// Legacy 入口：保持历史语义（调用 CustomCache.Clear）
	dict.RegisterDictTableTranslator(be) // 包级注册（历史签名，无返回值）
	store2 := newRecCache()
	c2 := *dict.GetConfig()
	c2.Cache.CustomCache = store2
	dict.SetConfig(&c2)
	fw2 := dict.NewFramework(&c2)
	_ = fw2.Translate(&row{Sex: "1"})
	if err := fw2.ClearCache(); err != nil {
		t.Fatal(err)
	}
	if d, _ := store2.snapshot(); len(d) != 0 {
		t.Fatalf("Legacy ClearCache 应清空 CustomCache，剩余 %d 条", len(d))
	}
}

// 命名默认策略在 WithManager 下同样走该 manager 的普通路径，指标只记一次。
func TestP3DefaultStrategyAndMetrics(t *testing.T) {
	m, err := dict.NewIsolatedManager(dict.ManagerOptions{})
	if err != nil {
		t.Fatal(err)
	}
	m.RegisterDict("p3_status", map[string]string{"1": "启用"})
	f, err := dict.NewFrameworkWithManager(m)
	if err != nil {
		t.Fatal(err)
	}
	f.Strategies.SetDefaultStrategy(&dict.DefaultTranslateStrategy{})
	type row struct {
		Status     string `dict:"p3_status" dictField:"StatusName"`
		StatusName string
	}
	r := &row{Status: "1"}
	if err := f.Translate(r, &dict.TranslateOptions{Strategy: "named"}); err != nil {
		t.Fatal(err)
	}
	if r.StatusName != "启用" {
		t.Fatalf("命名默认策略应走 manager 的字典: %q", r.StatusName)
	}
	if got := f.GetMetrics()["translate"]; got == nil || got.Count != 1 {
		t.Fatalf("指标应只记录一次: %+v", got)
	}
}
