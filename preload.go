package dict

import (
	"sync"
)

// PreloadManager 预加载管理器。
//
// 并发语义（v1.3.4 起明确）：
//   - loader 在**锁外**执行，因此同一 dictType 的并发 Preload 不再是串行；
//     以**完成顺序**为准——后完成的结果覆盖先完成的结果（成功才发布）。
//   - 加载失败不改变已有快照：失败时保留上一次成功加载的数据。
//   - Clear 只清空当前快照，**不取消**在途加载；在途加载完成后仍可能写入结果。
//
// 需要"最新一次成功加载生效"之外的语义（例如版本号、取消、定时刷新）不在本类型职责内。
type PreloadManager struct {
	preloaded map[string]map[string]string
	mutex     sync.RWMutex
}

// NewPreloadManager 创建预加载管理器
func NewPreloadManager() *PreloadManager {
	return &PreloadManager{
		preloaded: make(map[string]map[string]string),
	}
}

// Preload 预加载字典：成功则用返回结果覆盖该 dictType 的快照，失败保留原快照。
//
// loader 在锁外执行：它通常是数据库查询，持锁调用既拉长锁持有时间，
// 也可能在 loader 内部回调本结构体时自死锁。并发的同 dictType 加载按完成顺序覆盖。
func (p *PreloadManager) Preload(dictType string, loader func() (map[string]string, error)) error {
	data, err := loader()
	if err != nil {
		return err
	}

	p.mutex.Lock()
	defer p.mutex.Unlock()
	p.preloaded[dictType] = data
	return nil
}

// publish 直接发布一份已加载好的快照（不调用 loader，由调用方负责数据所有权）。
func (p *PreloadManager) publish(dictType string, data map[string]string) {
	p.mutex.Lock()
	defer p.mutex.Unlock()
	p.preloaded[dictType] = data
}

// Get 获取预加载的数据
func (p *PreloadManager) Get(dictType, key string) (string, bool) {
	p.mutex.RLock()
	defer p.mutex.RUnlock()

	if dict, ok := p.preloaded[dictType]; ok {
		if value, ok := dict[key]; ok {
			return value, true
		}
	}
	return "", false
}

// Clear 清空预加载数据（不取消在途加载；在途加载完成后仍可能写入新结果）
func (p *PreloadManager) Clear() {
	p.mutex.Lock()
	defer p.mutex.Unlock()
	p.preloaded = make(map[string]map[string]string)
}
