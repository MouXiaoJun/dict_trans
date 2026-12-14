package dict

import (
	"sync"
	"sync/atomic"
)

// 配置读取与注册分离：读路径是一次 atomic Load 的不可变快照，写路径在 configMutex 下
// 拷贝一份、改完再 Store。这样 GetConfig() 的返回值永不为 nil，并发注册中间件 /
// 插件 / 工厂也不会与正在遍历它们的 goroutine 竞争（旧版本是原地 append，会 race）。
var (
	configMutex sync.Mutex
	configValue atomic.Pointer[Config]
)

func init() {
	configValue.Store(newDefaultConfig())
}

// newDefaultConfig 返回一份全新的默认配置
func newDefaultConfig() *Config {
	return &Config{
		Performance: PerformanceConfig{
			BatchQueryThreshold: 10,
			// 并行阈值按实测交叉点设定：现代多核上 1000~5000 条的顺序路径仍快于
			// worker pool（每元素约 90ns，调度开销盖过收益），约 4096 条起并行开始持平。
			ParallelThreshold: 4096,
			MaxConcurrency:    0, // 0 = 按 GOMAXPROCS
			DBPoolSize:        10,
		},
		Cache: CacheConfig{
			Enabled:    true,
			Type:       "memory",
			TTL:        0, // 不过期
			MaxEntries: 10000,
		},
		Extensions: ExtensionsConfig{
			Middlewares:         make([]Middleware, 0),
			Plugins:             make([]Plugin, 0),
			TranslatorFactories: make(map[string]TranslatorFactory),
		},
		Custom: make(map[string]any),
	}
}

// cloneConfig 拷贝一份配置（含切片与 map），使快照不可变。nil 视为默认配置。
func cloneConfig(c *Config) *Config {
	if c == nil {
		return newDefaultConfig()
	}
	n := *c
	n.Performance.PreloadDicts = append([]string(nil), c.Performance.PreloadDicts...)
	n.Extensions.Middlewares = append([]Middleware(nil), c.Extensions.Middlewares...)
	n.Extensions.Plugins = append([]Plugin(nil), c.Extensions.Plugins...)
	if c.Extensions.TranslatorFactories != nil {
		n.Extensions.TranslatorFactories = make(map[string]TranslatorFactory, len(c.Extensions.TranslatorFactories))
		for k, v := range c.Extensions.TranslatorFactories {
			n.Extensions.TranslatorFactories[k] = v
		}
	}
	if c.Custom != nil {
		n.Custom = make(map[string]any, len(c.Custom))
		for k, v := range c.Custom {
			n.Custom[k] = v
		}
	}
	return &n
}

// updateConfig 写时复制地更新配置快照
func updateConfig(fn func(*Config)) {
	configMutex.Lock()
	defer configMutex.Unlock()
	next := cloneConfig(configValue.Load())
	fn(next)
	configValue.Store(next)
}

// SetConfig 设置全局配置（并发安全）。传入 nil 表示恢复默认配置（旧版本会直接 panic）。
// 配置对象由库接管：设置之后不要再就地修改它，需要改请重新 SetConfig——
// 注册中间件 / 插件 / 工厂时会把当前配置拷贝成新快照，之后的就地修改不会生效。
func SetConfig(config *Config) {
	configMutex.Lock()
	defer configMutex.Unlock()
	if config == nil {
		configValue.Store(newDefaultConfig())
		return
	}
	configValue.Store(config)
}

// GetConfig 获取全局配置。返回不可变快照，永不为 nil；
// 修改配置请用 SetConfig，不要就地改返回值。
func GetConfig() *Config {
	return configValue.Load()
}

// ResetConfig 重置为默认配置
func ResetConfig() {
	configMutex.Lock()
	defer configMutex.Unlock()
	configValue.Store(newDefaultConfig())
}

// RegisterMiddleware 注册中间件（并发安全；与正在进行的翻译互不影响）
func RegisterMiddleware(middleware Middleware) {
	updateConfig(func(c *Config) {
		c.Extensions.Middlewares = append(append([]Middleware(nil), c.Extensions.Middlewares...), middleware)
	})
}

// RegisterPlugin 注册插件（并发安全）
func RegisterPlugin(plugin Plugin) error {
	updateConfig(func(c *Config) {
		c.Extensions.Plugins = append(append([]Plugin(nil), c.Extensions.Plugins...), plugin)
	})
	return nil
}

// RegisterTranslatorFactory 注册翻译器工厂（并发安全）。
// 先在锁外取 factory.Type()：它由调用方实现，持锁调用有锁重入风险。
func RegisterTranslatorFactory(factory TranslatorFactory) {
	kind := factory.Type()
	updateConfig(func(c *Config) {
		factories := make(map[string]TranslatorFactory, len(c.Extensions.TranslatorFactories)+1)
		for k, v := range c.Extensions.TranslatorFactories {
			factories[k] = v
		}
		factories[kind] = factory
		c.Extensions.TranslatorFactories = factories
	})
}
