package dict

// P4 三方基准的公共部分（Legacy 侧）。同一份文件可放回 v1.3.4 源码树运行，
// 因此只能用 v1.3.4 已存在的公开 API。

import (
	"context"
	"testing"
)

type p4Row struct {
	ID         int
	Status     string `dict:"p4_status" dictField:"StatusName"`
	Sex        string `dict:"p4_sex" dictField:"SexName"`
	Pri        string `enum:"p4_pri" dictField:"PriName"`
	StatusName string
	SexName    string
	PriName    string
	Nest       *p4Nested
}

type p4Nested struct {
	Code     string `dict:"p4_sex" dictField:"CodeName"`
	CodeName string
}

type p4TableRow struct {
	Sex     string `dictTable:"p4_sex_db" dictField:"SexName"`
	SexName string
}

// p4Backend 是测试内的字典表后端（不引入依赖）。
type p4Backend struct {
	data    map[string]map[string]string
	single  int64
	batched int64
}

func (b *p4Backend) QueryDict(dictType, dictKey string) (string, error) {
	b.single++
	return b.data[dictType][dictKey], nil
}

func (b *p4Backend) QueryDictBatch(_ context.Context, dictType string, keys []string) (map[string]string, error) {
	b.batched++
	out := map[string]string{}
	for _, k := range keys {
		if v, ok := b.data[dictType][k]; ok {
			out[k] = v
		}
	}
	return out, nil
}

func p4Register(m *DictManager) *p4Backend {
	m.RegisterDict("p4_status", map[string]string{"1": "启用", "0": "禁用"})
	m.RegisterDict("p4_sex", map[string]string{"1": "男", "2": "女"})
	RegisterEnum("p4_pri", map[string]string{"h": "高", "l": "低"})
	be := &p4Backend{data: map[string]map[string]string{"p4_sex_db": {"1": "男", "2": "女"}}}
	RegisterDictTableTranslator(be)
	ClearDictTableCache()
	return be
}

func p4Rows(n int) []p4Row {
	rows := make([]p4Row, n)
	for i := range rows {
		rows[i] = p4Row{ID: i, Status: "1", Sex: "1", Pri: "h", Nest: &p4Nested{Code: "2"}}
	}
	return rows
}

// ---- Legacy 侧基准 ----

func BenchmarkP4LegacyMemory(b *testing.B) {
	m := NewDictManager()
	p4Register(m)
	rows := p4Rows(1)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = m.Translate(&rows)
		rows[0].StatusName, rows[0].SexName, rows[0].PriName, rows[0].Nest.CodeName = "", "", "", ""
	}
}

func BenchmarkP4LegacyNested(b *testing.B) {
	m := NewDictManager()
	p4Register(m)
	r := p4Row{Status: "1", Sex: "1", Pri: "h", Nest: &p4Nested{Code: "1"}}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = m.Translate(&r)
		r.StatusName, r.SexName, r.PriName, r.Nest.CodeName = "", "", "", ""
	}
}

func BenchmarkP4LegacyDBHit(b *testing.B) {
	m := NewDictManager()
	p4Register(m)
	r := &p4TableRow{Sex: "1"}
	_ = m.Translate(r) // 预热缓存
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = m.Translate(r)
	}
}

func BenchmarkP4LegacyDBMiss(b *testing.B) {
	m := NewDictManager()
	be := p4Register(m)
	r := &p4TableRow{Sex: "1"}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		be.single = 0
		ClearDictTableCache() // 强制未命中
		_ = m.Translate(r)
	}
}

func BenchmarkP4LegacyPrefetch(b *testing.B) {
	m := NewDictManager()
	p4Register(m)
	items := make([]p4TableRow, 1000)
	for i := range items {
		items[i] = p4TableRow{Sex: "1"}
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ClearDictTableCache()
		_ = m.BatchTranslate(&items, false)
	}
}

func BenchmarkP4LegacyFramework(b *testing.B) {
	be := p4Register(NewDictManager())
	f := NewFramework(nil)
	f.RegisterDict("p4_status", map[string]string{"1": "启用"})
	r := &p4Row{Status: "1", Sex: "1", Pri: "h", Nest: &p4Nested{Code: "1"}}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = f.Translate(r)
		r.StatusName, r.SexName, r.PriName, r.Nest.CodeName = "", "", "", ""
	}
	_ = be
}
