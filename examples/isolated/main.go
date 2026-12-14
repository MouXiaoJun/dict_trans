// 示例：多租户 / 多数据源场景下的隔离实例（v1.4.0 新增能力）
//
// 运行：cd examples && go run ./isolated
package main

import (
	"context"
	"errors"
	"fmt"

	dict "github.com/MouXiaoJun/dict_trans"
)

// tenantDictTable 是一个最小化的字典表后端。真实项目里换成
// dict.CreateDictTableTranslatorFromDB(db, "sys_dict") 即可。
type tenantDictTable struct {
	name string
	data map[string]string
}

func (t *tenantDictTable) QueryDict(_, key string) (string, error) {
	return t.data[key], nil
}

// 实现 DictTableLoader 后即可被 Framework.Preload 整表加载。
func (t *tenantDictTable) LoadDict(context.Context, string) (map[string]string, error) {
	out := make(map[string]string, len(t.data))
	for k, v := range t.data {
		out[k] = v
	}
	return out, nil
}

type order struct {
	Status     string `dictTable:"order_status" dictField:"StatusName"`
	StatusName string
	Src        string `enum:"src" dictField:"SrcName"`
	SrcName    string
}

func main() {
	// ---- 两个租户：各自一套枚举、后端与配置，互不干扰 ----
	tenantA, err := dict.NewIsolatedManager(dict.ManagerOptions{})
	if err != nil {
		panic(err)
	}
	tenantB, err := dict.NewIsolatedManager(dict.ManagerOptions{})
	if err != nil {
		panic(err)
	}

	must(tenantA.RegisterEnum("src", map[string]string{"app": "App 下单"}))
	must(tenantB.RegisterEnum("src", map[string]string{"app": "小程序下单"}))

	must(tenantA.RegisterDictTableTranslator(&tenantDictTable{
		name: "A",
		data: map[string]string{"1": "待支付(A)", "2": "已支付(A)"},
	}))
	must(tenantB.RegisterDictTableTranslator(&tenantDictTable{
		name: "B",
		data: map[string]string{"1": "待支付(B)", "2": "已支付(B)"},
	}))

	// 配置也按实例隔离：B 关掉结果缓存，A 保持开启
	bCfg := tenantB.GetConfig()
	bCfg.Cache.Enabled = false
	must(tenantB.SetConfig(bCfg))

	a := &order{Status: "2", Src: "app"}
	b := &order{Status: "2", Src: "app"}
	must(tenantA.Translate(a))
	must(tenantB.Translate(b))
	fmt.Printf("租户 A: %s / %s\n", a.StatusName, a.SrcName)
	fmt.Printf("租户 B: %s / %s\n", b.StatusName, b.SrcName)

	// ---- 包级注册不会污染隔离实例 ----
	dict.RegisterEnum("src", map[string]string{"app": "全局枚举"})
	again := &order{Status: "1", Src: "app"}
	must(tenantA.Translate(again))
	fmt.Printf("包级 RegisterEnum 之后，租户 A 仍是: %s（枚举未被污染）\n", again.SrcName)

	// ---- 用 Framework 组合隔离实例：预加载 + 指标 ----
	fw, err := dict.NewFrameworkWithManager(tenantA)
	if err != nil {
		panic(err)
	}
	must(fw.Preload("order_status"))
	if v, ok := fw.Preloaded("order_status", "1"); ok {
		fmt.Printf("预加载快照: 1 -> %s\n", v)
	}
	if err := fw.Translate(&order{Status: "1", Src: "app"}); err != nil {
		panic(err)
	}
	fmt.Printf("Framework 指标: 调用 %d 次\n", fw.GetMetrics()["translate"].Count)

	// ---- 迁移检查清单：nil / 未初始化的 manager 会被明确拒绝 ----
	if _, err := dict.NewFrameworkWithManager(nil); err != nil {
		fmt.Printf("拒绝 nil manager（不回落 Legacy）: %v\n", errors.Unwrap(err))
	}
	var zero dict.DictManager
	if _, err := dict.NewFrameworkWithManager(&zero); err != nil {
		fmt.Printf("拒绝未初始化 manager: %v\n", errors.Unwrap(err))
	}
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}
