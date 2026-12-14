package dict

import (
	"sync"
)

// PerformanceMonitor 性能监控器
type PerformanceMonitor struct {
	metrics map[string]*Metric
	mutex   sync.RWMutex
}
type Metric struct {
	Count      int64
	TotalTime  int64 // 微秒
	MinTime    int64
	MaxTime    int64
	ErrorCount int64
}

// NewPerformanceMonitor 创建性能监控器
func NewPerformanceMonitor() *PerformanceMonitor {
	return &PerformanceMonitor{
		metrics: make(map[string]*Metric),
	}
}

// Record 记录性能指标
func (m *PerformanceMonitor) Record(operation string, duration int64, err error) {
	m.mutex.Lock()
	defer m.mutex.Unlock()

	metric, ok := m.metrics[operation]
	if !ok {
		metric = &Metric{
			MinTime: duration,
			MaxTime: duration,
		}
		m.metrics[operation] = metric
	}

	metric.Count++
	metric.TotalTime += duration
	if duration < metric.MinTime {
		metric.MinTime = duration
	}
	if duration > metric.MaxTime {
		metric.MaxTime = duration
	}
	if err != nil {
		metric.ErrorCount++
	}
}

// GetMetrics 获取性能指标
func (m *PerformanceMonitor) GetMetrics() map[string]*Metric {
	m.mutex.RLock()
	defer m.mutex.RUnlock()

	result := make(map[string]*Metric)
	for k, v := range m.metrics {
		result[k] = &Metric{
			Count:      v.Count,
			TotalTime:  v.TotalTime,
			MinTime:    v.MinTime,
			MaxTime:    v.MaxTime,
			ErrorCount: v.ErrorCount,
		}
	}
	return result
}

// GetAverageTime 获取平均时间（微秒）
func (m *Metric) GetAverageTime() int64 {
	if m.Count == 0 {
		return 0
	}
	return m.TotalTime / m.Count
}
