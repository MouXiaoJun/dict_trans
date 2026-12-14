package dict

import (
	"context"
	"fmt"
	"sync/atomic"
)

// ---------------------------------------------------------------------------
// lookupManager：一类 DB 后端（db / dictTable / dictTableTwo）= 已注册后端 + 结果缓存
// parts 是查找分组（dictTable：[dictType]；db：[table, keyField, valueField]），key 是字典键
// ---------------------------------------------------------------------------

// lookupKind 三类 DB 后端的下标（DictManager.lookups 用）。
type lookupKind uint8

const (
	lookupDB lookupKind = iota
	lookupDictTable
	lookupDictTableTwo
	lookupKindCount
)

type lookupManager struct {
	name         string
	backend      atomic.Pointer[lookupBackend] // 用户注册的后端，写时整体替换
	cacheEnabled atomic.Bool
	// cfg 提供"本管理器所属实例"的配置视图（Legacy 动态读取）。
	cfg func() *Config
}

// lookupBackend 把三类后端接口统一成 one / many / load 三个能力；many / load 为 nil 表示不支持
type lookupBackend struct {
	cache *resultCache // 与后端一起发布；旧请求只能写入旧代缓存
	one   func(ctx context.Context, parts []string, key string) (string, error)
	many  func(ctx context.Context, parts []string, keys []string) (map[string]string, error)
	load  func(ctx context.Context, parts []string) (map[string]string, error)
}

func newLookupManager(name string, cfg func() *Config) *lookupManager {
	if cfg == nil {
		cfg = func() *Config { return configValue.Load() }
	}
	m := &lookupManager{name: name, cfg: cfg}
	m.cacheEnabled.Store(true)
	return m
}

// register 发布后端快照：policy 非 nil 时冻结该策略（Isolated），nil 表示动态读取（Legacy）。
// 策略必须由调用方从**当前代状态**取得，避免"重新注册后端又用回旧策略"。
func (m *lookupManager) register(b *lookupBackend, policy *cachePolicy) {
	b.cache = m.newCache(policy)
	m.backend.Store(b)
}

// clear 只切换本类命名空间，不调用共享 CustomCache.Clear。
func (m *lookupManager) clear(policy *cachePolicy) {
	for {
		old := m.backend.Load()
		if old == nil {
			return
		}
		next := *old
		next.cache = m.newCache(policy)
		if m.backend.CompareAndSwap(old, &next) {
			return
		}
	}
}

// newCache 按代次创建缓存：policy 非 nil 时冻结该策略（Isolated），否则走动态配置（Legacy）。
func (m *lookupManager) newCache(policy *cachePolicy) *resultCache {
	if policy != nil {
		return newFrozenResultCache(m.name, &m.cacheEnabled, policy)
	}
	return newResultCache(m.name, &m.cacheEnabled, m.cfg)
}

// lookupResultKey 按后端快照隔离本次调用的批查结果；空字符串也代表已查过。
type lookupResultKey struct {
	backend *lookupBackend
	group   string
	key     string
}

func (m *lookupManager) lookup(ctx context.Context, group string, parts []string, key string, results map[lookupResultKey]string) (string, error) {
	return m.lookupWith(ctx, m.backend.Load(), group, parts, key, results)
}

// lookupWith 用指定后端快照查询（Isolated 传入本次调用所选代次的后端）。
func (m *lookupManager) lookupWith(ctx context.Context, b *lookupBackend, group string, parts []string, key string, results map[lookupResultKey]string) (string, error) {
	if b == nil {
		return "", fmt.Errorf("%s translator not registered", m.name)
	}
	if value, ok := results[lookupResultKey{b, group, key}]; ok {
		return value, nil
	}
	cacheKey := cacheGroup([]string{group, key})
	if v, ok := b.cache.get(cacheKey); ok {
		return v, nil
	}
	v, err := b.one(ctx, parts, key)
	if err != nil {
		return "", err
	}
	b.cache.set(cacheKey, v)
	return v, nil
}

// lookupDirect 走一次真实后端查询，完全不读也不写结果缓存（TranslateWithOptions(SkipCache)）。
// results 只用于同一次调用内的去重，不跨调用保留。
func (m *lookupManager) lookupDirect(ctx context.Context, parts []string, key string, results map[lookupResultKey]string) (string, error) {
	return m.lookupDirectWith(ctx, m.backend.Load(), parts, key, results)
}

func (m *lookupManager) lookupDirectWith(ctx context.Context, b *lookupBackend, parts []string, key string, results map[lookupResultKey]string) (string, error) {
	if b == nil {
		return "", fmt.Errorf("%s translator not registered", m.name)
	}
	group := cacheGroup(parts)
	rk := lookupResultKey{b, group, key}
	if v, ok := results[rk]; ok {
		return v, nil
	}
	v, err := b.one(ctx, parts, key)
	if err != nil {
		return "", err
	}
	if results != nil {
		results[rk] = v
	}
	return v, nil
}

// prefetch 批量预热：只查未命中缓存的 key；后端不支持批量则什么都不做（后续按单 key 走）。
// skipCache=true 时只填本次调用的 results，不读也不写结果缓存。
func (m *lookupManager) prefetch(ctx context.Context, group string, parts []string, keys []string, results map[lookupResultKey]string, skipCache bool) error {
	return m.prefetchWith(ctx, m.backend.Load(), group, parts, keys, results, skipCache)
}

func (m *lookupManager) prefetchWith(ctx context.Context, b *lookupBackend, group string, parts []string, keys []string, results map[lookupResultKey]string, skipCache bool) error {
	if b == nil || b.many == nil {
		return nil
	}
	opt := NewBatchQueryOptimizer()
	seen := make(map[string]struct{}, len(keys))
	for _, k := range keys {
		if _, dup := seen[k]; dup {
			continue
		}
		seen[k] = struct{}{}
		resultKey := lookupResultKey{b, group, k}
		if _, ok := results[resultKey]; ok {
			continue
		}
		cacheKey := cacheGroup([]string{group, k})
		if !skipCache {
			if v, ok := b.cache.get(cacheKey); ok {
				results[resultKey] = v
				continue
			}
		}
		opt.AddQuery(group, k, func(v string, err error) {
			if err == nil {
				results[resultKey] = v
				if !skipCache {
					b.cache.set(cacheKey, v)
				}
			}
		})
	}
	var batchErr error
	opt.ExecuteBatch(group, func(ks []string) (map[string]string, error) {
		res, err := b.many(ctx, parts, ks)
		batchErr = err
		return res, err
	})
	return batchErr
}

// preload 预加载整个分组
func (m *lookupManager) preload(ctx context.Context, parts []string) (map[string]string, error) {
	return m.preloadWith(ctx, m.backend.Load(), parts)
}

func (m *lookupManager) preloadWith(ctx context.Context, b *lookupBackend, parts []string) (map[string]string, error) {
	if b == nil {
		// 与单点查询保持同一措辞：后端未注册
		return nil, fmt.Errorf("%s translator not registered", m.name)
	}
	if b.load == nil {
		return nil, fmt.Errorf("%s translator does not support preload (implement DictTableLoader)", m.name)
	}
	group := cacheGroup(parts)
	data, err := b.load(ctx, parts)
	if err != nil {
		return nil, err
	}
	for k, v := range data {
		b.cache.set(cacheGroup([]string{group, k}), v)
	}
	return data, nil
}

// ---------------------------------------------------------------------------
// lookupTranslator：挂在字段上的翻译器（一个 struct tag 对应一个），实现 Translator + ContextTranslator
// ---------------------------------------------------------------------------

type lookupTranslator struct {
	mgr   *lookupManager
	kind  lookupKind   // 属于哪类后端（Isolated 时用于从快照取后端）
	owner *DictManager // nil 表示 Legacy（动态读 lookupManager 的当前后端）
	parts []string     // dictTable：[dictType]；db：[table, keyField, valueField]
	group string       // cacheGroup(parts)，预先算好
}

func newLookupTranslator(mgr *lookupManager, parts ...string) *lookupTranslator {
	return &lookupTranslator{mgr: mgr, parts: parts, group: cacheGroup(parts)}
}

// newOwnedLookupTranslator 绑定所属实例：Isolated 的执行路径从该实例的快照取后端。
func newOwnedLookupTranslator(owner *DictManager, kind lookupKind, parts ...string) *lookupTranslator {
	return &lookupTranslator{
		mgr:   owner.lookups[kind],
		kind:  kind,
		owner: owner,
		parts: parts,
		group: cacheGroup(parts),
	}
}

// backend 解析本次要用的后端：Isolated 用快照（st 非 nil 时），Legacy 用 lookupManager 当前值。
func (t *lookupTranslator) backend(st *runtimeState) *lookupBackend {
	if st != nil {
		return st.backends[t.kind]
	}
	return t.mgr.backend.Load()
}
func (t *lookupTranslator) Translate(value any, fieldName string, tagValue string) (string, error) {
	return t.TranslateContext(context.Background(), value, fieldName, tagValue)
}
func (t *lookupTranslator) TranslateContext(ctx context.Context, value any, _ string, _ string) (string, error) {
	return t.mgr.lookupWith(ctx, t.backend(nil), t.group, t.parts, fmt.Sprintf("%v", value), nil)
}
