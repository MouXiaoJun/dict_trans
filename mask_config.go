package dict

import (
	"reflect"
	"strings"
)

// maskErr 构建期发现的脱敏配置错误。
type maskErr struct{ field, name string }

// derefString 沿指针 / 接口链取到可写的字符串值；不可解、为 nil 或不是字符串时 ok=false。
func derefString(v reflect.Value) (reflect.Value, bool) {
	for v.IsValid() && (v.Kind() == reflect.Ptr || v.Kind() == reflect.Interface) {
		if v.IsNil() {
			return reflect.Value{}, false
		}
		v = v.Elem()
	}
	if v.IsValid() && v.Kind() == reflect.String && v.CanSet() {
		return v, true
	}
	return reflect.Value{}, false
}

// isNilish 值为 nil 指针 / 接口 / map / 切片等：没有明文可脱敏，不算错误。
func isNilish(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.Ptr, reflect.Interface, reflect.Map, reflect.Slice, reflect.Func, reflect.Chan:
		return v.IsNil()
	}
	return false
}

// maskFieldConfig 单字段脱敏配置（getMaskConfig 时一次算好，脱敏热路径零解析）。
type maskFieldConfig struct {
	fieldIndex int
	format     MaskFormatter // 非 nil 表示该字段需脱敏；nil 表示仅嵌套递归
	nested     nestedKind
}

// maskConfig 按类型缓存的脱敏配置。
type maskConfig struct {
	fields []maskFieldConfig
	errs   []maskErr
}

// isStringKind 判断类型（可经指针链）是否最终为字符串。
// 注意不对 Interface 取 Elem——reflect.Type.Elem 对接口会 panic，
// 接口字段是否装着字符串只能运行时判断，装了就按"不可写"报错而不是静默跳过。
func isStringKind(t reflect.Type) bool {
	for t.Kind() == reflect.Ptr {
		t = t.Elem()
	}
	return t.Kind() == reflect.String
}

// getMaskConfig 获取类型的脱敏配置（构建并缓存）。
func (dm *DictManager) getMaskConfig(t reflect.Type) *maskConfig {
	dm.maskConfigMutex.RLock()
	cfg := dm.maskConfigCache[t]
	dm.maskConfigMutex.RUnlock()
	if cfg != nil {
		return cfg
	}
	dm.maskConfigMutex.Lock()
	defer dm.maskConfigMutex.Unlock()
	if cfg = dm.maskConfigCache[t]; cfg != nil {
		return cfg
	}
	cfg = dm.buildMaskConfig(t)
	dm.maskConfigCache[t] = cfg
	return cfg
}

// buildMaskConfig 构建某类型的脱敏配置：只保留有 mask tag 或需递归的字段。
func (dm *DictManager) buildMaskConfig(t reflect.Type) *maskConfig {
	cfg := &maskConfig{}
	for i := 0; i < t.NumField(); i++ {
		sf := t.Field(i)
		if sf.PkgPath != "" {
			continue // 未导出字段跳过
		}
		tag := sf.Tag.Get("mask")
		fc := maskFieldConfig{fieldIndex: i, nested: nestedKindOf(sf.Type)}
		if tag == "" {
			if fc.nested != nestedNone {
				cfg.fields = append(cfg.fields, fc)
			}
			continue
		}
		if tag == "-" {
			continue
		}
		// 通用格式：mask:"3,4"（保留前 3 后 4）
		if strings.Contains(tag, ",") {
			head, tail, ok := parseMaskKeep(tag)
			if !ok {
				cfg.errs = append(cfg.errs, maskErr{sf.Name, tag})
				continue
			}
			fc.format = maskKeepBoth(head, tail)
		} else {
			fn := dm.maskFormat(tag)
			if fn == nil {
				cfg.errs = append(cfg.errs, maskErr{sf.Name, tag})
				continue
			}
			fc.format = fn
		}
		cfg.fields = append(cfg.fields, fc)
	}
	return cfg
}

// nestedKindOf 判断类型的嵌套方式（结构体 / 结构体指针 / 结构体切片）。
func nestedKindOf(t reflect.Type) nestedKind {
	if t.Kind() == reflect.Struct {
		return nestedStruct
	}
	if t.Kind() == reflect.Ptr || t.Kind() == reflect.Interface {
		if t.Kind() == reflect.Interface {
			return nestedNone // 接口无法静态确定具体类型，不递归
		}
		et := t.Elem()
		for et.Kind() == reflect.Ptr || et.Kind() == reflect.Interface {
			if et.Kind() == reflect.Interface {
				return nestedNone
			}
			et = et.Elem()
		}
		if et.Kind() == reflect.Struct {
			return nestedPtr
		}
	}
	if t.Kind() == reflect.Slice || t.Kind() == reflect.Array {
		et := t.Elem()
		for et.Kind() == reflect.Ptr || et.Kind() == reflect.Interface {
			if et.Kind() == reflect.Interface {
				return nestedNone
			}
			et = et.Elem()
		}
		if et.Kind() == reflect.Struct {
			return nestedSlice
		}
	}
	return nestedNone
}
