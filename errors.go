package dict

import "errors"

var (
	// ErrNotPointer 不是指针类型
	ErrNotPointer = errors.New("dict-trans: value must be a pointer")
	// ErrNotStruct 不是结构体类型
	ErrNotStruct = errors.New("dict-trans: value must be a struct")
	// ErrNotSlice 不是切片类型
	ErrNotSlice = errors.New("dict-trans: value must be a slice")
	// ErrInvalidConfig 配置非法（负 TTL / 负阈值 / nil 中间件等）。
	// 具体错误以 %w 包装后返回，可用 errors.Is 判定。
	ErrInvalidConfig = errors.New("dict: invalid config")
	// ErrInvalidRegistration 注册参数非法（nil / typed nil / 空名称）。
	// 具体错误以 %w 包装后返回，可用 errors.Is 判定。
	ErrInvalidRegistration = errors.New("dict: invalid registration")
)
