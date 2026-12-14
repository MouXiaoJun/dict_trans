package dict

import (
	"context"
)

// ---------------------------------------------------------------------------
// 可选接口（Go 惯用的"实现了就用"升级方式，不破坏已有接口）
// ---------------------------------------------------------------------------

// ContextTranslator 翻译器可选接口：需要超时 / 取消 / trace 时实现它，
// TranslateWith(v, WithContext(ctx)) 会优先调用 TranslateContext。
type ContextTranslator interface {
	TranslateContext(ctx context.Context, value any, fieldName string, tagValue string) (string, error)
}

// DBContextTranslator DBTranslator 的 ctx 版可选接口
type DBContextTranslator interface {
	QueryContext(ctx context.Context, table, keyField, valueField string, key any) (string, error)
}

// DBBatchTranslator DBTranslator 的批量可选接口：一次查多个 key，返回 key -> value（缺失的 key 不出现在 map 里）
type DBBatchTranslator interface {
	QueryBatch(ctx context.Context, table, keyField, valueField string, keys []string) (map[string]string, error)
}

// DictTableContextTranslator DictTableTranslator / DictTableTwoTranslator 的 ctx 版可选接口
type DictTableContextTranslator interface {
	QueryDictContext(ctx context.Context, dictType, dictKey string) (string, error)
}

// DictTableBatchTranslator DictTableTranslator / DictTableTwoTranslator 的批量可选接口
type DictTableBatchTranslator interface {
	QueryDictBatch(ctx context.Context, dictType string, dictKeys []string) (map[string]string, error)
}

// DictTableLoader DictTableTranslator 的预加载可选接口：一次取出某个字典类型的全部 key -> value，
// Framework.Init 按 Config.Performance.PreloadDicts 调用它预热缓存。
type DictTableLoader interface {
	LoadDict(ctx context.Context, dictType string) (map[string]string, error)
}

// ---------------------------------------------------------------------------
// 三个包级管理器 + 对应的注册 / 开关 / 清空函数
// ---------------------------------------------------------------------------

var (
	defaultDBTranslatorManager = newLookupManager("db", nil)
	defaultDictTableManager    = newLookupManager("dictTable", nil)
	defaultDictTableTwoManager = newLookupManager("dictTableTwo", nil)
)

// RegisterDBTranslator 注册数据库翻译器（可选实现 DBContextTranslator / DBBatchTranslator）
func RegisterDBTranslator(translator DBTranslator) {
	defaultDBTranslatorManager.register(dbBackendOf(translator), nil)
}

// EnableDBCache 启用 / 禁用数据库翻译结果缓存
func EnableDBCache(enabled bool) { defaultDBTranslatorManager.cacheEnabled.Store(enabled) }

// ClearDBCache 使本类结果缓存失效，不清空共享 CustomCache；外部旧条目按其 TTL 回收。
func ClearDBCache() { defaultDBTranslatorManager.clear(nil) }
func createDBTranslator(table, keyField, valueField string) Translator {
	return newLookupTranslator(defaultDBTranslatorManager, table, keyField, valueField)
}

// 实例绑定的构造：翻译器记录所属实例与后端类别，执行时从"本次调用的那一代快照"取后端。
// Legacy 实例的 snapshot 为 nil，因此仍动态读取后端（历史语义）。
func (dm *DictManager) createDBTranslator(table, keyField, valueField string) Translator {
	return newOwnedLookupTranslator(dm, lookupDB, table, keyField, valueField)
}

// enumTranslator 返回本实例的枚举解析器（构造期已显式绑定：Legacy → 全局单例，Isolated → 本实例）。
// 为 nil 说明不变量被破坏（零值实例），直接 panic，不回落全局。
func (dm *DictManager) enumTranslator() *EnumTranslator {
	if dm == nil || dm.enums == nil {
		panic("dict: manager enum translator is nil (manager not initialized)")
	}
	return dm.enums
}
func dictTableBackend(translator interface {
	QueryDict(dictType, dictKey string) (string, error)
}) *lookupBackend {
	b := &lookupBackend{
		one: func(ctx context.Context, p []string, key string) (string, error) {
			if ct, ok := translator.(DictTableContextTranslator); ok {
				return ct.QueryDictContext(ctx, p[0], key)
			}
			return translator.QueryDict(p[0], key)
		},
	}
	if bt, ok := translator.(DictTableBatchTranslator); ok {
		b.many = func(ctx context.Context, p []string, keys []string) (map[string]string, error) {
			return bt.QueryDictBatch(ctx, p[0], keys)
		}
	}
	if ld, ok := translator.(DictTableLoader); ok {
		b.load = func(ctx context.Context, p []string) (map[string]string, error) { return ld.LoadDict(ctx, p[0]) }
	}
	return b
}

// RegisterDictTableTranslator 注册字典表翻译器（可选实现 DictTableContextTranslator / DictTableBatchTranslator / DictTableLoader）
func RegisterDictTableTranslator(translator DictTableTranslator) {
	defaultDictTableManager.register(dictTableBackend(translator), nil)
}

// EnableDictTableCache 启用 / 禁用字典表翻译结果缓存
func EnableDictTableCache(enabled bool) { defaultDictTableManager.cacheEnabled.Store(enabled) }

// ClearDictTableCache 使本类结果缓存失效，不清空共享 CustomCache；外部旧条目按其 TTL 回收。
func ClearDictTableCache() { defaultDictTableManager.clear(nil) }
func createDictTableTranslator(dictType string) Translator {
	return newLookupTranslator(defaultDictTableManager, dictType)
}

// RegisterDictTableTwoTranslator 注册双表字典翻译器（可选实现 DictTableContextTranslator / DictTableBatchTranslator / DictTableLoader）
func RegisterDictTableTwoTranslator(translator DictTableTwoTranslator) {
	defaultDictTableTwoManager.register(dictTableBackend(translator), nil)
}

// EnableDictTableTwoCache 启用 / 禁用双表字典翻译结果缓存
func EnableDictTableTwoCache(enabled bool) { defaultDictTableTwoManager.cacheEnabled.Store(enabled) }

// ClearDictTableTwoCache 使本类结果缓存失效，不清空共享 CustomCache；外部旧条目按其 TTL 回收。
func ClearDictTableTwoCache() { defaultDictTableTwoManager.clear(nil) }
func createDictTableTwoTranslator(dictTypeCode string) Translator {
	return newLookupTranslator(defaultDictTableTwoManager, dictTypeCode)
}

func (dm *DictManager) createDictTableTranslator(dictType string) Translator {
	return newOwnedLookupTranslator(dm, lookupDictTable, dictType)
}

func (dm *DictManager) createDictTableTwoTranslator(dictTypeCode string) Translator {
	return newOwnedLookupTranslator(dm, lookupDictTableTwo, dictTypeCode)
}
