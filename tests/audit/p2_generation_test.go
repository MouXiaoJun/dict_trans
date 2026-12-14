// P2 整改：缓存代次与配置快照的一致性（旧请求绝不写入新代次/新存储）。
package audit

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	dict "github.com/MouXiaoJun/dict_trans"
)

// recCache 记录写入的 key 与 ttl，便于断言"旧代次用旧 TTL、写入旧存储"。
type recCache struct {
	mu   sync.Mutex
	data map[string]string
	ttls map[string]int
	sets int64
}

func newRecCache() *recCache {
	return &recCache{data: map[string]string{}, ttls: map[string]int{}}
}

func (c *recCache) Get(k string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.data[k]
	return v, ok
}

func (c *recCache) Set(k, v string, ttl int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.data[k] = v
	c.ttls[k] = ttl
	atomic.AddInt64(&c.sets, 1)
	return nil
}

func (c *recCache) Delete(k string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.data, k)
	return nil
}

func (c *recCache) Clear() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.data = map[string]string{}
	c.ttls = map[string]int{}
	return nil
}

func (c *recCache) snapshot() (map[string]string, map[string]int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	d := make(map[string]string, len(c.data))
	t := make(map[string]int, len(c.ttls))
	for k, v := range c.data {
		d[k] = v
	}
	for k, v := range c.ttls {
		t[k] = v
	}
	return d, t
}

// genRow 是测试用结构体（dictTable 标签走实例后端）。
type genRow struct {
	Sex     string `dictTable:"p2_gen2" dictField:"SexName"`
	SexName string
}

func waitQueries(t *testing.T, be *ctlBackend, want int64) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if be.queries() >= want {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("后端未被调起：queries=%d", be.queries())
}

// 在途查询 × SetConfig 更换 CustomCache：旧请求只能写旧存储。
func TestP2GenerationInFlightVsSetConfigCustomCache(t *testing.T) {
	oldStore, newStore := newRecCache(), newRecCache()
	be := newCtl(map[string]map[string]string{"p2_gen2": {"1": "旧"}})
	be.block = make(chan struct{})

	base := *dict.GetConfig()
	base.Cache.Enabled = true
	base.Cache.TTL = 60
	base.Cache.CustomCache = oldStore

	m, err := dict.NewIsolatedManager(dict.ManagerOptions{Config: &base})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.RegisterDictTableTranslator(be); err != nil {
		t.Fatal(err)
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = m.Translate(&genRow{Sex: "1"})
	}()
	waitQueries(t, be, 1)

	// 在途期间把 CustomCache 换掉
	cfg := m.GetConfig()
	cfg.Cache.CustomCache = newStore
	cfg.Cache.TTL = 7
	if err := m.SetConfig(cfg); err != nil {
		t.Fatal(err)
	}

	close(be.block)
	<-done

	oldData, oldTTL := oldStore.snapshot()
	newData, _ := newStore.snapshot()
	if len(oldData) != 1 {
		t.Fatalf("旧请求应写入旧存储，实际 %d 条", len(oldData))
	}
	for k := range oldData {
		if oldTTL[k] != 60 {
			t.Fatalf("旧请求应使用旧 TTL，实际 %d", oldTTL[k])
		}
	}
	if len(newData) != 0 {
		t.Fatalf("旧请求绝不能写入新存储，实际 %d 条: %v", len(newData), newData)
	}

	// 新代次：回源 + 使用新 TTL 7
	be.data["p2_gen2"]["1"] = "新"
	r := &genRow{Sex: "1"}
	if err := m.Translate(r); err != nil {
		t.Fatal(err)
	}
	if r.SexName != "新" {
		t.Fatalf("新代次应回源拿到新值，实际 %q", r.SexName)
	}
	nd, nt := newStore.snapshot()
	if len(nd) != 1 {
		t.Fatalf("新代次应写入新存储，实际 %d 条", len(nd))
	}
	for k := range nd {
		if nt[k] != 7 {
			t.Fatalf("新代次应使用新 TTL 7，实际 %d", nt[k])
		}
	}
}

// 在途查询 × ClearCache：旧请求写入旧代次命名空间，新代次必须回源。
func TestP2GenerationInFlightVsClear(t *testing.T) {
	store := newRecCache()
	be := newCtl(map[string]map[string]string{"p2_gen2": {"1": "值"}})
	be.block = make(chan struct{})

	base := *dict.GetConfig()
	base.Cache.Enabled = true
	base.Cache.TTL = 30
	base.Cache.CustomCache = store

	m, err := dict.NewIsolatedManager(dict.ManagerOptions{Config: &base})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.RegisterDictTableTranslator(be); err != nil {
		t.Fatal(err)
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = m.Translate(&genRow{Sex: "1"})
	}()
	waitQueries(t, be, 1)

	m.ClearDictTableCache() // 在途期间换代次

	close(be.block)
	<-done

	// 新代次必须回源（不能被旧请求写入的旧命名空间命中）
	before := be.queries()
	if err := m.Translate(&genRow{Sex: "1"}); err != nil {
		t.Fatal(err)
	}
	if be.queries() == before {
		t.Fatal("Clear 之后的代次应为空，必须回源")
	}
}

// 在途查询 × 后端替换：新代次必须使用新后端，不被旧结果污染。
func TestP2GenerationInFlightVsBackendReplace(t *testing.T) {
	oldBE := newCtl(map[string]map[string]string{"p2_gen2": {"1": "旧库"}})
	oldBE.block = make(chan struct{})
	newBE := newCtl(map[string]map[string]string{"p2_gen2": {"1": "新库"}})

	m, err := dict.NewIsolatedManager(dict.ManagerOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.RegisterDictTableTranslator(oldBE); err != nil {
		t.Fatal(err)
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = m.Translate(&genRow{Sex: "1"})
	}()
	waitQueries(t, oldBE, 1)

	if err := m.RegisterDictTableTranslator(newBE); err != nil { // 替换后端：换代次
		t.Fatal(err)
	}
	close(oldBE.block)
	<-done

	r := &genRow{Sex: "1"}
	if err := m.Translate(r); err != nil {
		t.Fatal(err)
	}
	if r.SexName != "新库" {
		t.Fatalf("换代次后应使用新后端，实际 %q", r.SexName)
	}
	if oldBE.queries() != 1 {
		t.Fatalf("旧后端不应再被查询，实际 %d 次", oldBE.queries())
	}
}

// 三类后端都要隔离（db / dictTable / dictTableTwo）。
type isoDBTranslator struct{ val string }

func (d isoDBTranslator) Query(string, string, string, any) (string, error) { return d.val, nil }

type isoTwoTranslator struct{ val string }

func (t isoTwoTranslator) QueryDict(string, string) (string, error) { return t.val, nil }

func TestP2ThreeKindsBackendIsolation(t *testing.T) {
	type dbRow struct {
		UID     string `db:"table=user,key=id,value=name" dictField:"UName"`
		UName   string
		Sex     string `dictTable:"k_sex" dictField:"SexName"`
		SexName string
		Two     string `dictTableTwo:"k_two" dictField:"TwoName"`
		TwoName string
	}

	mk := func(tag, need string) *dict.DictManager {
		m, err := dict.NewIsolatedManager(dict.ManagerOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if err := m.RegisterDBTranslator(isoDBTranslator{val: "db-" + tag}); err != nil {
			t.Fatal(err)
		}
		if err := m.RegisterDictTableTranslator(newCtl(map[string]map[string]string{"k_sex": {"1": "dt-" + tag}})); err != nil {
			t.Fatal(err)
		}
		if err := m.RegisterDictTableTwoTranslator(isoTwoTranslator{val: "dt2-" + tag}); err != nil {
			t.Fatal(err)
		}
		return m
	}
	a, b := mk("A", "1"), mk("B", "1")
	ra, rb := &dbRow{UID: "1", Sex: "1", Two: "1"}, &dbRow{UID: "1", Sex: "1", Two: "1"}
	if err := a.Translate(ra); err != nil {
		t.Fatal(err)
	}
	if err := b.Translate(rb); err != nil {
		t.Fatal(err)
	}
	if ra.UName != "db-A" || rb.UName != "db-B" {
		t.Fatalf("db: 未隔离 %q / %q", ra.UName, rb.UName)
	}
	if ra.SexName != "dt-A" || rb.SexName != "dt-B" {
		t.Fatalf("dictTable: 未隔离 %q / %q", ra.SexName, rb.SexName)
	}
	if ra.TwoName != "dt2-A" || rb.TwoName != "dt2-B" {
		t.Fatalf("dictTableTwo: 未隔离 %q / %q", ra.TwoName, rb.TwoName)
	}
}

// 枚举 map 所有权：注册后修改原 map 不影响实例。
func TestP2EnumMapOwnership(t *testing.T) {
	m, err := dict.NewIsolatedManager(dict.ManagerOptions{})
	if err != nil {
		t.Fatal(err)
	}
	src := map[string]string{"h": "高"}
	if err := m.RegisterEnum("p2_enum_own", src); err != nil {
		t.Fatal(err)
	}
	src["h"] = "被外部改"
	type row struct {
		Pri     string `enum:"p2_enum_own" dictField:"PriName"`
		PriName string
	}
	r := &row{Pri: "h"}
	if err := m.Translate(r); err != nil {
		t.Fatal(err)
	}
	if r.PriName != "高" {
		t.Fatalf("RegisterEnum 应复制传入 map，实际 %q", r.PriName)
	}
}

// 实例级缓存开关：关闭后不回源也不写缓存（每次直接查后端）。
func TestP2InstanceCacheSwitch(t *testing.T) {
	be := newCtl(map[string]map[string]string{"p2_gen2": {"1": "值"}})
	m, err := dict.NewIsolatedManager(dict.ManagerOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.RegisterDictTableTranslator(be); err != nil {
		t.Fatal(err)
	}
	// 开：第二次命中缓存
	if err := m.Translate(&genRow{Sex: "1"}); err != nil {
		t.Fatal(err)
	}
	q1 := be.queries()
	if err := m.Translate(&genRow{Sex: "1"}); err != nil {
		t.Fatal(err)
	}
	if be.queries() != q1 {
		t.Fatal("缓存开时应命中")
	}
	// 关：每次回源
	m.EnableDictTableCache(false)
	q2 := be.queries()
	for i := 0; i < 3; i++ {
		if err := m.Translate(&genRow{Sex: "1"}); err != nil {
			t.Fatal(err)
		}
	}
	if be.queries() != q2+3 {
		t.Fatalf("缓存关时应每次回源，实际增加 %d", be.queries()-q2)
	}
	// 重开：回到命中
	m.EnableDictTableCache(true)
	if err := m.Translate(&genRow{Sex: "1"}); err != nil {
		t.Fatal(err)
	}
	q3 := be.queries()
	if err := m.Translate(&genRow{Sex: "1"}); err != nil {
		t.Fatal(err)
	}
	if be.queries() != q3 {
		t.Fatal("重新开启后应命中缓存")
	}

	// Legacy 对照：包级开关影响 Legacy 实例
	legacy := dict.NewDictManager()
	if err := legacy.RegisterDictTableTranslator(be); err != nil {
		t.Fatal(err)
	}
	legacy.EnableDictTableCache(false)
	if err := legacy.Translate(&genRow{Sex: "1"}); err != nil {
		t.Fatal(err)
	}
	before := be.queries()
	if err := legacy.Translate(&genRow{Sex: "1"}); err != nil {
		t.Fatal(err)
	}
	if be.queries() == before {
		t.Fatal("Legacy 关闭缓存后应回源")
	}
	legacy.EnableDictTableCache(true)
	_ = context.Background
}
