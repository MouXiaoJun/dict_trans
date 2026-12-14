package dict

// UnWrapper 包装类型解包器接口
// 用于处理 Page、Result 等包装类型，提取其中的实际数据
type UnWrapper interface {
	// UnWrap 解包方法
	// value: 包装类型的值
	// 返回: 解包后的实际数据（通常是切片或结构体）
	UnWrap(value any) (any, error)
}

// UnWrapperFunc 解包器函数类型
type UnWrapperFunc func(value any) (any, error)

// UnWrap 实现 UnWrapper 接口
func (f UnWrapperFunc) UnWrap(value any) (any, error) {
	return f(value)
}

// RegisterUnWrapper 注册解包器（并发安全：注册表写时复制，可与翻译同时调用）
func RegisterUnWrapper(unwrapper UnWrapper) {
	defaultManager.registerUnwrapper(unwrapper)
}

// registerUnwrapper 写时复制地追加一个解包器（先复制再 CAS，避免与遍历方竞争）
func (dm *DictManager) registerUnwrapper(unwrapper UnWrapper) {
	for {
		old := dm.unwrappers.Load()
		var next []UnWrapper
		if old != nil {
			next = make([]UnWrapper, len(*old), len(*old)+1)
			copy(next, *old)
		} else {
			next = make([]UnWrapper, 0, 1)
		}
		next = append(next, unwrapper)
		if dm.unwrappers.CompareAndSwap(old, &next) {
			return
		}
	}
}

// unwrapperSnapshot 读取当前解包器快照（未注册过时返回 nil）
func (dm *DictManager) unwrapperSnapshot() []UnWrapper {
	if p := dm.unwrappers.Load(); p != nil {
		return *p
	}
	return nil
}

// tryUnwrap 尝试解包
func (dm *DictManager) tryUnwrap(v any) (any, bool) {
	// 尝试所有解包器（一次原子读快照，注册不会影响本次遍历）
	for _, unwrapper := range dm.unwrapperSnapshot() {
		if result, err := unwrapper.UnWrap(v); err == nil && result != nil {
			return result, true
		}
	}

	return nil, false
}
