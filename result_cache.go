package dict

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

// ---------------------------------------------------------------------------
// 结果缓存：默认复用 MemoryCache，也可使用 CustomCache。
// 全局 Cache.Enabled 和 EnableXCache 必须同时启用；两种存储均使用 Cache.TTL。
// ---------------------------------------------------------------------------

type resultCache struct {
	name       string // 前缀，三类缓存共用一个 CustomCache 时不撞 key
	enabled    *atomic.Bool
	cfg        func() *Config // 所属实例的配置视图（与后端快照同代）
	mu         sync.Mutex
	memory     Cache
	maxEntries int
	ttl        int
}

func newResultCache(name string, enabled *atomic.Bool, cfg func() *Config) *resultCache {
	// 独立命名空间也隔离共享 CustomCache 中其他进程 / 注册代次的结果。
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		panic(fmt.Errorf("dict: initialize result cache namespace: %w", err))
	}
	if cfg == nil {
		cfg = func() *Config { return configValue.Load() }
	}
	return &resultCache{name: name + ":" + hex.EncodeToString(nonce[:]), enabled: enabled, cfg: cfg}
}
func (c *resultCache) storage() (Cache, int) {
	cfg := c.cfg().Cache
	if !c.enabled.Load() || !cfg.Enabled {
		return nil, 0
	}
	if cfg.CustomCache != nil {
		return cfg.CustomCache, cfg.TTL
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.memory == nil || c.maxEntries != cfg.MaxEntries || c.ttl != cfg.TTL {
		c.memory = NewMemoryCache(cfg.MaxEntries)
		c.maxEntries, c.ttl = cfg.MaxEntries, cfg.TTL
	}
	return c.memory, cfg.TTL
}
func (c *resultCache) get(key string) (string, bool) {
	if cache, _ := c.storage(); cache != nil {
		return cache.Get(c.name + ":" + key)
	}
	return "", false
}
func (c *resultCache) set(key, value string) {
	if value == "" {
		return
	}
	if cache, ttl := c.storage(); cache != nil {
		_ = cache.Set(c.name+":"+key, value, ttl)
	}
}

// cacheGroup 用长度前缀编码任意分量，避免分隔符与用户数据歧义。
func cacheGroup(parts []string) string {
	var key strings.Builder
	for _, part := range parts {
		key.WriteString(strconv.Itoa(len(part)))
		key.WriteByte(':')
		key.WriteString(part)
	}
	return key.String()
}
