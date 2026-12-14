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
	cfg        func() *Config // 本代次的**策略来源**：Legacy 为全局动态读取，Isolated 为冻结快照
	frozen     *cachePolicy   // 非 nil 表示策略已冻结（Isolated 的每个代次）
	mu         sync.Mutex
	memory     Cache
	maxEntries int
	ttl        int
}

// cachePolicy 一代缓存使用的不可变策略快照（存储对象 / TTL / 容量 / 开关）。
type cachePolicy struct {
	enabled    bool
	ttl        int
	maxEntries int
	custom     Cache
}

func policyOf(c CacheConfig) *cachePolicy {
	return &cachePolicy{enabled: c.Enabled, ttl: c.TTL, maxEntries: c.MaxEntries, custom: c.CustomCache}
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

// newFrozenResultCache 用**已冻结的策略快照**创建一代缓存：此后不再读取任何配置，
// 因此在途请求即使跨越 SetConfig，也只会用旧存储与旧 TTL。
func newFrozenResultCache(name string, enabled *atomic.Bool, p *cachePolicy) *resultCache {
	c := newResultCache(name, enabled, nil)
	c.frozen = p
	return c
}
func (c *resultCache) storage() (Cache, int) {
	var p *cachePolicy
	if c.frozen != nil {
		p = c.frozen // Isolated：本代次冻结策略，绝不读取后续配置
	} else {
		p = policyOf(c.cfg().Cache) // Legacy：保持历史动态读取语义
	}
	if !c.enabled.Load() || !p.enabled {
		return nil, 0
	}
	if p.custom != nil {
		return p.custom, p.ttl
	}
	if c.frozen != nil {
		// 冻结策略下内存缓存随代次创建一次，无需比较配置
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.memory == nil || c.maxEntries != p.maxEntries {
			c.memory = NewMemoryCache(p.maxEntries)
			c.maxEntries = p.maxEntries
		}
		return c.memory, p.ttl
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.memory == nil || c.maxEntries != p.maxEntries || c.ttl != p.ttl {
		c.memory = NewMemoryCache(p.maxEntries)
		c.maxEntries, c.ttl = p.maxEntries, p.ttl
	}
	return c.memory, p.ttl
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
