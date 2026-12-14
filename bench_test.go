package dict

import (
	"fmt"
	"testing"
)

// ==================== Benchmark 测试 ====================

// BenchmarkTranslateSingle 单次翻译性能测试
func BenchmarkTranslateSingle(b *testing.B) {
	initTestData()
	user := &TestUser{
		ID:       1,
		Status:   "1",
		Sex:      "1",
		Type:     "1",
		Priority: "high",
	}

	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = Translate(user)
		// 重置状态，避免缓存影响
		user.StatusName = ""
		user.SexName = ""
		user.TypeName = ""
		user.PriorityName = ""
	}
}

// BenchmarkTranslateBatch 批量翻译性能测试（顺序）
func BenchmarkTranslateBatch(b *testing.B) {
	initTestData()
	items := make([]TestUser, 1000)
	for i := 0; i < 1000; i++ {
		items[i] = TestUser{
			ID:     i,
			Status: fmt.Sprintf("%d", i%4),
			Sex:    fmt.Sprintf("%d", i%3),
			Type:   fmt.Sprintf("%d", i%3+1),
		}
	}

	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = BatchTranslate(&items, false)
		// 重置状态
		for j := range items {
			items[j].StatusName = ""
			items[j].SexName = ""
			items[j].TypeName = ""
		}
	}
}

// BenchmarkTranslateBatchParallel 批量翻译性能测试（并行）
func BenchmarkTranslateBatchParallel(b *testing.B) {
	initTestData()
	items := make([]TestUser, 1000)
	for i := 0; i < 1000; i++ {
		items[i] = TestUser{
			ID:     i,
			Status: fmt.Sprintf("%d", i%4),
			Sex:    fmt.Sprintf("%d", i%3),
			Type:   fmt.Sprintf("%d", i%3+1),
		}
	}

	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = BatchTranslate(&items, true)
		// 重置状态
		for j := range items {
			items[j].StatusName = ""
			items[j].SexName = ""
			items[j].TypeName = ""
		}
	}
}

// BenchmarkTranslateNested 嵌套结构翻译性能测试
func BenchmarkTranslateNested(b *testing.B) {
	initTestData()
	user := &TestUserNested{
		ID:     1,
		Status: "1",
		User: TestUser{
			Status: "1",
			Sex:    "1",
		},
		Device: TestDevice{
			Status: "1",
			Type:   "1",
		},
	}

	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = Translate(user)
		// 重置状态
		user.StatusName = ""
		user.User.StatusName = ""
		user.User.SexName = ""
		user.Device.StatusName = ""
		user.Device.TypeName = ""
	}
}

// BenchmarkTranslateEnum 枚举翻译性能测试
func BenchmarkTranslateEnum(b *testing.B) {
	initTestData()
	user := &TestUser{
		Priority: "high",
	}

	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = Translate(user)
		user.PriorityName = ""
	}
}

// BenchmarkConfigCache 配置缓存性能测试
func BenchmarkConfigCache(b *testing.B) {
	initTestData()
	users := make([]*TestUser, 100)
	for i := 0; i < 100; i++ {
		users[i] = &TestUser{
			ID:     i,
			Status: "1",
			Sex:    "1",
		}
	}

	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		user := users[i%100]
		_ = Translate(user)
		user.StatusName = ""
		user.SexName = ""
	}
}

// Isolated 路径基准：与 Legacy 做双路径对照（同机、同标签翻译器，只是状态绑定不同）。
func newIsolatedForBench() *DictManager {
	m, err := NewIsolatedManager(ManagerOptions{})
	if err != nil {
		panic(err)
	}
	m.RegisterDict("status", map[string]string{"1": "启用", "0": "禁用", "2": "待审核", "3": "已拒绝"})
	m.RegisterDict("sex", map[string]string{"1": "男", "2": "女", "0": "未知"})
	m.RegisterDict("type", map[string]string{"1": "类型A", "2": "类型B", "3": "类型C"})
	_ = m.RegisterEnum("priority", map[string]string{"high": "高优先级", "medium": "中优先级", "low": "低优先级"})
	return m
}

func BenchmarkIsolatedTranslateSingle(b *testing.B) {
	m := newIsolatedForBench()
	user := &TestUser{ID: 1, Status: "1", Sex: "1", Type: "1", Priority: "high"}
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = m.Translate(user)
		user.StatusName, user.SexName, user.TypeName, user.PriorityName = "", "", "", ""
	}
}

func BenchmarkIsolatedTranslateBatch(b *testing.B) {
	m := newIsolatedForBench()
	items := make([]TestUser, 1000)
	for i := 0; i < 1000; i++ {
		items[i] = TestUser{ID: i, Status: "1", Sex: "1", Type: "1"}
	}
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		// 与 BenchmarkTranslateBatch 使用同一入口，保证双路径可比
		_ = m.BatchTranslate(&items, false)
		for j := range items {
			items[j].StatusName, items[j].SexName, items[j].TypeName = "", "", ""
		}
	}
}
