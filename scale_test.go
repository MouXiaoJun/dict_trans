package dict

import (
	"fmt"
	"runtime"
	"testing"
	"time"
)

// ==================== 性能对比测试 ====================

// TestPerformanceComparison 性能对比测试
func TestPerformanceComparison(t *testing.T) {
	initTestData()
	const dataSize = 10000

	// 准备数据
	items := make([]TestUser, dataSize)
	for i := 0; i < dataSize; i++ {
		items[i] = TestUser{
			ID:     i,
			Status: fmt.Sprintf("%d", i%4),
			Sex:    fmt.Sprintf("%d", i%3),
			Type:   fmt.Sprintf("%d", i%3+1),
		}
	}

	// 测试顺序处理
	items1 := make([]TestUser, dataSize)
	copy(items1, items)
	start1 := time.Now()
	err1 := BatchTranslate(&items1, false)
	duration1 := time.Since(start1)
	if err1 != nil {
		t.Fatalf("顺序处理失败: %v", err1)
	}

	// 测试并行处理
	items2 := make([]TestUser, dataSize)
	copy(items2, items)
	start2 := time.Now()
	err2 := BatchTranslate(&items2, true)
	duration2 := time.Since(start2)
	if err2 != nil {
		t.Fatalf("并行处理失败: %v", err2)
	}

	// 验证结果一致性
	for i := 0; i < 100; i++ { // 抽样验证
		if items1[i].StatusName != items2[i].StatusName {
			t.Errorf("结果不一致 at index %d: 顺序=%s, 并行=%s", i, items1[i].StatusName, items2[i].StatusName)
		}
	}

	t.Logf("数据量: %d", dataSize)
	t.Logf("顺序处理耗时: %v (%.0f items/s)", duration1, float64(dataSize)/duration1.Seconds())
	t.Logf("并行处理耗时: %v (%.0f items/s)", duration2, float64(dataSize)/duration2.Seconds())
	t.Logf("性能提升: %.2f%%", (1-float64(duration2)/float64(duration1))*100)
}

// TestMemoryUsage 内存使用测试
func TestMemoryUsage(t *testing.T) {
	initTestData()
	const iterations = 10000

	var m1, m2 runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&m1)

	// 执行大量翻译操作
	for i := 0; i < iterations; i++ {
		user := &TestUser{
			ID:     i,
			Status: "1",
			Sex:    "1",
			Type:   "1",
		}
		_ = Translate(user)
	}

	runtime.GC()
	runtime.ReadMemStats(&m2)

	allocated := m2.TotalAlloc - m1.TotalAlloc
	heapInUse := m2.HeapInuse - m1.HeapInuse

	t.Logf("迭代次数: %d", iterations)
	t.Logf("总分配内存: %.2f KB", float64(allocated)/1024)
	t.Logf("堆内存增长: %.2f KB", float64(heapInUse)/1024)
	t.Logf("平均每次分配: %.2f bytes", float64(allocated)/float64(iterations))
}

// TestLargeBatch 大批量数据测试
func TestLargeBatch(t *testing.T) {
	initTestData()
	sizes := []int{100, 1000, 10000, 50000}

	for _, size := range sizes {
		items := make([]TestUser, size)
		for i := 0; i < size; i++ {
			items[i] = TestUser{
				ID:     i,
				Status: fmt.Sprintf("%d", i%4),
				Sex:    fmt.Sprintf("%d", i%3),
				Type:   fmt.Sprintf("%d", i%3+1),
			}
		}

		start := time.Now()
		err := BatchTranslate(&items, true)
		duration := time.Since(start)

		if err != nil {
			t.Fatalf("批量翻译失败 (size=%d): %v", size, err)
		}

		// 验证结果
		if items[0].StatusName == "" {
			t.Fatalf("翻译失败 (size=%d)", size)
		}

		t.Logf("数据量: %d, 耗时: %v, 速度: %.0f items/s", size, duration, float64(size)/duration.Seconds())
	}
}

// TestNestedDepth 嵌套深度测试
func TestNestedDepth(t *testing.T) {
	initTestData()

	type Level1 struct {
		Status     string `dict:"status" dictField:"StatusName"`
		StatusName string
	}

	type Level2 struct {
		Status     string `dict:"status" dictField:"StatusName"`
		StatusName string
		L1         Level1
	}

	type Level3 struct {
		Status     string `dict:"status" dictField:"StatusName"`
		StatusName string
		L2         Level2
	}

	type Level4 struct {
		Status     string `dict:"status" dictField:"StatusName"`
		StatusName string
		L3         Level3
	}

	obj := &Level4{
		Status: "1",
		L3: Level3{
			Status: "1",
			L2: Level2{
				Status: "1",
				L1: Level1{
					Status: "1",
				},
			},
		},
	}

	start := time.Now()
	err := Translate(obj)
	duration := time.Since(start)

	if err != nil {
		t.Fatalf("嵌套翻译失败: %v", err)
	}

	// 验证所有层级都翻译成功
	if obj.StatusName == "" || obj.L3.StatusName == "" || obj.L3.L2.StatusName == "" || obj.L3.L2.L1.StatusName == "" {
		t.Fatal("嵌套翻译不完整")
	}

	t.Logf("嵌套深度: 4, 耗时: %v", duration)
}

// TestMixedTranslation 混合翻译类型测试
func TestMixedTranslation(t *testing.T) {
	initTestData()

	type Mixed struct {
		// 字典翻译
		Status     string `dict:"status" dictField:"StatusName"`
		StatusName string
		Sex        string `dict:"sex" dictField:"SexName"`
		SexName    string
		// 枚举翻译
		Priority     string `enum:"priority" dictField:"PriorityName"`
		PriorityName string
		// 嵌套结构
		Device TestDevice
	}

	items := make([]Mixed, 1000)
	for i := 0; i < 1000; i++ {
		items[i] = Mixed{
			Status:   fmt.Sprintf("%d", i%4),
			Sex:      fmt.Sprintf("%d", i%3),
			Priority: []string{"high", "medium", "low"}[i%3],
			Device: TestDevice{
				Status: fmt.Sprintf("%d", i%4),
				Type:   fmt.Sprintf("%d", i%3+1),
			},
		}
	}

	start := time.Now()
	err := BatchTranslate(&items, true)
	duration := time.Since(start)

	if err != nil {
		t.Fatalf("混合翻译失败: %v", err)
	}

	// 验证结果
	if items[0].StatusName == "" {
		t.Error("StatusName 为空")
	}
	if items[0].SexName == "" {
		t.Error("SexName 为空")
	}
	if items[0].PriorityName == "" {
		t.Error("PriorityName 为空")
	}
	if items[0].Device.StatusName == "" {
		t.Error("Device.StatusName 为空")
	}
	if items[0].StatusName == "" || items[0].SexName == "" || items[0].PriorityName == "" || items[0].Device.StatusName == "" {
		t.Fatalf("混合翻译不完整: StatusName=%s, SexName=%s, PriorityName=%s, Device.StatusName=%s",
			items[0].StatusName, items[0].SexName, items[0].PriorityName, items[0].Device.StatusName)
	}

	t.Logf("混合翻译测试: 1000 条数据, 耗时: %v, 速度: %.0f items/s", duration, float64(1000)/duration.Seconds())
}
