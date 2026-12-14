package dict

// P4 三方基准的 Isolated 侧（v1.3.4 没有这些 API，所以单独成文件，不回放旧树）。

import (
	"testing"
)

func p4Isolated(b *testing.B) (*DictManager, *p4Backend) {
	b.Helper()
	m, err := NewIsolatedManager(ManagerOptions{})
	if err != nil {
		b.Fatal(err)
	}
	m.RegisterDict("p4_status", map[string]string{"1": "启用", "0": "禁用"})
	m.RegisterDict("p4_sex", map[string]string{"1": "男", "2": "女"})
	if err := m.RegisterEnum("p4_pri", map[string]string{"h": "高", "l": "低"}); err != nil {
		b.Fatal(err)
	}
	be := &p4Backend{data: map[string]map[string]string{"p4_sex_db": {"1": "男", "2": "女"}}}
	if err := m.RegisterDictTableTranslator(be); err != nil {
		b.Fatal(err)
	}
	return m, be
}

func p4IsoRows(n int) []p4Row {
	rows := make([]p4Row, n)
	for i := range rows {
		rows[i] = p4Row{ID: i, Status: "1", Sex: "1", Pri: "h", Nest: &p4Nested{Code: "2"}}
	}
	return rows
}

// p4SkipCache 复用同一个 SkipCache 选项对象（测"未命中查询"而不含清理开销）。
var p4SkipCache = &TranslateOptions{SkipCache: true}

func BenchmarkP4IsolatedMemory(b *testing.B) {
	m, _ := p4Isolated(b)
	rows := p4IsoRows(1)
	_ = m.Translate(&rows)
	p4Assert(b, &rows[0])
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = m.Translate(&rows)
		rows[0].StatusName, rows[0].SexName, rows[0].PriName, rows[0].Nest.CodeName = "", "", "", ""
	}
}

func BenchmarkP4IsolatedNested(b *testing.B) {
	m, _ := p4Isolated(b)
	r := p4Row{Status: "1", Sex: "1", Pri: "h", Nest: &p4Nested{Code: "1"}}
	_ = m.Translate(&r)
	p4Assert(b, &r)
	if r.Nest.CodeName != "男" {
		b.Fatalf("嵌套字段未翻译: %q", r.Nest.CodeName)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = m.Translate(&r)
		r.StatusName, r.SexName, r.PriName, r.Nest.CodeName = "", "", "", ""
	}
}

func BenchmarkP4IsolatedDBHit(b *testing.B) {
	m, _ := p4Isolated(b)
	r := &p4TableRow{Sex: "1"}
	_ = m.Translate(r)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = m.Translate(r)
	}
}

func BenchmarkP4IsolatedDBMiss(b *testing.B) {
	m, be := p4Isolated(b)
	r := &p4TableRow{Sex: "1"}
	if err := m.TranslateWithOptions(r, p4SkipCache); err != nil {
		b.Fatal(err)
	}
	if be.single == 0 {
		b.Fatal("未命中路径未生效")
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = m.TranslateWithOptions(r, p4SkipCache)
	}
}

func BenchmarkP4IsolatedClearAndTranslate(b *testing.B) {
	m, be := p4Isolated(b)
	r := &p4TableRow{Sex: "1"}
	_ = m.Translate(r)
	if be.single == 0 {
		b.Fatal("预热失败")
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		m.ClearDictTableCache()
		_ = m.Translate(r)
	}
}

func BenchmarkP4IsolatedPrefetch(b *testing.B) {
	m, _ := p4Isolated(b)
	items := make([]p4TableRow, 1000)
	for i := range items {
		items[i] = p4TableRow{Sex: "1"}
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		m.ClearDictTableCache()
		_ = m.BatchTranslate(&items, false)
	}
}

func BenchmarkP4IsolatedFramework(b *testing.B) {
	m, _ := p4Isolated(b)
	f, err := NewFrameworkWithManager(m)
	if err != nil {
		b.Fatal(err)
	}
	r := &p4Row{Status: "1", Sex: "1", Pri: "h", Nest: &p4Nested{Code: "1"}}
	if err := f.Translate(r); err != nil {
		b.Fatal(err)
	}
	p4Assert(b, r)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = f.Translate(r)
		r.StatusName, r.SexName, r.PriName, r.Nest.CodeName = "", "", "", ""
	}
}
