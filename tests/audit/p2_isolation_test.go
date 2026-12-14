// P2 数据与缓存隔离（v1.4.0）的契约测试：同一执行代码、不同状态绑定。
// 所有用例都只在公开 API 上断言；"Isolated 不回落全局"是核心断言。
package audit

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	dict "github.com/MouXiaoJun/dict_trans"
)

// ---- 可控后端：数据 + 计数 + 可选阻塞 ----

type ctlBackend struct {
	data   map[string]map[string]string // dictType -> key -> value
	single int64
	block  chan struct{} // 非 nil 时每次查询阻塞到该 channel 关闭
}

func newCtl(data map[string]map[string]string) *ctlBackend {
	return &ctlBackend{data: data}
}

func (b *ctlBackend) wait() {
	if b.block != nil {
		<-b.block
	}
}

func (b *ctlBackend) QueryDict(dictType, dictKey string) (string, error) {
	atomic.AddInt64(&b.single, 1)
	b.wait()
	return b.data[dictType][dictKey], nil
}

func (b *ctlBackend) QueryDictBatch(_ context.Context, dictType string, keys []string) (map[string]string, error) {
	atomic.AddInt64(&b.single, 1)
	b.wait()
	out := map[string]string{}
	for _, k := range keys {
		if v, ok := b.data[dictType][k]; ok {
			out[k] = v
		}
	}
	return out, nil
}

func (b *ctlBackend) LoadDict(_ context.Context, dictType string) (map[string]string, error) {
	atomic.AddInt64(&b.single, 1)
	b.wait()
	return b.data[dictType], nil
}

func (b *ctlBackend) queries() int64 { return atomic.LoadInt64(&b.single) }

// ---- 枚举隔离 ----

func TestP2EnumIsolation(t *testing.T) {
	a, err := dict.NewIsolatedManager(dict.ManagerOptions{})
	if err != nil {
		t.Fatal(err)
	}
	b, err := dict.NewIsolatedManager(dict.ManagerOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.RegisterEnum("p2_pri", map[string]string{"h": "A-高"}); err != nil {
		t.Fatal(err)
	}
	if err := b.RegisterEnum("p2_pri", map[string]string{"h": "B-高"}); err != nil {
		t.Fatal(err)
	}

	type row struct {
		Pri     string `enum:"p2_pri" dictField:"PriName"`
		PriName string
	}
	ra, rb := &row{Pri: "h"}, &row{Pri: "h"}
	if err := a.Translate(ra); err != nil {
		t.Fatal(err)
	}
	if err := b.Translate(rb); err != nil {
		t.Fatal(err)
	}
	if ra.PriName != "A-高" || rb.PriName != "B-高" {
		t.Fatalf("枚举未隔离: A=%q B=%q", ra.PriName, rb.PriName)
	}

	// 包级注册不影响 Isolated；Isolated 注册不影响包级
	dict.RegisterEnum("p2_pri", map[string]string{"h": "GLOBAL"})
	if got := b.GetConfig(); got == nil {
		t.Fatal("unexpected")
	}
	rb2 := &row{Pri: "h"}
	if err := b.Translate(rb2); err != nil {
		t.Fatal(err)
	}
	if rb2.PriName != "B-高" {
		t.Fatalf("包级 RegisterEnum 不应影响 Isolated: %q", rb2.PriName)
	}
	if err := a.RegisterEnum("p2_pri_iso_only", map[string]string{"x": "ISO"}); err != nil {
		t.Fatal(err)
	}
	type row2 struct {
		Pri     string `enum:"p2_pri_iso_only" dictField:"PriName"`
		PriName string
	}
	legacy := dict.NewDictManager()
	rl := &row2{Pri: "x"}
	if err := legacy.Translate(rl); err == nil && rl.PriName != "" {
		t.Fatalf("Isolated 的 RegisterEnum 不应影响 Legacy: %q", rl.PriName)
	}
}

// ---- DB 后端与结果缓存隔离 ----

func TestP2BackendAndCacheIsolation(t *testing.T) {
	b1 := newCtl(map[string]map[string]string{"p2_sex": {"1": "男(1)"}})
	b2 := newCtl(map[string]map[string]string{"p2_sex": {"1": "女(2)"}})

	a, err := dict.NewIsolatedManager(dict.ManagerOptions{})
	if err != nil {
		t.Fatal(err)
	}
	b, err := dict.NewIsolatedManager(dict.ManagerOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.RegisterDictTableTranslator(b1); err != nil {
		t.Fatal(err)
	}
	if err := b.RegisterDictTableTranslator(b2); err != nil {
		t.Fatal(err)
	}

	type row struct {
		Sex     string `dictTable:"p2_sex" dictField:"SexName"`
		SexName string
	}
	ra, rb := &row{Sex: "1"}, &row{Sex: "1"}
	if err := a.Translate(ra); err != nil {
		t.Fatal(err)
	}
	if err := b.Translate(rb); err != nil {
		t.Fatal(err)
	}
	if ra.SexName != "男(1)" || rb.SexName != "女(2)" {
		t.Fatalf("后端未隔离: A=%q B=%q", ra.SexName, rb.SexName)
	}

	// 各实例缓存独立：A 清理不影响 B
	before := b2.queries()
	a.ClearDictTableCache()
	if err := b.Translate(&row{Sex: "1"}); err != nil {
		t.Fatal(err)
	}
	if b2.queries() != before {
		t.Fatal("A 的 Clear 不应让 B 回源")
	}
	// A 自己清理后会回源
	q := b1.queries()
	a.ClearDictTableCache()
	if err := a.Translate(&row{Sex: "1"}); err != nil {
		t.Fatal(err)
	}
	if b1.queries() == q {
		t.Fatal("A 清理后应回源")
	}

	// 包级注册不影响 Isolated：必须用**新对象**断言，并先清实例缓存强制回源
	global := newCtl(map[string]map[string]string{"p2_sex": {"1": "全局"}})
	dict.RegisterDictTableTranslator(global)
	a.ClearDictTableCache()
	fresh := &row{Sex: "1"}
	if err := a.Translate(fresh); err != nil {
		t.Fatal(err)
	}
	if fresh.SexName != "男(1)" {
		t.Fatalf("包级注册不应影响 Isolated，实际 %q", fresh.SexName)
	}
	if global.queries() != 0 {
		t.Fatalf("Isolated 不应访问包级后端，实际查询 %d 次", global.queries())
	}
}

// 未注册后端的 Isolated 必须报错，不得回落全局。
func TestP2IsolatedNeverFallsBackToGlobalBackend(t *testing.T) {
	global := newCtl(map[string]map[string]string{"p2_nofb": {"1": "全局"}})
	dict.RegisterDictTableTranslator(global)

	iso, err := dict.NewIsolatedManager(dict.ManagerOptions{})
	if err != nil {
		t.Fatal(err)
	}
	type row struct {
		Sex     string `dictTable:"p2_nofb" dictField:"SexName"`
		SexName string
	}
	err = iso.Translate(&row{Sex: "1"})
	if err == nil {
		t.Fatal("未注册后端的 Isolated 必须报错")
	}
	if got := global.queries(); got != 0 {
		t.Fatalf("不得访问全局后端，实际查询 %d 次", got)
	}
}

// 共享 CustomCache：键与清理都按实例命名空间隔离。
func TestP2SharedCustomCacheIsolation(t *testing.T) {
	type recorder struct {
		mu sync.Mutex
		m  map[string]string
	}
	store := &recorder{m: map[string]string{}}
	get := func(k string) (string, bool) {
		store.mu.Lock()
		defer store.mu.Unlock()
		v, ok := store.m[k]
		return v, ok
	}
	set := func(k, v string, _ int) error {
		store.mu.Lock()
		defer store.mu.Unlock()
		store.m[k] = v
		return nil
	}
	del := func(k string) error {
		store.mu.Lock()
		defer store.mu.Unlock()
		delete(store.m, k)
		return nil
	}
	clearAll := func() error {
		store.mu.Lock()
		defer store.mu.Unlock()
		store.m = map[string]string{}
		return nil
	}
	cache := cacheFuncs{get: get, set: set, del: del, clear: clearAll}

	b1 := newCtl(map[string]map[string]string{"p2_shared": {"1": "A"}})
	b2 := newCtl(map[string]map[string]string{"p2_shared": {"1": "B"}})

	base := *dict.GetConfig()
	base.Cache.Enabled = true
	base.Cache.TTL = 60
	base.Cache.CustomCache = cache

	a, err := dict.NewIsolatedManager(dict.ManagerOptions{Config: &base})
	if err != nil {
		t.Fatal(err)
	}
	b, err := dict.NewIsolatedManager(dict.ManagerOptions{Config: &base})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.RegisterDictTableTranslator(b1); err != nil {
		t.Fatal(err)
	}
	if err := b.RegisterDictTableTranslator(b2); err != nil {
		t.Fatal(err)
	}

	type row struct {
		Sex     string `dictTable:"p2_shared" dictField:"SexName"`
		SexName string
	}
	if err := a.Translate(&row{Sex: "1"}); err != nil {
		t.Fatal(err)
	}
	if err := b.Translate(&row{Sex: "1"}); err != nil {
		t.Fatal(err)
	}
	// 各自命中的是自己的值（键命名空间隔离）
	store.mu.Lock()
	n := len(store.m)
	keys := make([]string, 0, n)
	for k := range store.m {
		keys = append(keys, k)
	}
	store.mu.Unlock()
	if n < 2 {
		t.Fatalf("两个实例应写入各自的键，实际 %d 条: %v", n, keys)
	}

	// A 清理只换自己的命名空间，不调用共享存储的 Clear()
	a.ClearDictTableCache()
	store.mu.Lock()
	after := len(store.m)
	store.mu.Unlock()
	if after == 0 {
		t.Fatal("实例级 Clear 不得清空共享存储")
	}
	rb := &row{Sex: "1"}
	if err := b.Translate(rb); err != nil {
		t.Fatal(err)
	}
	if rb.SexName != "B" {
		t.Fatalf("B 应继续命中自己的缓存: %q", rb.SexName)
	}
}

type cacheFuncs struct {
	get   func(string) (string, bool)
	set   func(string, string, int) error
	del   func(string) error
	clear func() error
}

func (c cacheFuncs) Get(k string) (string, bool)    { return c.get(k) }
func (c cacheFuncs) Set(k, v string, ttl int) error { return c.set(k, v, ttl) }
func (c cacheFuncs) Delete(k string) error          { return c.del(k) }
func (c cacheFuncs) Clear() error                   { return c.clear() }

// ---- 字典 map 所有权 ----

func TestP2DictMapOwnership(t *testing.T) {
	iso, err := dict.NewIsolatedManager(dict.ManagerOptions{})
	if err != nil {
		t.Fatal(err)
	}
	src := map[string]string{"1": "启用"}
	iso.RegisterDict("p2_own", src) // 既有方法，签名不变（无返回值）

	type row struct {
		Status     string `dict:"p2_own" dictField:"StatusName"`
		StatusName string
	}
	src["1"] = "被外部改成脏值" // Isolated 应不受影响
	r := &row{Status: "1"}
	if err := iso.Translate(r); err != nil {
		t.Fatal(err)
	}
	if r.StatusName != "启用" {
		t.Fatalf("Isolated 的 RegisterDict 应复制传入 map: %q", r.StatusName)
	}

	got := iso.GetDict("p2_own")
	got["1"] = "改副本"
	if again := iso.GetDict("p2_own")["1"]; again != "启用" {
		t.Fatalf("Isolated 的 GetDict 应返回副本: %q", again)
	}

	// Legacy 保持历史引用语义
	legacy := dict.NewDictManager()
	legacy.RegisterDict("p2_legacy_ref", map[string]string{"1": "旧值"})
	legacy.GetDict("p2_legacy_ref")["1"] = "旧值-就地改"
	if got := legacy.GetDict("p2_legacy_ref")["1"]; got != "旧值-就地改" {
		t.Fatalf("Legacy 应保持引用语义: %q", got)
	}
}

// ---- 解包器：始终作用于所属实例 ----

func TestP2UnwrapperIsInstanceScoped(t *testing.T) {
	type inner struct {
		Status     string `dict:"p2_unwrap" dictField:"StatusName"`
		StatusName string
	}
	// Inner 用 interface 承载：遍历不会进入接口字段，因此只有解包器能把它交给翻译。
	type wrapper struct{ Inner any }

	iso, err := dict.NewIsolatedManager(dict.ManagerOptions{})
	if err != nil {
		t.Fatal(err)
	}
	iso.RegisterDict("p2_unwrap", map[string]string{"1": "启用"})
	err = iso.RegisterUnWrapper(dict.UnWrapperFunc(func(v any) (any, error) {
		if w, ok := v.(*wrapper); ok {
			return w.Inner, nil
		}
		return nil, fmt.Errorf("not a wrapper")
	}))
	if err != nil {
		t.Fatal(err)
	}
	in := &inner{Status: "1"}
	w := &wrapper{Inner: in}
	if err := iso.Translate(w); err != nil {
		t.Fatal(err)
	}
	if in.StatusName != "启用" {
		t.Fatalf("实例解包器未生效: %q", in.StatusName)
	}

	// Legacy 实例不受 iso 的解包器影响（全局没有注册同名解包器）
	legacy := dict.NewDictManager()
	legacy.RegisterDict("p2_unwrap", map[string]string{"1": "启用"})
	in2 := &inner{Status: "1"}
	w2 := &wrapper{Inner: in2}
	_ = legacy.Translate(w2)
	if in2.StatusName != "" {
		t.Fatalf("Isolated 的解包器不应影响 Legacy: %q", in2.StatusName)
	}
}

// ---- 注册校验 ----

func TestP2RegistrationValidation(t *testing.T) {
	m, err := dict.NewIsolatedManager(dict.ManagerOptions{})
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		err  error
	}{
		{"nil DBTranslator", m.RegisterDBTranslator(nil)},
		{"typed nil DBTranslator", m.RegisterDBTranslator((*typedNilDB)(nil))},
		{"nil DictTableTranslator", m.RegisterDictTableTranslator(nil)},
		{"nil DictTableTwoTranslator", m.RegisterDictTableTwoTranslator(nil)},
		{"nil UnWrapper", m.RegisterUnWrapper(nil)},
		{"empty enum name", m.RegisterEnum("", map[string]string{"1": "x"})},
	}
	for _, c := range cases {
		if c.err == nil {
			t.Fatalf("%s 应返回错误", c.name)
		}
		if !errors.Is(c.err, dict.ErrInvalidRegistration) {
			t.Fatalf("%s 应包装 ErrInvalidRegistration: %v", c.name, c.err)
		}
	}

	// 空枚举 map 合法
	if err := m.RegisterEnum("p2_empty", nil); err != nil {
		t.Fatalf("空枚举应合法: %v", err)
	}
}

type typedNilDB struct{}

func (*typedNilDB) Query(string, string, string, any) (string, error) { return "", nil }

// ---- 缓存代次：在途旧请求不得写入新代次 ----

func TestP2ConfigChangeGeneration(t *testing.T) {
	be := newCtl(map[string]map[string]string{"p2_gen": {"1": "旧值"}})
	be.block = make(chan struct{})

	m, err := dict.NewIsolatedManager(dict.ManagerOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.RegisterDictTableTranslator(be); err != nil {
		t.Fatal(err)
	}

	type row struct {
		Sex     string `dictTable:"p2_gen" dictField:"SexName"`
		SexName string
	}

	// 开一个在途查询（阻塞在 be.block 上）
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = m.Translate(&row{Sex: "1"})
	}()

	// 等它进入后端
	deadline := time.Now().Add(2 * time.Second)
	for be.queries() == 0 && time.Now().Before(deadline) {
		time.Sleep(2 * time.Millisecond)
	}
	if be.queries() == 0 {
		close(be.block)
		t.Fatal("在途查询未进入后端")
	}

	// 在途期间改配置（保守失效：换代次）
	cfg := m.GetConfig()
	cfg.Cache.TTL = 1
	if err := m.SetConfig(cfg); err != nil {
		t.Fatal(err)
	}

	// 放行旧请求
	close(be.block)
	<-done

	// 新请求必须回源（新代次为空），且拿到的是后端当前值
	be.data["p2_gen"]["1"] = "新值"
	before := be.queries()
	r := &row{Sex: "1"}
	if err := m.Translate(r); err != nil {
		t.Fatal(err)
	}
	if be.queries() == before {
		t.Fatal("SetConfig 后新代次应为空，必须回源")
	}
	if r.SexName != "新值" {
		t.Fatalf("新代次不应含旧值: %q", r.SexName)
	}
}

// SkipCache 与批量预取都必须走所属实例的后端。
func TestP2SkipCacheAndPrefetchUseInstanceBackend(t *testing.T) {
	be := newCtl(map[string]map[string]string{"p2_skip": {"1": "值"}})
	iso, err := dict.NewIsolatedManager(dict.ManagerOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := iso.RegisterDictTableTranslator(be); err != nil {
		t.Fatal(err)
	}
	type row struct {
		Sex     string `dictTable:"p2_skip" dictField:"SexName"`
		SexName string
	}

	// SkipCache：每次都回源
	for i := 0; i < 3; i++ {
		if err := iso.TranslateWithOptions(&row{Sex: "1"}, &dict.TranslateOptions{SkipCache: true}); err != nil {
			t.Fatal(err)
		}
	}
	if got := be.queries(); got < 3 {
		t.Fatalf("SkipCache 应每次回源，实际 %d 次", got)
	}

	// 批量：走实例后端的批查接口（这里断言不 panic 且结果正确）
	items := make([]row, 20)
	for i := range items {
		items[i] = row{Sex: "1"}
	}
	if err := iso.Translate(&items); err != nil {
		t.Fatal(err)
	}
	if items[0].SexName != "值" {
		t.Fatalf("批量翻译结果: %q", items[0].SexName)
	}
}

var _ = atomic.AddInt64
