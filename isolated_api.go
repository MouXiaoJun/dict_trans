package dict

import (
	"fmt"

	"context"
)

// 本文件是 v1.4.0 P2 的实例级注册与缓存管理入口（契约 rev3 §3 / §5）。
//
// 作用域由"状态的真实所有权"决定：
//   - 字典 / 自定义翻译器 / 脱敏格式 / **解包器**：本来就是实例级，方法只作用于本实例；
//   - 枚举 / DB 后端 / 配置 / 缓存：Legacy 指向进程级单例（因此等价包级操作），
//     Isolated 指向本实例独占的运行时。
//
// godoc 逐条写明上表语义：在 Legacy 实例上，枚举/后端/缓存方法**不是隔离**，只是就近写法。

// ---- 注册 ----

// RegisterEnum 注册枚举。Isolated 复制传入 map；Legacy 写入进程级枚举表（等价包级 RegisterEnum）。
func (dm *DictManager) RegisterEnum(name string, enum map[string]string) error {
	if name == "" {
		return fmt.Errorf("%w: enum name must not be empty", ErrInvalidRegistration)
	}
	if !dm.ready() {
		return errUninitialized()
	}
	stored := enum
	if dm.rt.mode == modeIsolated {
		stored = copyStringMap(enum)
	}
	dm.enumTranslator().Register(name, stored)
	return nil
}

// RegisterDBTranslator 注册 `db:` 标签的后端。
// Legacy：等价包级 RegisterDBTranslator（影响所有 Legacy 实例）；Isolated：仅本实例。
func (dm *DictManager) RegisterDBTranslator(translator DBTranslator) error {
	if isNilInterface(translator) {
		return fmt.Errorf("%w: DBTranslator is nil", ErrInvalidRegistration)
	}
	if !dm.ready() {
		return errUninitialized()
	}
	dm.lookups[lookupDB].register(dbBackendOf(translator))
	return nil
}

// RegisterDictTableTranslator 注册 `dictTable:` 标签的后端。
// Legacy：等价包级 RegisterDictTableTranslator；Isolated：仅本实例。
func (dm *DictManager) RegisterDictTableTranslator(translator DictTableTranslator) error {
	if isNilInterface(translator) {
		return fmt.Errorf("%w: DictTableTranslator is nil", ErrInvalidRegistration)
	}
	if !dm.ready() {
		return errUninitialized()
	}
	dm.lookups[lookupDictTable].register(dictTableBackend(translator))
	return nil
}

// RegisterDictTableTwoTranslator 注册 `dictTableTwo:` 标签的后端。
// Legacy：等价包级 RegisterDictTableTwoTranslator；Isolated：仅本实例。
func (dm *DictManager) RegisterDictTableTwoTranslator(translator DictTableTwoTranslator) error {
	if isNilInterface(translator) {
		return fmt.Errorf("%w: DictTableTwoTranslator is nil", ErrInvalidRegistration)
	}
	if !dm.ready() {
		return errUninitialized()
	}
	dm.lookups[lookupDictTableTwo].register(dictTableBackend(translator))
	return nil
}

// RegisterUnWrapper 注册包装类型解包器。**始终作用于所属 Manager**（解包器本就是实例级状态）：
// 在 Legacy 实例上调用不会影响默认实例，请改用包级 RegisterUnWrapper。
func (dm *DictManager) RegisterUnWrapper(unwrapper UnWrapper) error {
	if isNilInterface(unwrapper) {
		return fmt.Errorf("%w: UnWrapper is nil", ErrInvalidRegistration)
	}
	if !dm.ready() {
		return errUninitialized()
	}
	dm.registerUnwrapper(unwrapper)
	return nil
}

// ---- 缓存开关与失效 ----

// EnableDBCache 启用/禁用 `db:` 结果缓存。
// Legacy：等价包级 EnableDBCache（进程级开关）；Isolated：仅本实例。
func (dm *DictManager) EnableDBCache(enabled bool) { dm.lookups[lookupDB].cacheEnabled.Store(enabled) }

// EnableDictTableCache 启用/禁用 `dictTable:` 结果缓存。作用域同上。
func (dm *DictManager) EnableDictTableCache(enabled bool) {
	dm.lookups[lookupDictTable].cacheEnabled.Store(enabled)
}

// EnableDictTableTwoCache 启用/禁用 `dictTableTwo:` 结果缓存。作用域同上。
func (dm *DictManager) EnableDictTableTwoCache(enabled bool) {
	dm.lookups[lookupDictTableTwo].cacheEnabled.Store(enabled)
}

// ClearDBCache 使 `db:` 结果缓存失效（切换本管理层级的缓存代次）。
// Legacy：等价包级 ClearDBCache（影响所有 Legacy 实例）；Isolated：仅本实例。
func (dm *DictManager) ClearDBCache() { dm.lookups[lookupDB].clear(dm.currentPolicy()) }

// ClearDictTableCache 使 `dictTable:` 结果缓存失效。作用域同上。
func (dm *DictManager) ClearDictTableCache() { dm.lookups[lookupDictTable].clear(dm.currentPolicy()) }

// ClearDictTableTwoCache 使 `dictTableTwo:` 结果缓存失效。作用域同上。
func (dm *DictManager) ClearDictTableTwoCache() {
	dm.lookups[lookupDictTableTwo].clear(dm.currentPolicy())
}

// currentPolicy 返回本实例当前代次应使用的缓存策略：
// Isolated 冻结当前配置快照（此后不再读配置），Legacy 保持动态读取（返回 nil）。
func (dm *DictManager) currentPolicy() *cachePolicy {
	if !dm.ready() || dm.rt.mode == modeLegacy {
		return nil
	}
	return policyOf(dm.config().Cache)
}

// rotateResultCaches 用给定配置快照换代次：三类缓存全部换成冻结策略的新代次。
func (dm *DictManager) rotateResultCaches(cfg *Config) {
	policy := policyOf(cfg.Cache)
	for _, m := range dm.lookups {
		if m != nil {
			m.clear(policy)
		}
	}
}

func errUninitialized() error {
	return fmt.Errorf("%w: manager is not initialized (use NewDictManager or NewIsolatedManager)", ErrInvalidRegistration)
}

// dbBackendOf 把 DBTranslator 适配成统一后端（与包级 RegisterDBTranslator 同一实现）。
func dbBackendOf(translator DBTranslator) *lookupBackend {
	b := &lookupBackend{
		one: func(ctx context.Context, p []string, key string) (string, error) {
			if ct, ok := translator.(DBContextTranslator); ok {
				return ct.QueryContext(ctx, p[0], p[1], p[2], key)
			}
			return translator.Query(p[0], p[1], p[2], key)
		},
	}
	if bt, ok := translator.(DBBatchTranslator); ok {
		b.many = func(ctx context.Context, p []string, keys []string) (map[string]string, error) {
			return bt.QueryBatch(ctx, p[0], p[1], p[2], keys)
		}
	}
	return b
}
