package dict

import (
	"context"
	"fmt"
	"time"
)

// Framework 翻译框架门面：组合一个 DictManager + 预加载 + 指标 + 策略。
//
// 两种构造入口：
//   - NewFramework(cfg)：Legacy 绑定，行为与历史版本一致（配置是初始化期输入）。
//   - NewFrameworkWithManager(m)：组合已有 manager（通常是 Isolated 实例），
//     **不再接受第二份配置**，Init 读所属 manager 的配置快照。
//
// Framework 自身不持有"翻译期配置"：翻译一律走 f.manager。
type Framework struct {
	config     *Config // 仅 NewFramework(cfg) 使用（初始化期输入）
	manager    *DictManager
	cache      Cache // Legacy ClearCache 的兼容实现（内部内存缓存）
	preloader  *PreloadManager
	monitor    *PerformanceMonitor
	Strategies *StrategyManager
}

// NewFramework 创建翻译框架实例（Legacy 绑定，行为与历史版本一致）。
func NewFramework(config *Config) *Framework {
	if config == nil {
		config = GetConfig()
	}

	return &Framework{
		config:     config,
		manager:    NewDictManager(),
		preloader:  NewPreloadManager(),
		monitor:    NewPerformanceMonitor(),
		Strategies: NewStrategyManager(),
	}
}

// NewFrameworkWithManager 用已有 manager 组合一个 Framework（通常用于 Isolated 实例）。
//
// manager 必须由 NewDictManager 或 NewIsolatedManager 创建；nil 或未初始化的零值实例返回错误，
// **不做任何隐式回落**（不会替换成 Legacy manager）。
//
// 该入口不接受第二份 Config：Init 读取 manager 配置快照中的 Plugins / PreloadDicts，
// 翻译走 manager，因此不存在"双配置源"。
func NewFrameworkWithManager(manager *DictManager) (*Framework, error) {
	if !manager.ready() {
		return nil, fmt.Errorf("%w: manager is nil or not initialized (use NewDictManager or NewIsolatedManager)", ErrInvalidRegistration)
	}
	return &Framework{
		manager:    manager,
		preloader:  NewPreloadManager(),
		monitor:    NewPerformanceMonitor(),
		Strategies: NewStrategyManager(),
	}, nil
}

// Manager 返回本 Framework 组合的 manager（不做拷贝，返回原始实例）。
func (f *Framework) Manager() *DictManager { return f.manager }

// initConfig 返回初始化期使用的配置：
//   - Legacy 入口：构造时传入的配置
//   - WithManager 入口：所属 manager 的配置快照（每次 Init 重新读取）
func (f *Framework) initConfig() *Config {
	if f.config == nil {
		return f.manager.GetConfig()
	}
	return f.config
}

// copyAnyMap 复制一层 map[string]any（插件初始化参数不得暴露内部配置）。
func copyAnyMap(src map[string]any) map[string]any {
	out := make(map[string]any, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

// Init 初始化框架：初始化插件并按配置做预加载。
//
// 配置来源：NewFramework(cfg) 用构造时传入的配置；NewFrameworkWithManager 用
// **所属 manager 的配置快照**（每次 Init 重新读取），因此不存在第二份配置。
func (f *Framework) Init() error {
	cfg := f.initConfig()

	// 初始化缓存：仅 Legacy 入口需要（历史 ClearCache 语义）；WithManager 入口不管缓存。
	if f.config != nil && cfg.Cache.Enabled && cfg.Cache.CustomCache == nil && f.cache == nil {
		f.cache = NewMemoryCache(cfg.Cache.MaxEntries)
	}

	if f.config != nil {
		// Legacy 入口：**保持历史行为**——插件拿到的是配置里的原始 Custom map
		// （旧实现就有这个"插件间通过 Custom 传参"的用法），也不跳过 nil 插件。
		for _, plugin := range cfg.Extensions.Plugins {
			if err := plugin.Init(cfg.Custom); err != nil {
				return fmt.Errorf("初始化插件 %s 失败: %v", plugin.Name(), err)
			}
		}
		// 历史行为：PreloadDicts 逐项加载，不跳过空字符串
		for _, dictType := range cfg.Performance.PreloadDicts {
			if err := f.preloadOne(dictType); err != nil {
				return fmt.Errorf("预加载字典 %s 失败: %w", dictType, err)
			}
		}
		return nil
	}

	// WithManager 入口（新契约）：插件拿到 Custom 的**副本**，无法污染内部配置；
	// 预加载跳过空名。
	for _, plugin := range cfg.Extensions.Plugins {
		if isNilInterface(plugin) {
			continue
		}
		if err := plugin.Init(copyAnyMap(cfg.Custom)); err != nil {
			return fmt.Errorf("初始化插件 %s 失败: %v", plugin.Name(), err)
		}
	}
	if err := f.Preload(cfg.Performance.PreloadDicts...); err != nil {
		return err
	}
	return nil
}

// Preload 预加载给定字典类型：成功覆盖该字典的预加载快照（并预热结果缓存），
// 失败保留原有快照；多个字典依次加载，失败立即返回（此前成功的保留）。
//
// 数据来自 **f.manager 的字典表后端**（需实现 DictTableLoader）。Isolated 实例会复制
// LoadDict 返回的 map 再发布快照，避免后端随后修改数据破坏已发布快照。
//
// 注意：预加载快照是"完整覆盖"，但结果缓存预热**不等于**完整刷新——数据库中已删除的键
// 的旧缓存条目不会被这次预热清掉，需要显式 ClearDictTableCache()。
func (f *Framework) Preload(dictTypes ...string) error {
	for _, dictType := range dictTypes {
		if dictType == "" {
			continue // 新入口跳过空名；Legacy Init 走 preloadOne，不跳过（保持历史行为）
		}
		if err := f.preloadOne(dictType); err != nil {
			return fmt.Errorf("预加载字典 %s 失败: %w", dictType, err)
		}
	}
	return nil
}

// preloadOne 加载单个字典类型并发布快照（成功后覆盖，失败保留旧快照）。
func (f *Framework) preloadOne(dictType string) error {
	// 走所属 manager 的当前代后端（Isolated 的后端在 runtimeState 里）
	data, err := f.manager.preloadDictTable(context.Background(), dictType)
	if err != nil {
		return err
	}
	if f.manager.mode() == modeIsolated {
		data = copyStringMap(data) // 快照所有权归本实例
	}
	f.preloader.publish(dictType, data)
	return nil
}

// Preloaded 读取预加载的数据（Init 时按 Config.Performance.PreloadDicts 加载）
func (f *Framework) Preloaded(dictType, key string) (string, bool) {
	return f.preloader.Get(dictType, key)
}

// Translate 翻译（使用框架配置）
func (f *Framework) Translate(v any, options ...*TranslateOptions) error {
	var opts *TranslateOptions
	if len(options) > 0 {
		opts = options[0]
	} else {
		opts = &TranslateOptions{}
	}

	// 策略解析：内置默认策略等同于"没有策略"，一律走 manager 的普通翻译路径，
	// 保证 Parallel / SkipCache / Metadata / 中间件 / 错误传播与普通调用一致；
	// 只有用户自定义策略才走扩展入口（由用户自己决定执行什么）。
	start := time.Now()
	var err error
	strategy := f.strategyFor(opts.Strategy)
	if _, builtinDefault := strategy.(*DefaultTranslateStrategy); builtinDefault {
		strategy = nil
	}
	if strategy != nil {
		err = strategy.Translate(&TranslateContext{
			SourceValue: v,
			Metadata:    make(map[string]any),
		})
	} else {
		err = f.manager.TranslateWithOptions(v, opts)
	}
	f.monitor.Record("translate", time.Since(start).Microseconds(), err)
	return err
}

func (f *Framework) strategyFor(name string) TranslateStrategy {
	if name == "" {
		return nil
	}
	return f.Strategies.GetStrategy(name)
}

// RegisterDict 注册字典
func (f *Framework) RegisterDict(name string, dict map[string]string) {
	f.manager.RegisterDict(name, dict)
}

// RegisterTranslator 注册翻译器
func (f *Framework) RegisterTranslator(tagName string, translator Translator) {
	f.manager.RegisterTranslator(tagName, translator)
}

// GetMetrics 获取性能指标
func (f *Framework) GetMetrics() map[string]*Metric {
	return f.monitor.GetMetrics()
}

// ClearCache 按构造入口与运行模式清理缓存：
//
//   - Isolated manager：只做本实例的结果缓存命名空间失效，**绝不**调用共享存储的 Clear()；
//   - Legacy（两种入口）：保持历史语义——有 CustomCache 则调用其 Clear()，否则清内部内存缓存。
func (f *Framework) ClearCache() error {
	if f.manager.ready() && f.manager.mode() == modeIsolated {
		f.manager.invalidateResultCaches()
		return nil
	}
	cfg := f.initConfig()
	if cfg.Cache.CustomCache != nil {
		return cfg.Cache.CustomCache.Clear()
	}
	if f.cache != nil {
		return f.cache.Clear()
	}
	return nil
}

// GetDefaultFramework 获取默认框架实例
var defaultFramework *Framework

func init() {
	defaultFramework = NewFramework(nil)
	if err := defaultFramework.Init(); err != nil {
		panic(fmt.Sprintf("初始化默认框架失败: %v", err))
	}
}

// GetFramework 获取默认框架
func GetFramework() *Framework {
	return defaultFramework
}
