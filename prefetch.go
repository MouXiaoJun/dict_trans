package dict

import (
	"context"
	"reflect"
)

// prefetchSlice 批量前的两阶段第一步：收集模式走一遍切片，把 DB 类翻译器要查的 key 按分组攒起来，
// 每组一次批量查询预热结果缓存（后端不支持批量则跳过）。元素类型不可能含 DB 类字段时零开销。
func (dm *DictManager) prefetchSlice(sliceValue reflect.Value, o *translateOpts) error {
	n := sliceValue.Len()
	if o.noPrefetch || n == 0 || n < dm.config().Performance.BatchQueryThreshold {
		return nil
	}
	elemType := sliceValue.Type().Elem()
	if elemType.Kind() == reflect.Ptr {
		elemType = elemType.Elem()
	}
	if elemType.Kind() != reflect.Struct || !dm.getOrCreateConfig(elemType).mayLookup {
		return nil
	}

	// 收集阶段也固定本次调用的那一代（与随后的回填阶段同代）
	w := &walk{ctx: o.ctx, collect: make(map[*lookupTranslator][]string), state: o.snap}
	for i := 0; i < n; i++ {
		elem, ok := sliceElemStruct(sliceValue.Index(i))
		if !ok {
			continue
		}
		if err := dm.translateStructV(elem, w, false); err != nil {
			return err
		}
	}
	ctx := o.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	o.prefetched = make(map[lookupResultKey]string)
	for lt, keys := range w.collect {
		st := w.state
		be := lt.backend(st)
		if err := lt.mgr.prefetchWith(ctx, be, lt.group, lt.parts, keys, o.prefetched, o.skipCache); err != nil {
			return err
		}
	}
	return nil
}
