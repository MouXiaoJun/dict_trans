package dict

import (
	"sync/atomic"
	"testing"
)

// 回归：并行批量时，一个对象既是某元素的嵌套指针子节点、又是另一个顶层元素，
// 两条路径会落到不同 worker 的分片里并发写同一对象（go test -race 可复现）。
// 旧版本顶层元素不记 visited，所以只靠 shared.mark 挡不住。
func TestParallelTopLevelAliasIsTranslatedOnce(t *testing.T) {
	RegisterDict("alias_status", map[string]string{"1": "启用"})

	type node struct {
		Status     string `dict:"alias_status" dictField:"StatusName"`
		StatusName string
		Child      *node
	}

	// 分片数与长度固定，保证父在靠前的分片、子落在靠后的分片，才可能并发
	const n = 8192
	items := make([]*node, n)
	children := make([]*node, n/2)
	for i := range items {
		items[i] = &node{Status: "1"}
	}
	for i := 0; i < n/2; i++ {
		child := &node{Status: "1"}
		children[i] = child
		items[i].Child = child // 父在 [0, n/2)
		items[n/2+i] = child   // 子又作为顶层元素在 [n/2, n)
	}

	if err := BatchTranslate(&items, true); err != nil {
		t.Fatal(err)
	}
	for i, it := range items {
		if it.StatusName != "启用" {
			t.Fatalf("items[%d].StatusName = %q, want 启用", i, it.StatusName)
		}
	}
}

// 并行与顺序必须得到一致结果（含别名与嵌套指针共享的场景）
func TestParallelMatchesSequentialWithSharedNodes(t *testing.T) {
	RegisterDict("alias_sex", map[string]string{"1": "男", "2": "女"})

	type user struct {
		Sex     string `dict:"alias_sex" dictField:"SexName"`
		SexName string
	}
	type row struct {
		Owner *user
		Peers []*user
	}

	shared := &user{Sex: "2"}
	rows := make([]row, 500)
	for i := range rows {
		rows[i] = row{Owner: &user{Sex: "1"}, Peers: []*user{shared}}
	}

	seq := make([]row, len(rows))
	copy(seq, rows)
	if err := BatchTranslate(&seq, false); err != nil {
		t.Fatal(err)
	}
	par := make([]row, len(rows))
	copy(par, rows)
	if err := BatchTranslate(&par, true); err != nil {
		t.Fatal(err)
	}
	for i := range seq {
		if seq[i].Owner.SexName != par[i].Owner.SexName || seq[i].Peers[0].SexName != par[i].Peers[0].SexName {
			t.Fatalf("row %d: sequential %q/%q != parallel %q/%q", i,
				seq[i].Owner.SexName, seq[i].Peers[0].SexName,
				par[i].Owner.SexName, par[i].Peers[0].SexName)
		}
	}
	if shared.SexName != "女" {
		t.Fatalf("shared node translated wrong: %q", shared.SexName)
	}
}

// MaxConcurrency 必须真正影响并行批量（旧版本硬编码 10 个 worker）
func TestParallelHonorsMaxConcurrency(t *testing.T) {
	RegisterDict("alias_status", map[string]string{"1": "启用"})

	var inFlight, peak int64
	RegisterTranslator("alias_counter", TranslatorFunc(func(any, string, string) (string, error) {
		cur := atomic.AddInt64(&inFlight, 1)
		for {
			old := atomic.LoadInt64(&peak)
			if cur <= old || atomic.CompareAndSwapInt64(&peak, old, cur) {
				break
			}
		}
		for i := 0; i < 20000; i++ { // 拉长窗口，让并发可见
			_ = i
		}
		atomic.AddInt64(&inFlight, -1)
		return "ok", nil
	}))
	type slow struct {
		Code     string `translate:"alias_counter" dictField:"CodeName"`
		CodeName string
	}

	old := GetConfig()
	cfg := *old
	cfg.Performance.MaxConcurrency = 2
	SetConfig(&cfg)
	t.Cleanup(func() { SetConfig(old); atomic.StoreInt64(&peak, 0) })

	items := make([]slow, 4096)
	for i := range items {
		items[i].Code = "x"
	}
	if err := BatchTranslate(&items, true); err != nil {
		t.Fatal(err)
	}
	if got := atomic.LoadInt64(&peak); got > 2 {
		t.Fatalf("MaxConcurrency=2 时并发峰值 = %d, want <= 2", got)
	}
	if got := atomic.LoadInt64(&peak); got < 2 {
		t.Fatalf("并行没有生效：峰值 = %d", got)
	}
}

// BatchOptions.Concurrency 必须控制本次并行批量的 worker 数
func TestBatchOptionsConcurrency(t *testing.T) {
	var inFlight, peak int64
	RegisterTranslator("alias_counter2", TranslatorFunc(func(any, string, string) (string, error) {
		cur := atomic.AddInt64(&inFlight, 1)
		for {
			old := atomic.LoadInt64(&peak)
			if cur <= old || atomic.CompareAndSwapInt64(&peak, old, cur) {
				break
			}
		}
		for i := 0; i < 20000; i++ {
			_ = i
		}
		atomic.AddInt64(&inFlight, -1)
		return "ok", nil
	}))
	type slow struct {
		Code     string `translate:"alias_counter2" dictField:"CodeName"`
		CodeName string
	}
	items := make([]slow, 4096)
	for i := range items {
		items[i].Code = "x"
	}
	t.Cleanup(func() { atomic.StoreInt64(&peak, 0) })

	// Concurrency=1：不允许并发
	if err := TranslateBatch(&items, &BatchOptions{Parallel: true, BatchQuery: false, Concurrency: 1}); err != nil {
		t.Fatal(err)
	}
	if got := atomic.LoadInt64(&peak); got != 1 {
		t.Fatalf("Concurrency=1 时并发峰值 = %d, want 1", got)
	}
	if items[0].CodeName != "ok" {
		t.Fatalf("翻译未生效: %q", items[0].CodeName)
	}

	// Concurrency=3：应出现并发
	atomic.StoreInt64(&peak, 0)
	if err := TranslateBatch(&items, &BatchOptions{Parallel: true, BatchQuery: false, Concurrency: 3}); err != nil {
		t.Fatal(err)
	}
	if got := atomic.LoadInt64(&peak); got < 2 || got > 3 {
		t.Fatalf("Concurrency=3 时并发峰值 = %d, want 2..3", got)
	}
}

// TranslateOptions.Parallel 必须真的走并行路径
func TestTranslateOptionsParallelIsWired(t *testing.T) {
	var peak, inFlight int64
	RegisterTranslator("alias_counter3", TranslatorFunc(func(any, string, string) (string, error) {
		cur := atomic.AddInt64(&inFlight, 1)
		for {
			old := atomic.LoadInt64(&peak)
			if cur <= old || atomic.CompareAndSwapInt64(&peak, old, cur) {
				break
			}
		}
		for i := 0; i < 20000; i++ {
			_ = i
		}
		atomic.AddInt64(&inFlight, -1)
		return "ok", nil
	}))
	type slow struct {
		Code     string `translate:"alias_counter3" dictField:"CodeName"`
		CodeName string
	}
	items := make([]slow, 1024)
	for i := range items {
		items[i].Code = "x"
	}
	t.Cleanup(func() { atomic.StoreInt64(&peak, 0) })

	if err := TranslateWithOptions(&items, &TranslateOptions{Parallel: true, SkipCache: true}); err != nil {
		t.Fatal(err)
	}
	if got := atomic.LoadInt64(&peak); got < 2 {
		t.Fatalf("TranslateOptions.Parallel 未生效：并发峰值 = %d", got)
	}
}
