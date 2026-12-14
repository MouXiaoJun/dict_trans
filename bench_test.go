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
