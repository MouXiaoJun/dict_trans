// 并发回归测试（v1.3.4 转正）：默认 CI 的 `go test -race ./...` 会执行本文件。
//
// 覆盖两个已确认缺陷的修复：
//   - D1 解包器注册：原实现是普通 slice append，与翻译遍历并发会 DATA RACE；
//     现在注册表写时复制（atomic.Pointer），注册与翻译可同时进行。
//   - D4 StrategyManager：原实现是裸 map，注册与读取并发会 DATA RACE；现在有 RWMutex。
//
// 说明：`SetConfig` 的别名风险（R1）属于 API 设计缺陷而非库缺陷（契约禁止就地修改），
// 其探针保留在 risk_test.go（auditrace 构建标签），不进默认 CI。
package audit

import (
	"fmt"
	"sync"
	"testing"

	dict "github.com/MouXiaoJun/dict_trans"
)

type raceRow struct {
	Status     string `dict:"audit_race_status" dictField:"StatusName"`
	StatusName string
}

// D1：解包器注册是普通 slice append，与翻译遍历并发会 race。
func TestRaceD1UnwrapperRegistration(t *testing.T) {
	dict.RegisterDict("audit_race_status", map[string]string{"1": "启用"})
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			dict.RegisterUnWrapper(dict.UnWrapperFunc(func(any) (any, error) {
				return nil, fmt.Errorf("not a wrapper")
			}))
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			_ = dict.Translate(&raceRow{Status: "1"})
		}
	}()
	wg.Wait()
}

// D4：Framework.Strategies 是公开字段，无锁 map。
func TestRaceD4StrategyManagerRegistration(t *testing.T) {
	f := dict.NewFramework(nil)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			f.Strategies.RegisterStrategy(&dict.DefaultTranslateStrategy{})
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			_ = f.Strategies.GetStrategy("default")
		}
	}()
	wg.Wait()
}
