package dict

import (
	"context"
	"reflect"
)

// Option TranslateWith 的函数式选项
type Option func(*translateOpts)
type translateOpts struct {
	ctx        context.Context
	parallel   bool
	noPrefetch bool
	workers    int // 并行 worker 上限；0 表示用 Config.Performance.MaxConcurrency / GOMAXPROCS
	skipCache  bool
	snap       *runtimeState // Isolated：本次调用固定的一代（预取与回填同代）
	prefetched map[lookupResultKey]string
}

// WithContext 传入 ctx：进每个结构体前检查取消；实现了 ContextTranslator 的翻译器（含内置 DB 类）会收到它
func WithContext(ctx context.Context) Option { return func(o *translateOpts) { o.ctx = ctx } }

// WithParallel 切片长度 >= 10 时用 worker pool 并行翻译（等价于 BatchTranslate(items, true)）
func WithParallel() Option { return func(o *translateOpts) { o.parallel = true } }

// withoutCache 让本次调用的 DB 类查询绕过结果缓存（TranslateWithOptions(SkipCache) 内部使用）
func withoutCache() Option { return func(o *translateOpts) { o.skipCache = true } }

// WithoutPrefetch 关闭切片批量前的 DB 预取（默认：元素数 >= Config.Performance.BatchQueryThreshold 时，
// 先收集所有 DB 类字段的 key，按分组一次 IN 查询预热缓存，把 N+1 变成 1）
func WithoutPrefetch() Option { return func(o *translateOpts) { o.noPrefetch = true } }
func buildOpts(opts []Option) translateOpts {
	var o translateOpts
	for _, opt := range opts {
		opt(&o)
	}
	return o
}

// TranslateOptions 翻译选项（经 TranslateWithOptions / Framework.Translate 生效）。
// 已接入：Strategy、Parallel、SkipCache、Context；BatchMode 仍为保留字段。
type TranslateOptions struct {
	// 使用策略（Framework.Translate 消费；为空时走默认翻译）
	Strategy string

	// 跳过结果缓存：本次调用的 DB 类查询直接打到后端，不读也不写结果缓存
	SkipCache bool

	// 批量模式：保留字段，尚未接入
	BatchMode bool

	// 并行处理：切片且长度 >= 10 时用 worker pool（等价于 WithParallel）
	Parallel bool

	// 自定义上下文：会作为 TranslateContext.Metadata 交给中间件
	Context map[string]any
}

// BatchOptions 批量翻译选项
type BatchOptions struct {
	// 并行处理
	Parallel bool

	// 批量查询优化
	BatchQuery bool

	// 并发数：本次并行批量的 worker 上限，<=0 时用 Config.Performance.MaxConcurrency
	Concurrency int
}

// TranslateBatch 批量翻译（优化版）
func TranslateBatch(items any, options *BatchOptions) error {
	return defaultManager.TranslateBatch(items, options)
}

// TranslateBatch 批量翻译（实例方法）
func (dm *DictManager) TranslateBatch(items any, options *BatchOptions) error {
	rv := reflect.ValueOf(items)
	if rv.Kind() != reflect.Ptr {
		return ErrNotPointer
	}

	rv = rv.Elem()
	if rv.Kind() != reflect.Slice {
		return ErrNotSlice
	}

	if options == nil {
		options = &BatchOptions{
			Parallel:   true,
			BatchQuery: true,
		}
	}

	// BatchQuery=false 关闭 DB 预取；Parallel 且长度达到 ParallelThreshold 时并行
	o := &translateOpts{noPrefetch: !options.BatchQuery, workers: options.Concurrency}
	if options.Parallel && rv.Len() >= dm.config().Performance.ParallelThreshold {
		o.parallel = true
	}
	return dm.translateSliceOpts(rv, o)
}

// TranslateWithOptions 使用选项翻译
func TranslateWithOptions(v any, options *TranslateOptions) error {
	return defaultManager.TranslateWithOptions(v, options)
}

// TranslateWithOptions 使用选项翻译（实例方法）。
// options 为 nil 时等价于 Translate，但中间件仍会执行。
func (dm *DictManager) TranslateWithOptions(v any, options *TranslateOptions) error {
	ctx := &TranslateContext{SourceValue: v}
	if options != nil && len(options.Context) > 0 {
		ctx.Metadata = make(map[string]any, len(options.Context))
		for k, val := range options.Context {
			ctx.Metadata[k] = val
		}
	} else {
		ctx.Metadata = make(map[string]any)
	}

	// BeforeTranslate 中间件（配置是不可变快照，遍历期间不会被注册改写）
	config := dm.config()
	for _, middleware := range config.Extensions.Middlewares {
		if err := middleware.BeforeTranslate(ctx); err != nil {
			return err
		}
		if ctx.Skip {
			return nil
		}
	}

	// 执行翻译，消费 Parallel / SkipCache
	opts := make([]Option, 0, 2)
	if options != nil {
		if options.Parallel {
			opts = append(opts, WithParallel())
		}
		if options.SkipCache {
			opts = append(opts, withoutCache())
		}
	}
	err := dm.TranslateWith(v, opts...)
	if err != nil {
		ctx.Error = err
	}

	// AfterTranslate 中间件
	for _, middleware := range config.Extensions.Middlewares {
		if err := middleware.AfterTranslate(ctx); err != nil {
			return err
		}
	}

	return err
}
