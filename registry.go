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

// RegisterDict 注册字典（实例方法，并发安全）
func (dm *DictManager) RegisterDict(name string, dict map[string]string) {
	dm.updateReg(func(r *registry) { r.dicts[name] = dict })
}

// GetDict 获取字典（实例方法，并发安全）
func (dm *DictManager) GetDict(name string) map[string]string {
	return dm.loadReg().dicts[name]
}

// RegisterTranslator 注册自定义翻译器（实例方法，并发安全）。
// 结构体配置缓存里固化了翻译器实例，注册后清空缓存，保证已翻译过的类型也能拿到新翻译器。
func (dm *DictManager) RegisterTranslator(tagName string, translator Translator) {
	dm.updateReg(func(r *registry) { r.translators[tagName] = translator })

	dm.configMutex.Lock()
	dm.configCache = make(map[reflect.Type]*structConfig)
	dm.configMutex.Unlock()
}
