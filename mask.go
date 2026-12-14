package dict

import (
	"fmt"
	"reflect"
	"strings"
)

// MaskFormatter 脱敏格式：输入原文，输出脱敏后的字符串。
type MaskFormatter func(s string) string

// RegisterMaskFormat 注册自定义脱敏格式，name 即 struct tag 里的格式名。
// 注册后已脱敏过的类型也会用上新格式（脱敏配置缓存清空重建）。
// 示例：
//
//	RegisterMaskFormat("carplate", func(s string) string {
//	    r := []rune(s)
//	    if len(r) < 4 { return s }
//	    return string(r[:2]) + "***" + string(r[len(r)-2:])
//	})
//
//	type Car struct{ Plate string `mask:"carplate"` }
func RegisterMaskFormat(name string, fn MaskFormatter) {
	defaultManager.RegisterMaskFormat(name, fn)
}

// RegisterMaskFormat 注册自定义脱敏格式（实例方法，按管理器隔离，并发安全）。
func (dm *DictManager) RegisterMaskFormat(name string, fn MaskFormatter) {
	if name == "" || fn == nil {
		return
	}
	dm.updateReg(func(r *registry) { r.formats[name] = fn })

	dm.maskConfigMutex.Lock()
	dm.maskConfigCache = make(map[reflect.Type]*maskConfig)
	dm.maskConfigMutex.Unlock()
}

// maskFormat 查脱敏格式：自定义优先，回退内置。
func (dm *DictManager) maskFormat(name string) MaskFormatter {
	if fn := dm.loadReg().formats[name]; fn != nil {
		return fn
	}
	return builtinMaskFormats[name]
}

// Mask 就地脱敏结构体或结构体切片（修改 v 指向的字段值）。
// v 必须是结构体指针或结构体切片指针。配置错误（未注册格式）返回错误。
//
// struct tag 语法：
//   - `mask:"phone"`：使用内置/注册格式
//   - `mask:"3,4"`：通用格式，保留前 3 与后 4 个字符，中间掩掉
//   - `mask:"-"`：忽略该字段
//   - `mask:"*"`：全部掩掉
//
// 嵌套结构体、结构体指针、结构体切片自动递归脱敏；非字符串字段跳过。
func Mask(v any) error {
	return defaultManager.Mask(v)
}

// MaskOf 是 Mask 的泛型入口：编译期保证 *T。
func MaskOf[T any](v *T) error {
	return Mask(v)
}

// Mask 就地脱敏结构体或结构体切片（实例方法）。
func (dm *DictManager) Mask(v any) error {
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Ptr || rv.IsNil() {
		return ErrNotPointer
	}
	elem := rv.Elem()
	var errs []string
	seen := &walk{}
	switch elem.Kind() {
	case reflect.Struct:
		dm.maskStruct(elem, "", &errs, seen)
	case reflect.Slice, reflect.Array:
		for i := 0; i < elem.Len(); i++ {
			ev := elem.Index(i)
			for ev.Kind() == reflect.Ptr || ev.Kind() == reflect.Interface {
				if ev.IsNil() {
					ev = reflect.Value{}
					break
				}
				ev = ev.Elem()
			}
			if ev.IsValid() && ev.Kind() == reflect.Struct {
				dm.maskStruct(ev, fmt.Sprintf("[%d].", i), &errs, seen)
			}
		}
	default:
		return ErrNotStruct
	}
	if len(errs) > 0 {
		return fmt.Errorf("dict-trans: mask: %s", strings.Join(errs, "; "))
	}
	return nil
}

// maskStruct 递归脱敏结构体，path 用于错误消息。
func (dm *DictManager) maskStruct(rv reflect.Value, path string, errs *[]string, seen *walk) {
	if !seen.mark(rv) {
		return
	}
	cfg := dm.getMaskConfig(rv.Type())
	for _, me := range cfg.errs {
		*errs = append(*errs, fmt.Sprintf("字段 %s: mask 格式 %q 未注册", me.field, me.name))
	}
	for _, fc := range cfg.fields {
		fv := rv.Field(fc.fieldIndex)
		fieldType := rv.Type().Field(fc.fieldIndex)
		fieldName := path + fieldType.Name

		// 字符串字段（含 *string / 别名类型的字符串）：应用格式。
		// 带格式的非字符串字段不能静默跳过——那样敏感值会原样留下，必须报错。
		if fc.format != nil {
			if sv, ok := derefString(fv); ok {
				sv.SetString(fc.format(sv.String()))
				continue
			}
			if isNilish(fv) || isStringKind(fieldType.Type) {
				continue // 字符串字段但不可写 / 为 nil：没有明文可脱敏
			}
			*errs = append(*errs, fmt.Sprintf("字段 %s: mask 格式只作用于字符串字段，实际类型 %s",
				fieldName, fieldType.Type))
		}
		if fc.nested == nestedNone || !fv.IsValid() {
			continue
		}
		switch fc.nested {
		case nestedStruct:
			dm.maskStruct(fv, fieldName+".", errs, seen)
		case nestedPtr:
			if fv.IsNil() {
				continue
			}
			elem := fv.Elem()
			for elem.Kind() == reflect.Ptr || elem.Kind() == reflect.Interface {
				if elem.IsNil() {
					elem = reflect.Value{}
					break
				}
				elem = elem.Elem()
			}
			if elem.IsValid() && elem.Kind() == reflect.Struct {
				dm.maskStruct(elem, fieldName+".", errs, seen)
			}
		case nestedSlice:
			for i := 0; i < fv.Len(); i++ {
				ev := fv.Index(i)
				for ev.Kind() == reflect.Ptr || ev.Kind() == reflect.Interface {
					if ev.IsNil() {
						ev = reflect.Value{}
						break
					}
					ev = ev.Elem()
				}
				if ev.IsValid() && ev.Kind() == reflect.Struct {
					dm.maskStruct(ev, fmt.Sprintf("%s[%d].", fieldName, i), errs, seen)
				}
			}
		}
	}
}
