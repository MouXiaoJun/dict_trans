package dict

import (
	"sync"
)

// BatchQueryOptimizer 批量查询优化器
// 用于优化数据库查询，将多个查询合并为批量查询
type BatchQueryOptimizer struct {
	pendingQueries map[string][]pendingQuery
	mutex          sync.Mutex
}
type pendingQuery struct {
	key      string
	callback func(string, error)
}

// NewBatchQueryOptimizer 创建批量查询优化器
func NewBatchQueryOptimizer() *BatchQueryOptimizer {
	return &BatchQueryOptimizer{
		pendingQueries: make(map[string][]pendingQuery),
	}
}

// AddQuery 添加查询请求
func (o *BatchQueryOptimizer) AddQuery(queryKey string, key string, callback func(string, error)) {
	o.mutex.Lock()
	defer o.mutex.Unlock()

	if o.pendingQueries[queryKey] == nil {
		o.pendingQueries[queryKey] = make([]pendingQuery, 0)
	}

	o.pendingQueries[queryKey] = append(o.pendingQueries[queryKey], pendingQuery{
		key:      key,
		callback: callback,
	})
}

// ExecuteBatch 执行批量查询
func (o *BatchQueryOptimizer) ExecuteBatch(queryKey string, batchQuery func([]string) (map[string]string, error)) {
	o.mutex.Lock()
	queries := o.pendingQueries[queryKey]
	delete(o.pendingQueries, queryKey)
	o.mutex.Unlock()

	if len(queries) == 0 {
		return
	}

	// 收集所有键
	keys := make([]string, len(queries))
	for i, q := range queries {
		keys[i] = q.key
	}

	// 执行批量查询
	results, err := batchQuery(keys)
	if err != nil {
		// 所有查询都返回错误
		for _, q := range queries {
			q.callback("", err)
		}
		return
	}

	// 分发结果
	for _, q := range queries {
		if value, ok := results[q.key]; ok {
			q.callback(value, nil)
		} else {
			q.callback("", nil)
		}
	}
}
