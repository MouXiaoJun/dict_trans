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
	dm.registerBackend(lookupDB, dbBackendOf(translator))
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
	dm.registerBackend(lookupDictTable, dictTableBackend(translator))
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
	dm.registerBackend(lookupDictTableTwo, dictTableBackend(translator))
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
func (dm *DictManager) ClearDBCache() { dm.clearBackend(lookupDB) }

// ClearDictTableCache 使 `dictTable:` 结果缓存失效。作用域同上。
func (dm *DictManager) ClearDictTableCache() { dm.clearBackend(lookupDictTable) }

// ClearDictTableTwoCache 使 `dictTableTwo:` 结果缓存失效。作用域同上。
func (dm *DictManager) ClearDictTableTwoCache() { dm.clearBackend(lookupDictTableTwo) }

// snapshot 返回本次调用固定使用的运行时快照：Isolated 返回当前代，Legacy 返回 nil（动态读取）。
func (dm *DictManager) snapshot() *runtimeState {
	if !dm.ready() || dm.rt.mode != modeIsolated {
		return nil
	}
	st := dm.state.Load()
	if st == nil {
		panic("dict: isolated manager runtime state is nil (invariant violated)")
	}
	return st
}

// currentPolicy 返回本实例当前代的缓存策略（Legacy 返回 nil，表示保持动态读取）。
func (dm *DictManager) currentPolicy() *cachePolicy {
	if !dm.ready() || dm.rt.mode == modeLegacy {
		return nil
	}
	st := dm.state.Load()
	if st == nil {
		panic("dict: isolated manager runtime state is nil (invariant violated)")
	}
	return st.policy
}

// publishStateLocked 构建**完整下一代状态**（配置 + 策略 + 三类后端快照）并一次原子发布。
//
// mutate 在旧代基础上修改；返回后所有条目一次性上线：读者要么看到旧代、要么看到新代，
// 不存在"新配置 + 旧后端缓存"的混合代次。调用方必须持有 stateMu。
// 该函数只做指针替换与对象创建，不执行数据库查询 / 缓存接口 / 用户回调。
func (dm *DictManager) publishStateLocked(cfg *Config, mutate func(*runtimeState)) {
	prev := dm.state.Load()
	next := &runtimeState{epoch: 1}
	if prev != nil {
		next.epoch = prev.epoch + 1
		next.backends = prev.backends
		next.cfg = prev.cfg
		next.policy = prev.policy
	}
	if cfg != nil {
		next.cfg = cfg
		next.policy = policyOf(cfg.Cache)
	}
	if mutate != nil {
		mutate(next)
	}
	dm.state.Store(next)
}

// rebuildCachesLocked 用给定策略为三类后端重建缓存代次（只改缓存，不动后端函数）。
func (dm *DictManager) rebuildCachesLocked(next *runtimeState) {
	for i := 0; i < int(lookupKindCount); i++ {
		b := next.backends[i]
		if b == nil {
			continue
		}
		clone := *b
		clone.cache = newFrozenResultCache(dm.lookups[i].name, &dm.lookups[i].cacheEnabled, next.policy)
		next.backends[i] = &clone
	}
}

// invalidateResultCaches 供 Framework.ClearCache 等外部入口使用：与 SetConfig 串行，
// 不会用旧策略覆盖新代次。
func (dm *DictManager) invalidateResultCaches() {
	if !dm.ready() || dm.rt.mode != modeIsolated {
		return
	}
	dm.stateMu.Lock()
	defer dm.stateMu.Unlock()
	dm.publishStateLocked(nil, dm.rebuildCachesLocked)
}

// registerBackend 在 stateMu 下把后端并入下一代状态并发布（策略取自当前代）。
func (dm *DictManager) registerBackend(kind lookupKind, b *lookupBackend) {
	dm.stateMu.Lock()
	defer dm.stateMu.Unlock()
	if dm.rt.mode == modeLegacy {
		// Legacy：等价包级注册（进程级共享后端，动态策略）
		dm.lookups[kind].register(b, nil)
		return
	}
	dm.publishStateLocked(nil, func(next *runtimeState) {
		clone := *b
		clone.cache = newFrozenResultCache(dm.lookups[kind].name, &dm.lookups[kind].cacheEnabled, next.policy)
		next.backends[kind] = &clone
	})
}

// preloadDictTable 用本次快照的字典表后端做全量加载（Isolated 走 state，Legacy 走 lookupManager）。
func (dm *DictManager) preloadDictTable(ctx context.Context, dictType string) (map[string]string, error) {
	st := dm.snapshot()
	var b *lookupBackend
	if st != nil {
		b = st.backends[lookupDictTable]
	} else {
		b = dm.lookups[lookupDictTable].backend.Load()
	}
	return dm.lookups[lookupDictTable].preloadWith(ctx, b, []string{dictType})
}

// clearBackend 在 stateMu 下轮换单个后端的缓存代次（同样一次 Store）。
func (dm *DictManager) clearBackend(kind lookupKind) {
	dm.stateMu.Lock()
	defer dm.stateMu.Unlock()
	if dm.rt.mode == modeLegacy {
		dm.lookups[kind].clear(nil)
		return
	}
	dm.publishStateLocked(nil, func(next *runtimeState) {
		b := next.backends[kind]
		if b == nil {
			return
		}
		clone := *b
		clone.cache = newFrozenResultCache(dm.lookups[kind].name, &dm.lookups[kind].cacheEnabled, next.policy)
		next.backends[kind] = &clone
	})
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
