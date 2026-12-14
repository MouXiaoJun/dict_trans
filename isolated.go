package dict

import "fmt"

// ManagerOptions 隔离实例的构造选项。
//
// 目前只有 Config 一项：枚举、后端、解包器等一律通过实例级注册方法完成，
// 避免"构造参数 + 注册方法"两套入口。
type ManagerOptions struct {
	// Config 为 nil 时使用默认配置的结构化副本；非 nil 时先校验再复制。
	// 之后包级 SetConfig 不会影响该实例。
	Config *Config
}

// NewIsolatedManager 创建一个**隔离模式**的字典管理器：
//
//   - 字典 / 自定义翻译器 / 脱敏格式 / 解包器：本实例独占（与 Legacy 一致）
//   - 枚举 / DB 后端 / 结果缓存 / 配置：本实例独占，**不回落进程级单例**
//
// 未注册的后端在翻译时会报 "xxx translator not registered"，未注册的枚举按"枚举不存在"处理；
// 任何情况下都不会读到默认实例的注册结果。
//
// 配置在构造时做结构化复制（字段、slice、map 一层），因此调用方之后修改自己的 *Config
// 不影响本实例；接口对象（CustomCache / 插件 / 翻译器）按引用共享，其并发安全由调用方负责。
func NewIsolatedManager(options ManagerOptions) (*DictManager, error) {
	if err := validateConfig(options.Config); err != nil {
		return nil, err
	}
	dm := NewDictManager()
	dm.rt = &managerRuntime{mode: modeIsolated}
	initialCfg := cloneConfig(options.Config)
	dm.state.Store(&runtimeState{epoch: 1, cfg: initialCfg, policy: policyOf(initialCfg.Cache)})

	// 枚举与三类后端全部新建：Isolated 不存在指向全局的引用。
	dm.enums = &EnumTranslator{}
	for i := range dm.lookups {
		dm.lookups[i] = newLookupManager([lookupKindCount]string{"db", "dictTable", "dictTableTwo"}[i], nil)
	}
	return dm, nil
}

// SetConfig 设置本实例的配置（实例方法）。
//
//   - Isolated：先按构造期同一套规则校验，通过后结构化复制并替换；失败时当前配置不变。
//   - Legacy：目标与包级 SetConfig 相同（影响所有 Legacy 实例），但入口规则更严——会先校验并复制。
//
// 传入 nil 表示恢复默认配置。错误一律包装 ErrInvalidConfig，可用 errors.Is 判定。
func (dm *DictManager) SetConfig(config *Config) error {
	if err := validateConfig(config); err != nil {
		return err
	}
	if !dm.ready() {
		return fmt.Errorf("%w: manager is not initialized (use NewDictManager or NewIsolatedManager)", ErrInvalidConfig)
	}
	if dm.rt.mode == modeIsolated {
		// 一代一个不可变快照：配置与本代缓存策略一起发布，随后用**同一代**策略
		// 轮换三类后端缓存。所有发布都在 stateMu 下串行，读者无锁只看到整代状态；
		// 临界区内不执行数据库查询 / 缓存接口 / 用户回调。
		dm.stateMu.Lock()
		defer dm.stateMu.Unlock()
		dm.publishStateLocked(cloneConfig(config), dm.rebuildCachesLocked)
		return nil
	}
	// Legacy：与包级 SetConfig 等价（但先校验+复制）。包级 SetConfig 保持历史契约不变。
	SetConfig(cloneConfig(config))
	return nil
}

// GetConfig 返回本实例读取的配置，**两种模式下都是结构化副本**：
// 修改返回值不会影响运行时，也不会影响全局配置。
//
// 对比：包级 GetConfig 保持历史引用语义（返回全局快照，调用方不得就地修改）。
// 新接口不继承旧接口的别名风险。
func (dm *DictManager) GetConfig() *Config {
	return cloneConfig(dm.config())
}
