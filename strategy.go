package dict

// TranslateStrategy 翻译策略接口
type TranslateStrategy interface {
	// Translate 执行翻译
	Translate(ctx *TranslateContext) error

	// Name 策略名称
	Name() string
}

// StrategyManager 策略管理器
type StrategyManager struct {
	strategies      map[string]TranslateStrategy
	defaultStrategy TranslateStrategy
}

// NewStrategyManager 创建策略管理器
func NewStrategyManager() *StrategyManager {
	return &StrategyManager{
		strategies: make(map[string]TranslateStrategy),
	}
}

// RegisterStrategy 注册策略
func (s *StrategyManager) RegisterStrategy(strategy TranslateStrategy) {
	s.strategies[strategy.Name()] = strategy
}

// SetDefaultStrategy 设置默认策略
func (s *StrategyManager) SetDefaultStrategy(strategy TranslateStrategy) {
	s.defaultStrategy = strategy
}

// GetStrategy 获取策略
func (s *StrategyManager) GetStrategy(name string) TranslateStrategy {
	if strategy, ok := s.strategies[name]; ok {
		return strategy
	}
	return s.defaultStrategy
}

// DefaultTranslateStrategy 默认翻译策略：直接委托给默认管理器，等价于 dict.Translate。
// 旧版本这里返回 nil 什么都没做——被设为默认策略后翻译会静默失效。
type DefaultTranslateStrategy struct{}

func (s *DefaultTranslateStrategy) Name() string {
	return "default"
}
func (s *DefaultTranslateStrategy) Translate(ctx *TranslateContext) error {
	if ctx == nil || ctx.SourceValue == nil {
		return nil
	}
	err := defaultManager.Translate(ctx.SourceValue)
	if ctx.Error == nil {
		ctx.Error = err
	}
	return err
}
