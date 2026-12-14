package dict

import (
	"context"
	"fmt"
	"reflect"
	"strconv"
	"strings"
)

// Translate 翻译结构体
func Translate(v any) error {
	return defaultManager.Translate(v)
}

// Translate 翻译结构体（实例方法）
func (dm *DictManager) Translate(v any) error {
	return dm.TranslateWith(v)
}

// TranslateWith 带选项翻译：v 是 *Struct 或 *[]Struct / *[]*Struct（包装类型会先解包）
func TranslateWith(v any, opts ...Option) error {
	return defaultManager.TranslateWith(v, opts...)
}

// TranslateWith 带选项翻译（实例方法）
func (dm *DictManager) TranslateWith(v any, opts ...Option) error {
	var o translateOpts
	if len(opts) > 0 {
		o = buildOpts(opts) // 只有真传了选项才有一次堆分配，Translate(v) 零开销
	}

	o.snap = dm.snapshot() // 整次调用固定一代（Isolated）；Legacy 为 nil

	// 尝试解包包装类型
	if unwrapped, ok := dm.tryUnwrap(v); ok {
		v = unwrapped
	}

	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Ptr {
		return ErrNotPointer
	}
	rv = rv.Elem()

	if rv.Kind() == reflect.Slice {
		return dm.translateSliceOpts(rv, &o)
	}
	if rv.Kind() != reflect.Struct {
		return ErrNotStruct
	}
	return dm.translateStructV(rv, &walk{ctx: o.ctx, skipCache: o.skipCache, state: o.snap}, false)
}

// translateSliceOpts 顶层切片：预取 → 并行 / 顺序
func (dm *DictManager) translateSliceOpts(sliceValue reflect.Value, o *translateOpts) error {
	if err := dm.prefetchSlice(sliceValue, o); err != nil {
		return err
	}
	if o.parallel && sliceValue.Len() >= 10 {
		return dm.batchTranslateParallel(sliceValue, o.ctx, o.prefetched, o.workers, o.skipCache, o.snap)
	}
	return dm.translateSlice(sliceValue, o.ctx, o.prefetched, o.skipCache, o.snap)
}

// translateSlice 翻译顶层切片：整个切片共享一份 visited。
// 顶层元素本身不记 visited（平铺 []*Row 零开销），只记从元素内部经指针到达的目标，
// 所以父子链 / 树形数据里被多个元素共享的子图只走一次，总体 O(n) 而不是 O(n²)。
func (dm *DictManager) translateSlice(sliceValue reflect.Value, ctx context.Context, prefetched map[lookupResultKey]string, skipCache bool, snap *runtimeState) error {
	w := &walk{ctx: ctx, prefetched: prefetched, skipCache: skipCache, state: snap}
	for i := 0; i < sliceValue.Len(); i++ {
		elem, ok := sliceElemStruct(sliceValue.Index(i))
		if !ok {
			continue
		}
		if err := dm.translateStructV(elem, w, false); err != nil {
			return err
		}
	}
	return nil
}

// sliceElemStruct 取切片元素指向的结构体（解一层指针，nil 跳过）
func sliceElemStruct(elem reflect.Value) (reflect.Value, bool) {
	if elem.Kind() == reflect.Ptr {
		if elem.IsNil() {
			return elem, false
		}
		elem = elem.Elem()
	}
	return elem, elem.Kind() == reflect.Struct
}

// translateStructV 翻译结构体。viaPtr=true 表示 rv 是经指针到达的目标，需要记 visited 防环；
// 值类型嵌套不可能成环，不记。
func (dm *DictManager) translateStructV(rv reflect.Value, seen *walk, viaPtr bool) error {
	rt := rv.Type()

	// 获取或创建配置缓存（含按字段下标预建的索引）
	config := dm.getOrCreateConfig(rt)
	if config.noop {
		return nil
	}
	if viaPtr && !seen.mark(rv) {
		return nil
	}
	if seen.ctx != nil {
		if err := seen.ctx.Err(); err != nil {
			return err
		}
	}

	// 只走预算好的字段：嵌套的递归进去，带标签的翻译；普通字段根本不碰
	for i := range config.steps {
		st := &config.steps[i]
		field := rv.Field(st.index)

		// 先处理嵌套，再处理当前字段的翻译
		switch st.nested {
		case nestedStruct:
			if err := dm.translateStructV(field, seen, false); err != nil {
				return err
			}
		case nestedPtr:
			// 指针目标可能成环，viaPtr=true 记 visited
			if !field.IsNil() {
				if err := dm.translateStructV(field.Elem(), seen, true); err != nil {
					return err
				}
			}
		case nestedSlice:
			if err := dm.translateSliceV(field, seen); err != nil {
				return err
			}
		}

		// 处理翻译标签（dict, enum, translator等）
		if fieldCfg := st.cfg; fieldCfg != nil {
			if fieldCfg.translator != nil {
				if err := dm.translateFieldWithTranslator(field, fieldCfg, rv, seen); err != nil {
					return err
				}
			} else if fieldCfg.dictName != "" && seen.collect == nil {
				// 兼容旧的 dict 标签（内存字典，收集模式下无事可做）
				if err := dm.translateField(field, fieldCfg, rv); err != nil {
					return err
				}
			}
		}
	}

	return nil
}

// translateSliceV 翻译嵌套切片（共享父结构体的 visited，因为元素可能指回父节点）
func (dm *DictManager) translateSliceV(sliceValue reflect.Value, seen *walk) error {
	for i := 0; i < sliceValue.Len(); i++ {
		raw := sliceValue.Index(i)
		elem, ok := sliceElemStruct(raw)
		if !ok {
			continue
		}
		// 指针元素才可能成环，viaPtr 交给 translateStructV 记 visited
		if err := dm.translateStructV(elem, seen, raw.Kind() == reflect.Ptr); err != nil {
			return err
		}
	}
	return nil
}

// translateField 翻译字段（内存字典，dict 标签）。
// 源字段支持 string 与整数（int/uint 全尺寸）：整数按十进制字符串查表，
// 与 enum / translate / db 等标签的行为保持一致。
func (dm *DictManager) translateField(field reflect.Value, fieldCfg *fieldConfig, structValue reflect.Value) error {
	// 获取字典（原子读注册表快照，无锁；字典名已在配置缓存里拆好）
	dict := dm.loadReg().dicts[fieldCfg.dictName]
	if dict == nil {
		return nil // 字典不存在，跳过
	}

	// 获取目标字段名
	if fieldCfg.targetField == "" {
		return nil
	}

	// 取源值（整数按十进制字符串，和 DB 类翻译器的键格式一致）
	var sourceValue string
	switch field.Kind() {
	case reflect.String:
		sourceValue = field.String()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		sourceValue = strconv.FormatInt(field.Int(), 10)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		sourceValue = strconv.FormatUint(field.Uint(), 10)
	default:
		return nil // 其他类型不支持，跳过
	}
	if sourceValue == "" {
		return nil
	}

	// 获取翻译后的值
	translatedValue := dict[sourceValue]
	if translatedValue == "" {
		return nil
	}

	// 优先使用缓存的字段索引（O(1)）
	if fieldCfg.targetFieldIndex >= 0 {
		targetField := structValue.Field(fieldCfg.targetFieldIndex)
		if targetField.CanSet() && targetField.Kind() == reflect.String {
			targetField.SetString(translatedValue)
			return nil
		}
	}

	// 回退到遍历查找
	structType := structValue.Type()
	for i := 0; i < structType.NumField(); i++ {
		structField := structType.Field(i)
		// 支持字段名匹配（大小写不敏感）
		if structField.Name == fieldCfg.targetField || strings.EqualFold(structField.Name, fieldCfg.targetField) {
			targetField := structValue.Field(i)
			if targetField.CanSet() && targetField.Kind() == reflect.String {
				targetField.SetString(translatedValue)
				break
			}
		}
	}

	return nil
}

// translateFieldWithTranslator 使用翻译器翻译字段
func (dm *DictManager) translateFieldWithTranslator(field reflect.Value, fieldCfg *fieldConfig, structValue reflect.Value, w *walk) error {
	// 获取源字段值
	var sourceValue any
	switch field.Kind() {
	case reflect.String:
		sourceValue = field.String()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		sourceValue = field.Int()
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		sourceValue = field.Uint()
	default:
		sourceValue = field.Interface()
	}

	// 收集模式：只记下 DB 类翻译器要查的 key，不翻译
	if w.collect != nil {
		if lt, ok := fieldCfg.translator.(*lookupTranslator); ok {
			w.collect[lt] = append(w.collect[lt], fmt.Sprintf("%v", sourceValue))
		}
		return nil
	}

	// 调用翻译器：带 ctx 且翻译器支持时走 ContextTranslator
	var translatedValue string
	var err error
	ctx := w.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	if lt, ok := fieldCfg.translator.(*lookupTranslator); ok && lt.owner != nil {
		// Isolated：整次调用固定使用同一代后端
		if w.skipCache {
			translatedValue, err = lt.mgr.lookupDirectWith(ctx, lt.backend(w.state), lt.parts, fmt.Sprintf("%v", sourceValue), w.prefetched)
		} else {
			translatedValue, err = lt.mgr.lookupWith(ctx, lt.backend(w.state), lt.group, lt.parts, fmt.Sprintf("%v", sourceValue), w.prefetched)
		}
	} else if lt, ok := fieldCfg.translator.(*lookupTranslator); ok && w.skipCache {
		translatedValue, err = lt.mgr.lookupDirect(ctx, lt.parts, fmt.Sprintf("%v", sourceValue), w.prefetched)
	} else if lt, ok := fieldCfg.translator.(*lookupTranslator); ok && w.prefetched != nil {
		translatedValue, err = lt.mgr.lookup(ctx, lt.group, lt.parts, fmt.Sprintf("%v", sourceValue), w.prefetched)
	} else if ct, ok := fieldCfg.translator.(ContextTranslator); ok && w.ctx != nil {
		translatedValue, err = ct.TranslateContext(w.ctx, sourceValue, fieldCfg.fieldName, fieldCfg.translatorTag)
	} else {
		translatedValue, err = fieldCfg.translator.Translate(sourceValue, fieldCfg.fieldName, fieldCfg.translatorTag)
	}
	if err != nil {
		return err
	}

	if translatedValue == "" {
		return nil
	}

	// 设置目标字段
	if fieldCfg.targetField == "" {
		return nil
	}

	// 优先使用缓存的字段索引（O(1)），否则回退到遍历查找（O(n)）
	if fieldCfg.targetFieldIndex >= 0 {
		targetField := structValue.Field(fieldCfg.targetFieldIndex)
		if targetField.CanSet() && targetField.Kind() == reflect.String {
			targetField.SetString(translatedValue)
			return nil
		}
	}

	// 回退到遍历查找（兼容旧代码或字段索引未找到的情况）
	structType := structValue.Type()
	for i := 0; i < structType.NumField(); i++ {
		structField := structType.Field(i)
		if structField.Name == fieldCfg.targetField || strings.EqualFold(structField.Name, fieldCfg.targetField) {
			targetField := structValue.Field(i)
			if targetField.CanSet() && targetField.Kind() == reflect.String {
				targetField.SetString(translatedValue)
				break
			}
		}
	}

	return nil
}
