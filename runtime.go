package dict

import (
	"fmt"
	"reflect"
)

// managerMode 运行模式：构造期一次性绑定，运行期不可变、也不提供查询 API。
type managerMode uint8

const (
	// modeLegacy：枚举 / DB 后端 / 结果缓存 / 配置回落到进程级单例（历史行为）
	modeLegacy managerMode = iota
	// modeIsolated：上述状态全部归本实例所有，禁止任何回落
	modeIsolated
)

// managerRuntime 是 DictManager 的"已正确构造"标记（仅模式）。
// 零值 DictManager 的 rt 为 nil —— 这类实例不可用（内部 map 未初始化）。
type managerRuntime struct {
	mode managerMode
}

// runtimeState 是 Isolated 的一代**不可变**运行时状态：配置快照与缓存策略一次发布。
// 所有写路径（SetConfig / 注册后端 / 清缓存）都在 stateMu 下从当前代派生出下一代并原子发布；
// 读路径无锁，只能看到完整的某一代。旧请求持有旧的 backend 快照（内含旧策略），
// 因此绝不写入新代次。
type runtimeState struct {
	epoch    uint64
	cfg      *Config
	policy   *cachePolicy
	backends [lookupKindCount]*lookupBackend // 三类后端 + 各自冻结的缓存代次
}

// ready 判断 Manager 是否已通过构造入口创建（零值返回 false）。
func (dm *DictManager) ready() bool { return dm != nil && dm.rt != nil }

// mode 返回运行模式。未初始化的实例属于**不变量被破坏**，直接 panic，
// 不能隐式解释为 Legacy（那会让缺陷静默通过）。
func (dm *DictManager) mode() managerMode {
	if dm == nil || dm.rt == nil {
		panic("dict: DictManager is not initialized (use NewDictManager or NewIsolatedManager)")
	}
	return dm.rt.mode
}

// config 返回本实例读取配置的来源：
//   - Legacy：全局配置快照（与历史行为一致，之后 SetConfig 仍对它生效）
//   - Isolated：本实例自己的配置（包级 SetConfig 不影响它）
//
// **Isolated 绝不回落全局**：构造时配置必然已初始化，读到 nil 说明不变量被破坏，直接 panic。
// 注意：这里返回内部读取视图，调用方不得修改；对外暴露的 GetConfig 会复制。
func (dm *DictManager) config() *Config {
	if dm != nil && dm.rt != nil && dm.rt.mode == modeIsolated {
		st := dm.state.Load()
		if st == nil || st.cfg == nil {
			panic("dict: isolated manager runtime state is nil (invariant violated)")
		}
		return st.cfg
	}
	return configValue.Load()
}

// isNilInterface 判断接口值是否为 nil 或 typed nil（接口非 nil 但底层是 nil 指针/容器）。
// 仅用于构造、注册与配置校验路径，不进入翻译热路径。
func isNilInterface(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Ptr, reflect.Slice:
		return rv.IsNil()
	default:
		return false
	}
}

// validateConfig 校验配置：构造入口与实例级 SetConfig 共用同一套规则。
// 规则见 docs/api-contract-v1.4.md §2；失败一律包装 ErrInvalidConfig。
func validateConfig(c *Config) error {
	if c == nil {
		return nil
	}
	if c.Cache.TTL < 0 {
		return fmt.Errorf("%w: cache.ttl must be >= 0 (0 means no expiry), got %d", ErrInvalidConfig, c.Cache.TTL)
	}
	if c.Performance.BatchQueryThreshold < 0 {
		return fmt.Errorf("%w: performance.batch_query_threshold must be >= 0, got %d", ErrInvalidConfig, c.Performance.BatchQueryThreshold)
	}
	if c.Performance.ParallelThreshold < 0 {
		return fmt.Errorf("%w: performance.parallel_threshold must be >= 0, got %d", ErrInvalidConfig, c.Performance.ParallelThreshold)
	}
	if c.Performance.MaxConcurrency < 0 {
		return fmt.Errorf("%w: performance.max_concurrency must be >= 0 (0 means GOMAXPROCS), got %d", ErrInvalidConfig, c.Performance.MaxConcurrency)
	}
	// MaxEntries <= 0 表示不限容量，是合法语义，不做校验。
	for i, mw := range c.Extensions.Middlewares {
		if isNilInterface(mw) {
			return fmt.Errorf("%w: extensions.middlewares[%d] is nil", ErrInvalidConfig, i)
		}
	}
	for i, p := range c.Extensions.Plugins {
		if isNilInterface(p) {
			return fmt.Errorf("%w: extensions.plugins[%d] is nil", ErrInvalidConfig, i)
		}
	}
	for k, f := range c.Extensions.TranslatorFactories {
		if k == "" {
			return fmt.Errorf("%w: extensions.translator_factories has empty key", ErrInvalidConfig)
		}
		if isNilInterface(f) {
			return fmt.Errorf("%w: extensions.translator_factories[%q] is nil", ErrInvalidConfig, k)
		}
	}
	// 接口非 nil 但底层为 nil 指针（typed nil）：会在运行期变成空指针调用。
	if c.Cache.CustomCache != nil && isNilInterface(c.Cache.CustomCache) {
		return fmt.Errorf("%w: cache.custom_cache is a typed nil %T", ErrInvalidConfig, c.Cache.CustomCache)
	}
	return nil
}
