//go:build auditrace

// 已知 API 设计风险的探针，按"契约反例"使用，**不进默认 CI**：
//
//	go test -tags auditrace -race -run TestRisk ./tests/audit/
//
// R1：`SetConfig` 长期持有调用方对象。现有契约明确要求"设置后不得就地修改传入对象"，
// 因此下面这种用法违反契约才会触发 race——它证明的是"别名风险真实存在"，
// 而不是"库违反了并发安全承诺"。v1.4.0 的 Isolated 模式用结构化快照消除该风险，
// 旧的包级 `SetConfig` 契约保持不变（见 docs/architecture-assessment-v1.4.md §3.2 / §4.2）。
package audit

import (
	"sync"
	"testing"

	dict "github.com/MouXiaoJun/dict_trans"
)

func TestRiskR1SetConfigAliasing(t *testing.T) {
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
