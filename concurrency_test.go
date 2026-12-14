package dict

import (
	"fmt"
	"sync"
	"testing"
	"time"
)

// ==================== 并发压力测试 ====================

// TestConcurrentTranslate 并发翻译压力测试
func TestConcurrentTranslate(t *testing.T) {
	initTestData()
	const goroutineCount = 100
	const iterationsPerGoroutine = 1000

	var wg sync.WaitGroup
	errors := make(chan error, goroutineCount)

	start := time.Now()

	for i := 0; i < goroutineCount; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < iterationsPerGoroutine; j++ {
				user := &TestUser{
					ID:     id*iterationsPerGoroutine + j,
					Status: fmt.Sprintf("%d", j%4),
					Sex:    fmt.Sprintf("%d", j%3),
					Type:   fmt.Sprintf("%d", j%3+1),
				}
				if err := Translate(user); err != nil {
					errors <- fmt.Errorf("goroutine %d, iteration %d: %v", id, j, err)
					return
				}
				// 验证翻译结果
				if user.StatusName == "" {
					errors <- fmt.Errorf("goroutine %d, iteration %d: StatusName is empty", id, j)
					return
				}
			}
		}(i)
	}

	// 等待所有 goroutine 完成
	go func() {
		wg.Wait()
		close(errors)
	}()

	// 收集错误
	var errorCount int
	for err := range errors {
		t.Error(err)
		errorCount++
		if errorCount > 10 {
			t.Log("Too many errors, stopping error collection")
			break
		}
	}

	duration := time.Since(start)
	totalOps := goroutineCount * iterationsPerGoroutine
	t.Logf("并发测试完成: %d 个 goroutine, 每个 %d 次迭代", goroutineCount, iterationsPerGoroutine)
	t.Logf("总操作数: %d", totalOps)
	t.Logf("耗时: %v", duration)
	t.Logf("QPS: %.0f", float64(totalOps)/duration.Seconds())
	t.Logf("平均延迟: %v", duration/time.Duration(totalOps))

	if errorCount > 0 {
		t.Fatalf("发现 %d 个错误", errorCount)
	}
}

// TestConcurrentBatchTranslate 并发批量翻译压力测试
func TestConcurrentBatchTranslate(t *testing.T) {
	initTestData()
	const goroutineCount = 50
	const itemsPerBatch = 100

	var wg sync.WaitGroup
	errors := make(chan error, goroutineCount)

	start := time.Now()

	for i := 0; i < goroutineCount; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			items := make([]TestUser, itemsPerBatch)
			for j := 0; j < itemsPerBatch; j++ {
				items[j] = TestUser{
					ID:     id*itemsPerBatch + j,
					Status: fmt.Sprintf("%d", j%4),
					Sex:    fmt.Sprintf("%d", j%3),
					Type:   fmt.Sprintf("%d", j%3+1),
				}
			}
			if err := BatchTranslate(&items, true); err != nil {
				errors <- fmt.Errorf("goroutine %d: %v", id, err)
				return
			}
			// 验证结果
			if items[0].StatusName == "" {
				errors <- fmt.Errorf("goroutine %d: translation failed", id)
				return
			}
		}(i)
	}

	go func() {
		wg.Wait()
		close(errors)
	}()

	var errorCount int
	for err := range errors {
		t.Error(err)
		errorCount++
		if errorCount > 10 {
			break
		}
	}

	duration := time.Since(start)
	totalItems := goroutineCount * itemsPerBatch
	t.Logf("并发批量测试完成: %d 个 goroutine, 每个 %d 条数据", goroutineCount, itemsPerBatch)
	t.Logf("总数据量: %d", totalItems)
	t.Logf("耗时: %v", duration)
	t.Logf("处理速度: %.0f items/s", float64(totalItems)/duration.Seconds())

	if errorCount > 0 {
		t.Fatalf("发现 %d 个错误", errorCount)
	}
}

// TestConcurrentConfigCache 并发配置缓存压力测试
func TestConcurrentConfigCache(t *testing.T) {
	initTestData()
	const goroutineCount = 200
	const iterationsPerGoroutine = 500

	var wg sync.WaitGroup
	errors := make(chan error, goroutineCount)

	// 创建多种不同的结构体类型，测试配置缓存
	type Type1 struct {
		Status     string `dict:"status" dictField:"StatusName"`
		StatusName string
	}
	type Type2 struct {
		Sex     string `dict:"sex" dictField:"SexName"`
		SexName string
	}
	type Type3 struct {
		Type     string `dict:"type" dictField:"TypeName"`
		TypeName string
	}

	start := time.Now()

	for i := 0; i < goroutineCount; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < iterationsPerGoroutine; j++ {
				var err error
				switch j % 3 {
				case 0:
					obj := &Type1{Status: "1"}
					err = Translate(obj)
				case 1:
					obj := &Type2{Sex: "1"}
					err = Translate(obj)
				case 2:
					obj := &Type3{Type: "1"}
					err = Translate(obj)
				}
				if err != nil {
					errors <- fmt.Errorf("goroutine %d, iteration %d: %v", id, j, err)
					return
				}
			}
		}(i)
	}

	go func() {
		wg.Wait()
		close(errors)
	}()

	var errorCount int
	for err := range errors {
		t.Error(err)
		errorCount++
		if errorCount > 10 {
			break
		}
	}

	duration := time.Since(start)
	totalOps := goroutineCount * iterationsPerGoroutine
	t.Logf("配置缓存并发测试完成: %d 个 goroutine, 每个 %d 次迭代", goroutineCount, iterationsPerGoroutine)
	t.Logf("总操作数: %d", totalOps)
	t.Logf("耗时: %v", duration)
	t.Logf("QPS: %.0f", float64(totalOps)/duration.Seconds())

	if errorCount > 0 {
		t.Fatalf("发现 %d 个错误", errorCount)
	}
}
