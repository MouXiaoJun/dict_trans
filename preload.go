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

// Preload 预加载字典
func (p *PreloadManager) Preload(dictType string, loader func() (map[string]string, error)) error {
	p.mutex.Lock()
	defer p.mutex.Unlock()

	data, err := loader()
	if err != nil {
		return err
	}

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
