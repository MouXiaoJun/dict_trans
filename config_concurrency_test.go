package dict

import (
	"context"
	"sync"
	"testing"
)

type probeMiddleware struct{}

func (probeMiddleware) BeforeTranslate(*TranslateContext) error { return nil }
func (probeMiddleware) AfterTranslate(*TranslateContext) error  { return nil }

type probePlugin struct{}

func (probePlugin) Name() string                    { return "probe" }
func (probePlugin) Init(map[string]any) error       { return nil }
func (probePlugin) Execute(*TranslateContext) error { return nil }

type probeFactory struct{}

func (probeFactory) Type() string                              { return "probe" }
func (probeFactory) Create(map[string]any) (Translator, error) { return nil, nil }

// 注册配置与翻译并发进行：旧版本在锁内原地 append 切片，读者不持锁遍历 → data race。
func TestConcurrentConfigRegistrationAndTranslate(t *testing.T) {
	RegisterDict("cfg_race_status", map[string]string{"1": "启用"})
	type row struct {
		Status     string `dict:"cfg_race_status" dictField:"StatusName"`
		StatusName string
	}

	old := GetConfig()
	t.Cleanup(func() {
		SetConfig(old)
		ClearDBCache()
	})

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			RegisterMiddleware(probeMiddleware{})
			_ = RegisterPlugin(probePlugin{})
			RegisterTranslatorFactory(probeFactory{})
		}
	}()
	go func() {
		defer wg.Done()
		r := &row{Status: "1"}
		for i := 0; i < 200; i++ {
			r.StatusName = ""
			if err := TranslateWithOptions(r, nil); err != nil {
				t.Error(err)
				return
			}
		}
	}()
	wg.Wait()

	// 注册必须真的生效（不能因为拷贝而丢）
	if n := len(GetConfig().Extensions.Middlewares); n != 200 {
		t.Fatalf("middlewares = %d, want 200", n)
	}
	if n := len(GetConfig().Extensions.Plugins); n != 200 {
		t.Fatalf("plugins = %d, want 200", n)
	}
	if _, ok := GetConfig().Extensions.TranslatorFactories["probe"]; !ok {
		t.Fatal("translator factory missing")
	}
}

// SetConfig(nil) 旧版本会让 GetConfig() 返回 nil，随后 resultCache.storage() 直接 panic。
func TestSetConfigNilFallsBackToDefault(t *testing.T) {
	old := GetConfig()
	t.Cleanup(func() { SetConfig(old) })

	SetConfig(nil)
	cfg := GetConfig()
	if cfg == nil {
		t.Fatal("GetConfig() must never return nil")
	}
	if cfg.Cache.MaxEntries != 10000 || cfg.Performance.BatchQueryThreshold != 10 {
		t.Fatalf("nil should restore defaults, got %+v", cfg.Cache)
	}

	// DB 类路径也要能不 panic
	type row struct {
		Sex     string `dictTable:"cfg_nil_sex" dictField:"SexName"`
		SexName string
	}
	RegisterDictTableTranslator(ctxDictTable{fn: func(context.Context, string, string) (string, error) {
		return "男", nil
	}})
	ClearDictTableCache()
	if err := Translate(&row{Sex: "1"}); err != nil {
		t.Fatal(err)
	}
}

// 快照不可变：注册时字节拷贝，读者手里的旧快照不受影响
func TestConfigSnapshotIsImmutable(t *testing.T) {
	old := GetConfig()
	t.Cleanup(func() { SetConfig(old) })

	before := GetConfig()
	RegisterMiddleware(probeMiddleware{})
	if len(before.Extensions.Middlewares) != len(GetConfig().Extensions.Middlewares)-1 {
		t.Fatal("RegisterMiddleware must not mutate the snapshot readers already hold")
	}
}

type ctxDictTable struct {
	fn func(context.Context, string, string) (string, error)
}

func (c ctxDictTable) QueryDict(dictType, dictKey string) (string, error) {
	return c.fn(context.Background(), dictType, dictKey)
}

// 默认策略不能是空实现：设为默认策略后翻译必须真的发生
func TestDefaultStrategyActuallyTranslates(t *testing.T) {
	RegisterDict("strategy_sex", map[string]string{"1": "男"})
	type row struct {
		Sex     string `dict:"strategy_sex" dictField:"SexName"`
		SexName string
	}

	sm := NewStrategyManager()
	sm.SetDefaultStrategy(&DefaultTranslateStrategy{})
	strategy := sm.GetStrategy("anything")
	if strategy == nil {
		t.Fatal("default strategy not returned")
	}
	r := &row{Sex: "1"}
	ctx := &TranslateContext{SourceValue: r}
	if err := strategy.Translate(ctx); err != nil {
		t.Fatal(err)
	}
	if r.SexName != "男" {
		t.Fatalf("default strategy did nothing: %+v", r)
	}
}
