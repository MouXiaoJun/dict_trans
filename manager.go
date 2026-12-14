package dict

import (
	"context"
	"reflect"
	"sync"
	"sync/atomic"
)

// DictManager 字典管理器
type DictManager struct {
	reg             atomic.Pointer[registry]        // 字典 / 翻译器注册表（写时复制，读路径无锁）
	regWrite        sync.Mutex                      // 串行化注册表写者
	unwrappers      atomic.Pointer[[]UnWrapper]     // 包装类型解包器（写时复制，读路径无锁）
	configCache     map[reflect.Type]*structConfig  // 配置缓存
	configMutex     sync.RWMutex                    // 配置缓存互斥锁
	maskConfigCache map[reflect.Type]*maskConfig    // 脱敏配置缓存（独立于翻译配置）
	maskConfigMutex sync.RWMutex                    // 脱敏配置缓存互斥锁
	rt              *managerRuntime                 // 运行模式与实例配置；nil 表示零值实例（不可用）
	state           atomic.Pointer[runtimeState]    // Isolated 当前代（配置 + 缓存策略）；Legacy 为 nil
	stateMu         sync.Mutex                      // 串行化所有状态发布（SetConfig / 注册 / 清缓存）
	enums           *EnumTranslator                 // 枚举解析：Legacy → 全局单例，Isolated → 本实例
	lookups         [lookupKindCount]*lookupManager // db / dictTable / dictTableTwo：同上
}

// registry 字典与自定义翻译器注册表。读多写少（注册在启动期、翻译在热路径），
// 用 atomic.Pointer 做写时复制：读是一次原子 Load，不与其他 goroutine 争锁；
// 写在 regWrite 下拷贝一份再 Store。
// ponytail: 每次注册全量拷贝两张小 map，注册次数少可接受。
type registry struct {
	dicts       map[string]map[string]string // dictName -> {key: value}
	translators map[string]Translator        // tagName -> Translator
	formats     map[string]MaskFormatter     // mask 格式名 -> 脱敏格式（自定义，按管理器隔离）
}

var emptyRegistry = &registry{}

// loadReg 读取当前注册表（未注册过时返回空表）
func (dm *DictManager) loadReg() *registry {
	if r := dm.reg.Load(); r != nil {
		return r
	}
	return emptyRegistry
}

// updateReg 写时复制地更新注册表
func (dm *DictManager) updateReg(fn func(*registry)) {
	dm.regWrite.Lock()
	defer dm.regWrite.Unlock()
	old := dm.loadReg()
	next := &registry{
		dicts:       make(map[string]map[string]string, len(old.dicts)+1),
		translators: make(map[string]Translator, len(old.translators)+1),
		formats:     make(map[string]MaskFormatter, len(old.formats)+1),
	}
	for k, v := range old.dicts {
		next.dicts[k] = v
	}
	for k, v := range old.translators {
		next.translators[k] = v
	}
	for k, v := range old.formats {
		next.formats[k] = v
	}
	fn(next)
	dm.reg.Store(next)
}

// NewDictManager 创建一个 Legacy 模式的字典管理器。
//
// Legacy 模式：字典 / 自定义翻译器 / 脱敏格式 / 解包器归本实例；枚举、DB 后端、
// 结果缓存与配置读进程级单例（历史行为）。需要完整隔离请用 NewIsolatedManager。
//
// 注意：DictManager 只能由构造入口创建；零值 &DictManager{} 不可用（内部 map 未初始化），
// 复制 DictManager 值同样不受支持。：有自己的字典 / 翻译器注册表与配置缓存，
// 适合需要隔离的场景（多租户、测试）。包级函数使用内部的默认管理器。
// 注意：DB / 字典表翻译的结果缓存仍是进程级的（围绕用户注册的后端），不随管理器隔离。
func NewDictManager() *DictManager {
	dm := &DictManager{
		configCache:     make(map[reflect.Type]*structConfig),
		maskConfigCache: make(map[reflect.Type]*maskConfig),
		rt:              &managerRuntime{mode: modeLegacy},
		enums:           defaultEnumTranslator,
	}
	dm.lookups[lookupDB] = defaultDBTranslatorManager
	dm.lookups[lookupDictTable] = defaultDictTableManager
	dm.lookups[lookupDictTableTwo] = defaultDictTableTwoManager
	return dm
}

// walk 一次翻译遍历的私有状态（不放在 DictManager 上）：
//   - ctx：TranslateWith(WithContext) 传入，进结构体时检查取消，并传给实现了 ContextTranslator 的翻译器
//   - collect：非 nil 表示"收集模式"——只收集 DB 类翻译器要查的 key，不翻译；用于批量前一次 IN 查询预热缓存
//   - visited 集：记录已进入过的指针目标，防止自引用/环形结构无限递归。
//     只有经指针到达的结构体才需要记录（值类型嵌套不可能成环），map 惰性分配，无指针的常见场景零开销。
//     以 (地址, 类型) 为键：外层结构体与其第一个字段地址相同，只用地址会误判。
type walk struct {
	ctx        context.Context
	collect    map[*lookupTranslator][]string
	prefetched map[lookupResultKey]string // 预取结束后只读，可供并行回填共享
	skipCache  bool                       // TranslateWithOptions(SkipCache)：本次调用绕过结果缓存
	state      *runtimeState              // Isolated：本次调用固定的那一代（后端 + 缓存策略）
	mu         *sync.Mutex                // 并行批量时多个 worker 共享一份 walk，用它保护 visited 集；顺序翻译为 nil
	small      [4]visitKey                // 前几个指针目标放栈上，常见 DTO 不碰堆
	n          int
	m          map[visitKey]struct{} // 溢出后才分配
}
type visitKey struct {
	addr uintptr
	typ  reflect.Type
}

// mark 记录一个指针目标；已记录过返回 false（调用方跳过）。
func (seen *walk) mark(rv reflect.Value) bool {
	if !rv.CanAddr() {
		return true
	}
	if seen.mu != nil {
		seen.mu.Lock()
		defer seen.mu.Unlock()
	}
	key := visitKey{addr: rv.UnsafeAddr(), typ: rv.Type()}
	for i := 0; i < seen.n; i++ {
		if seen.small[i] == key {
			return false
		}
	}
	if _, ok := seen.m[key]; ok {
		return false
	}
	if seen.n < len(seen.small) {
		seen.small[seen.n] = key
		seen.n++
		return true
	}
	if seen.m == nil {
		seen.m = make(map[visitKey]struct{})
	}
	seen.m[key] = struct{}{}
	return true
}

var defaultManager = NewDictManager()
