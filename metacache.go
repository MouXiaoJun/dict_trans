package dict

import (
	"reflect"
	"strings"
)

// structConfig 结构体配置缓存
type structConfig struct {
	fields    []fieldConfig
	byIndex   []*fieldConfig // 按字段下标预建的索引，长度 = NumField，无配置处为 nil
	steps     []fieldStep    // 翻译时真正要看的字段（嵌套 或 带翻译标签），普通字段不进循环
	noop      bool           // 没有任何可设置字段（如 time.Time），翻译时直接跳过、不记 visited
	mayLookup bool           // 自身有 DB 类翻译器，或有嵌套 struct/ptr/slice 字段（可能藏着）——决定批量前要不要走收集遍历
}

// fieldStep 一个字段在翻译遍历中的预算好的动作：nested 表示要递归进去（struct / *struct / slice），cfg 表示要翻译
type fieldStep struct {
	index  int
	nested nestedKind
	cfg    *fieldConfig
}
type nestedKind uint8

const (
	nestedNone nestedKind = iota
	nestedStruct
	nestedPtr
	nestedSlice
)

// fieldConfig 字段配置（getOrCreateConfig 时一次算好，翻译热路径零解析）
type fieldConfig struct {
	fieldIndex       int
	fieldName        string
	targetField      string
	targetFieldIndex int    // 缓存目标字段索引，避免每次查找
	translatorTag    string // 原始 tag（传给翻译器）
	dictName         string // dict 标签：逗号前的字典名，预先拆好
	translator       Translator
}

// getOrCreateConfig 获取或创建配置缓存（线程安全）
func (dm *DictManager) getOrCreateConfig(rt reflect.Type) *structConfig {
	// 先尝试读锁获取
	dm.configMutex.RLock()
	if config, ok := dm.configCache[rt]; ok {
		dm.configMutex.RUnlock()
		return config
	}
	dm.configMutex.RUnlock()

	// 需要创建配置，使用写锁
	dm.configMutex.Lock()
	defer dm.configMutex.Unlock()

	// 双重检查，防止并发创建
	if config, ok := dm.configCache[rt]; ok {
		return config
	}

	config := &structConfig{
		fields: make([]fieldConfig, 0),
	}

	for i := 0; i < rt.NumField(); i++ {
		fieldType := rt.Field(i)

		// 检查各种翻译标签
		dictTag := fieldType.Tag.Get("dict")
		dictTableTag := fieldType.Tag.Get("dictTable")
		dictTableTwoTag := fieldType.Tag.Get("dictTableTwo")
		enumTag := fieldType.Tag.Get("enum")
		translateTag := fieldType.Tag.Get("translate")
		dbTag := fieldType.Tag.Get("db")
		dictFieldTag := fieldType.Tag.Get("dictField")

		fieldCfg := fieldConfig{
			fieldIndex:       i,
			fieldName:        fieldType.Name,
			targetField:      dictFieldTag,
			targetFieldIndex: -1, // 初始化为 -1，表示未找到
		}

		// 优先级: translate > db > dictTableTwo > dictTable > enum > dict
		if translateTag != "" {
			// 自定义翻译器
			parts := strings.Split(translateTag, ",")
			tagName := parts[0]
			if translator, ok := dm.loadReg().translators[tagName]; ok {
				fieldCfg.translator = translator
				fieldCfg.translatorTag = translateTag
			}
		} else if dbTag != "" {
			// 数据库翻译（类似 Easy Trans 的自动查表）
			// 格式: db:"table=user,key=id,value=name"
			translator := dm.parseDBTag(dbTag)
			if translator != nil {
				fieldCfg.translator = translator
				fieldCfg.translatorTag = dbTag
			}
		} else if dictTableTwoTag != "" {
			// 双表字典翻译（字典类型表+字典数据表）
			translator := dm.createDictTableTwoTranslator(dictTableTwoTag)
			fieldCfg.translator = translator
			fieldCfg.translatorTag = dictTableTwoTag
		} else if dictTableTag != "" {
			// 字典表翻译（从数据库字典表读取，单表）
			translator := dm.createDictTableTranslator(dictTableTag)
			fieldCfg.translator = translator
			fieldCfg.translatorTag = dictTableTag
		} else if enumTag != "" {
			// 枚举翻译
			fieldCfg.translator = dm.enumTranslator()
			fieldCfg.translatorTag = enumTag
		} else if dictTag != "" {
			// 字典翻译（兼容旧版本，内存字典）：逗号前是字典名，这里拆好，热路径不再 Split
			fieldCfg.translatorTag = dictTag
			fieldCfg.dictName = dictTag
			if j := strings.IndexByte(dictTag, ','); j >= 0 {
				fieldCfg.dictName = dictTag[:j]
			}
		}

		if fieldCfg.translator != nil || fieldCfg.translatorTag != "" {
			// 查找并缓存目标字段索引，避免运行时查找
			if fieldCfg.targetField != "" {
				for j := 0; j < rt.NumField(); j++ {
					structField := rt.Field(j)
					if structField.Name == fieldCfg.targetField || strings.EqualFold(structField.Name, fieldCfg.targetField) {
						fieldCfg.targetFieldIndex = j
						break
					}
				}
			}
			config.fields = append(config.fields, fieldCfg)
		}
	}

	// 按字段下标预建索引，避免每次翻译都重建 map
	config.byIndex = make([]*fieldConfig, rt.NumField())
	for i := range config.fields {
		config.byIndex[config.fields[i].fieldIndex] = &config.fields[i]
	}

	// 预算遍历步骤：只有"嵌套结构（struct / *struct / []struct / []*struct）"或"带翻译标签"的导出字段才进热路径
	for i := 0; i < rt.NumField(); i++ {
		sf := rt.Field(i)
		if !sf.IsExported() {
			continue
		}
		st := fieldStep{index: i, cfg: config.byIndex[i]}
		switch ft := sf.Type; ft.Kind() {
		case reflect.Struct:
			st.nested = nestedStruct
		case reflect.Ptr:
			if ft.Elem().Kind() == reflect.Struct {
				st.nested = nestedPtr
			}
		case reflect.Slice:
			if et := ft.Elem(); et.Kind() == reflect.Struct || (et.Kind() == reflect.Ptr && et.Elem().Kind() == reflect.Struct) {
				st.nested = nestedSlice
			}
		}
		if st.nested != nestedNone || st.cfg != nil {
			config.steps = append(config.steps, st)
		}
	}

	// 没有导出字段的结构体（time.Time 等）翻译时什么都做不了，标记为 noop
	config.noop = true
	for i := 0; i < rt.NumField(); i++ {
		if rt.Field(i).IsExported() {
			config.noop = false
			break
		}
	}

	// 可能需要 DB 预取：自身字段挂了 lookupTranslator，或有嵌套 struct / ptr / slice（里面可能有）
	for i := range config.fields {
		if _, ok := config.fields[i].translator.(*lookupTranslator); ok {
			config.mayLookup = true
			break
		}
	}
	if !config.mayLookup {
		for i := 0; i < rt.NumField(); i++ {
			switch rt.Field(i).Type.Kind() {
			case reflect.Struct, reflect.Ptr, reflect.Slice:
				if rt.Field(i).IsExported() {
					config.mayLookup = true
				}
			}
			if config.mayLookup {
				break
			}
		}
	}

	dm.configCache[rt] = config
	return config
}
