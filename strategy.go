package dict

import "sync"

// TranslateStrategy 翻译策略接口
type TranslateStrategy interface {
	// Translate 执行翻译
	Translate(ctx *TranslateContext) error

	// Name 策略名称
	Name() string
}

// StrategyManager 策略管理器（并发安全：读走 RLock，注册/设置走 Lock）
type StrategyManager struct {
	mu              sync.RWMutex
	strategies      map[string]TranslateStrategy
	defaultStrategy TranslateStrategy
}

// NewStrategyManager 创建策略管理器
func NewStrategyManager() *StrategyManager {
	return &StrategyManager{
		strategies: make(map[string]TranslateStrategy),
	}
}

// RegisterStrategy 注册策略。
// 先在锁外取出策略名：Name() 由调用方实现，持锁调用它有锁重入（自死锁）风险。
func (s *StrategyManager) RegisterStrategy(strategy TranslateStrategy) {
	name := strategy.Name()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.strategies[name] = strategy
}

// SetDefaultStrategy 设置默认策略
func (s *StrategyManager) SetDefaultStrategy(strategy TranslateStrategy) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.defaultStrategy = strategy
}

// GetStrategy 获取策略
func (s *StrategyManager) GetStrategy(name string) TranslateStrategy {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if strategy, ok := s.strategies[name]; ok {
		return strategy
	}
	return s.defaultStrategy
}

// DefaultTranslateStrategy 默认翻译策略：直接委托给默认管理器，等价于 dict.Translate。
//
// 注意：`Framework.Translate` 解析到本策略时会**走与普通翻译完全相同的那次调用**
// （见 framework.go），从而保留 Parallel / SkipCache / Metadata / 中间件 / 错误传播语义；
// 直接调用本方法（不经 Framework）时行为等价于包级 Translate，作用于默认管理器。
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
