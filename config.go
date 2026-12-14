package dict

// Config 翻译框架配置
type Config struct {
	// 性能优化配置
	Performance PerformanceConfig

	// 缓存配置
	Cache CacheConfig

	// 扩展配置
	Extensions ExtensionsConfig

	// 自定义配置
	Custom map[string]any
}

// PerformanceConfig 性能配置
type PerformanceConfig struct {
	// 批量查询阈值：当批量翻译数量超过此值时，启用批量查询优化
	BatchQueryThreshold int

	// 并行处理阈值：当批量翻译数量超过此值时，启用并行处理
	ParallelThreshold int

	// 最大并发数
	MaxConcurrency int

	// 预加载字典：启动时预加载常用字典到内存
	PreloadDicts []string

	// 数据库连接池大小。
	//
	// Deprecated: 本库不持有 *sql.DB，无法控制连接池。请在自己的 *sql.DB 上调用
	// SetMaxOpenConns / SetMaxIdleConns；该字段目前不参与任何执行路径。
	DBPoolSize int
}

// CacheConfig 缓存配置
type CacheConfig struct {
	// 启用结果缓存；还需对应 Enable*Cache 为 true。禁用不影响本次批查结果回填。
	Enabled bool

	// 缓存类型：memory, redis, custom
	Type string

	// 缓存过期时间（秒），0表示不过期
	TTL int

	// 默认内存结果缓存每类的最大条目数；<=0 不限制。CustomCache 自行控制容量。
	MaxEntries int

	// 自定义缓存实现
	CustomCache Cache
}

// ExtensionsConfig 扩展配置
type ExtensionsConfig struct {
	// 中间件列表
	Middlewares []Middleware

	// 插件列表
	Plugins []Plugin

	// 自定义翻译器工厂
	TranslatorFactories map[string]TranslatorFactory
}

// Cache 缓存接口
type Cache interface {
	Get(key string) (string, bool)
	Set(key string, value string, ttl int) error
	Delete(key string) error
	Clear() error
}

// Middleware 中间件接口
type Middleware interface {
	// BeforeTranslate 翻译前处理
	BeforeTranslate(ctx *TranslateContext) error

	// AfterTranslate 翻译后处理
	AfterTranslate(ctx *TranslateContext) error
}

// Plugin 插件接口
type Plugin interface {
	// Name 插件名称
	Name() string

	// Init 初始化插件
	Init(config map[string]any) error

	// Execute 执行插件逻辑
	Execute(ctx *TranslateContext) error
}

// TranslatorFactory 翻译器工厂接口
type TranslatorFactory interface {
	// Create 创建翻译器
	Create(config map[string]any) (Translator, error)

	// Type 返回工厂类型
	Type() string
}

// TranslateContext 翻译上下文
type TranslateContext struct {
	// 源值
	SourceValue any

	// 字段信息
	FieldName string
	FieldType string

	// 标签值
	TagValue string

	// 翻译结果
	Result string

	// 元数据
	Metadata map[string]any

	// 是否跳过翻译
	Skip bool

	// 错误信息
	Error error
}
