//go:build auditrace

// 会主动触发 race detector 的探针，用构建标签隔离，不进入默认 CI：
//
//	go test -tags auditrace -race -run TestRace ./tests/audit/
//
// 三类结果：
//   - D1 unwrapper 并发注册：**库缺陷**（违反包文档的并发安全承诺）→ v1.3.4 修复，
//     修复后本探针应干净通过，可考虑转正为默认 CI 用例。
//   - D4 StrategyManager 并发注册：**库缺陷**（公开字段无锁）→ 同上。
//   - D2 SetConfig 别名：**不是库缺陷**，而是 API 设计风险——当前契约明确要求
//     "设置后不得就地修改传入对象"。本探针按契约的**反例**方式使用，用来证明
//     "别名风险真实存在"，v1.4.0 的 Isolated 模式应采用快照语义消除它。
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

// D2（API 设计风险，非库缺陷）：SetConfig 之后就地改传入对象，与读方竞争。
func TestRiskD2SetConfigAliasing(t *testing.T) {
	old := dict.GetConfig()
	t.Cleanup(func() { dict.SetConfig(old) })

	cfg := *old
	dict.SetConfig(&cfg) // 契约：此后不得再改 cfg

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 500; i++ {
			cfg.Cache.TTL = i // 违反契约的用法
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 500; i++ {
			_ = dict.GetConfig().Cache.TTL
		}
	}()
	wg.Wait()
}
