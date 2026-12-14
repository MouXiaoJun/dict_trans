package dict

import (
	"sync"
)

// PreloadManager 预加载管理器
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

// Preload 预加载字典。
// loader 在锁外执行：它通常是数据库查询，持锁调用既拉长锁持有时间，
// 也可能在 loader 内部回调本结构体时自死锁。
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

// Clear 清空预加载数据
func (p *PreloadManager) Clear() {
	p.mutex.Lock()
	defer p.mutex.Unlock()
	p.preloaded = make(map[string]map[string]string)
}
