// 并发 soak：翻译 / 配置更新 / 后端注册 / 缓存失效 交叉运行。
// 默认跳过，通过环境变量开启（CI 的专用 job 里跑 5 分钟）：
//
//	DICT_TRANS_SOAK=5m go test -race -run TestSoak ./tests/audit/ -timeout 15m
package audit

import (
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	dict "github.com/MouXiaoJun/dict_trans"
)

func getenv(k string) string { return os.Getenv(k) }

func TestSoak(t *testing.T) {
	dur := 0 * time.Second
	if v := getenv("DICT_TRANS_SOAK"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			t.Fatalf("DICT_TRANS_SOAK 解析失败: %v", err)
		}
		dur = d
	}
	if dur <= 0 {
		t.Skip("未设置 DICT_TRANS_SOAK，跳过 soak")
	}

	be := newCtl(map[string]map[string]string{"p2_gen2": {"1": "值"}})
	m, err := dict.NewIsolatedManager(dict.ManagerOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.RegisterDictTableTranslator(be); err != nil {
		t.Fatal(err)
	}
	m.RegisterDict("soak_status", map[string]string{"1": "启用"})

	var iterations, errs int64
	var wg sync.WaitGroup
	stop := make(chan struct{})

	work := func(fn func()) {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			fn()
		}
	}

	const workers = 8
	wg.Add(workers + 3)
	for i := 0; i < workers; i++ {
		go work(func() {
			type row struct {
				Sex        string `dictTable:"p2_gen2" dictField:"SexName"`
				SexName    string
				Status     string `dict:"soak_status" dictField:"StatusName"`
				StatusName string
			}
			r := &row{Sex: "1", Status: "1"}
			if err := m.Translate(r); err != nil {
				atomic.AddInt64(&errs, 1)
			}
			atomic.AddInt64(&iterations, 1)
		})
	}
	go work(func() { // 配置更新
		c := m.GetConfig()
		c.Cache.TTL = 5
		if err := m.SetConfig(c); err != nil {
			atomic.AddInt64(&errs, 1)
		}
		c.Cache.TTL = 30
		_ = m.SetConfig(c)
	})
	go work(func() { // 后端重新注册
		if err := m.RegisterDictTableTranslator(be); err != nil {
			atomic.AddInt64(&errs, 1)
		}
	})
	go work(func() { // 缓存失效 + 包级注册（Legacy 侧干扰）
		m.ClearDictTableCache()
		dict.RegisterDict("soak_status", map[string]string{"1": "启用"})
	})

	time.Sleep(dur)
	close(stop)
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("soak 退出超时（可能有 goroutine 泄漏或死锁）")
	}

	if errs != 0 {
		t.Fatalf("soak 期间出现 %d 次错误（示例见上）", errs)
	}
	t.Logf("soak 完成：duration=%s iterations=%d errors=0", dur, iterations)
	if iterations == 0 {
		t.Fatal("soak 未产生任何迭代")
	}
}
