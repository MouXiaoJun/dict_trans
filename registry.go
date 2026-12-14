package dict

import (
	"reflect"
)

// RegisterDict 注册字典
func RegisterDict(name string, dict map[string]string) {
	defaultManager.RegisterDict(name, dict)
}

// GetDict 获取字典
func GetDict(name string) map[string]string {
	return defaultManager.GetDict(name)
}

// RegisterTranslator 注册自定义翻译器
func RegisterTranslator(tagName string, translator Translator) {
	defaultManager.RegisterTranslator(tagName, translator)
}

// RegisterDict 注册字典（实例方法，并发安全）。
// 所有权按模式区分：Legacy 保持历史引用语义；Isolated 复制传入 map，注册后调用方修改不影响实例。
func (dm *DictManager) RegisterDict(name string, dict map[string]string) {
	stored := dict
	if dm.mode() == modeIsolated {
		stored = copyStringMap(dict)
	}
	dm.updateReg(func(r *registry) { r.dicts[name] = stored })
}

// GetDict 获取字典（实例方法，并发安全）。
// 所有权按模式区分：Legacy 保持历史语义（返回内部 map）；Isolated 返回副本，改动不回写。
func (dm *DictManager) GetDict(name string) map[string]string {
	dict := dm.loadReg().dicts[name]
	if dm.mode() == modeIsolated {
		return copyStringMap(dict)
	}
	return dict
}

// RegisterTranslator 注册自定义翻译器（实例方法，并发安全）。
// 结构体配置缓存里固化了翻译器实例，注册后清空缓存，保证已翻译过的类型也能拿到新翻译器。
func (dm *DictManager) RegisterTranslator(tagName string, translator Translator) {
	dm.updateReg(func(r *registry) { r.translators[tagName] = translator })

	dm.configMutex.Lock()
	dm.configCache = make(map[reflect.Type]*structConfig)
	dm.configMutex.Unlock()
}

// copyStringMap 复制一层 map（nil 返回 nil）。
func copyStringMap(src map[string]string) map[string]string {
	if src == nil {
		return nil
	}
	out := make(map[string]string, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}
