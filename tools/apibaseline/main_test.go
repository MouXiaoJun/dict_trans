package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// surfaceOf 把若干文件写进临时目录并返回基线行，用于正/反向检测测试。
func surfaceOf(t *testing.T, files map[string]string) []string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	lines, err := surface(dir)
	if err != nil {
		t.Fatalf("surface: %v", err)
	}
	return lines
}

func joined(lines []string) string { return strings.Join(lines, "\n") }

// diff 返回 before/after 的差异描述，空字符串表示无差异。
func diffOf(before, after []string) string {
	b := map[string]bool{}
	for _, l := range before {
		b[l] = true
	}
	a := map[string]bool{}
	for _, l := range after {
		a[l] = true
	}
	var sb strings.Builder
	for l := range a {
		if !b[l] {
			sb.WriteString("+ " + l + "\n")
		}
	}
	for l := range b {
		if !a[l] {
			sb.WriteString("- " + l + "\n")
		}
	}
	return sb.String()
}

// 泛型约束变化必须被检出（any → comparable）。
func TestDetectsGenericConstraintChange(t *testing.T) {
	before := surfaceOf(t, map[string]string{"a.go": `package p

func F[T any](v *T) error { return nil }
`})
	after := surfaceOf(t, map[string]string{"a.go": `package p

func F[T comparable](v *T) error { return nil }
`})
	if d := diffOf(before, after); d == "" {
		t.Fatal("泛型约束 any → comparable 未被检出")
	}
	// 约束本身要出现在输出里
	if !strings.Contains(joined(after), "[T comparable]") {
		t.Fatalf("输出未包含约束: %v", after)
	}
}

// 值接收者 → 指针接收者是破坏性变更，必须被检出。
func TestDetectsReceiverChange(t *testing.T) {
	before := surfaceOf(t, map[string]string{"a.go": `package p

type T struct{}

func (t T) M() {}
`})
	after := surfaceOf(t, map[string]string{"a.go": `package p

type T struct{}

func (t *T) M() {}
`})
	if d := diffOf(before, after); d == "" {
		t.Fatal("接收者从值改指针未被检出")
	}
	if !strings.Contains(joined(before), "method (T).M()") || !strings.Contains(joined(after), "method (*T).M()") {
		t.Fatalf("接收者标注不正确: before=%v after=%v", before, after)
	}
}

// 常量值变化必须被检出（改名之外的另一类 API 变更）。
func TestDetectsConstValueAndTypeChange(t *testing.T) {
	base := map[string]string{"a.go": `package p

const Limit = 10
`}
	if d := diffOf(surfaceOf(t, base), surfaceOf(t, map[string]string{"a.go": `package p

const Limit = 20
`})); d == "" {
		t.Fatal("常量值 10 → 20 未被检出")
	}
	if d := diffOf(surfaceOf(t, base), surfaceOf(t, map[string]string{"a.go": `package p

const Limit int32 = 10
`})); d == "" {
		t.Fatal("常量类型变化未被检出")
	}
}

// 嵌入接口的继承方法变化必须被检出（不能只看显式方法）。
func TestDetectsEmbeddedInterfaceChange(t *testing.T) {
	before := surfaceOf(t, map[string]string{"a.go": `package p

type Base interface {
	M()
}

type Derived interface {
	Base
	N()
}
`})
	after := surfaceOf(t, map[string]string{"a.go": `package p

type Base interface {
	M()
	Extra()
}

type Derived interface {
	Base
	N()
}
`})
	if d := diffOf(before, after); d == "" {
		t.Fatal("嵌入接口新增方法未被检出")
	}
	if !strings.Contains(joined(after), "embedded Base") || !strings.Contains(joined(after), "Extra()") {
		t.Fatalf("嵌入接口与完整方法集都应输出: %v", after)
	}
}

// 结构体 tag 变化必须被检出。
func TestDetectsStructTagChange(t *testing.T) {
	before := surfaceOf(t, map[string]string{"a.go": "package p\n\ntype T struct {\n\tF string `json:\"f\"`\n}\n"})
	after := surfaceOf(t, map[string]string{"a.go": "package p\n\ntype T struct {\n\tF string `json:\"g\"`\n}\n"})
	if d := diffOf(before, after); d == "" {
		t.Fatal("struct tag 变化未被检出")
	}
}

// 类型别名与定义类型必须可区分。
func TestDetectsAliasVersusDefined(t *testing.T) {
	alias := surfaceOf(t, map[string]string{"a.go": `package p

type A = int
`})
	defined := surfaceOf(t, map[string]string{"a.go": `package p

type A int
`})
	if d := diffOf(alias, defined); d == "" {
		t.Fatal("别名与定义类型未被区分")
	}
	if !strings.Contains(joined(alias), "type A = int") {
		t.Fatalf("别名应带 = 标记: %v", alias)
	}
}

// 不同包的同名类型必须用包路径区分（html/template 与 text/template 都叫 template）。
func TestDistinguishesSameNamedPackages(t *testing.T) {
	lines := surfaceOf(t, map[string]string{"a.go": `package p

import (
	ht "html/template"
	tt "text/template"
)

type T struct {
	A *ht.Template
	B *tt.Template
}
`})
	got := joined(lines)
	if !strings.Contains(got, "html/template.Template") || !strings.Contains(got, "text/template.Template") {
		t.Fatalf("同名包类型未用包路径区分: %v", lines)
	}
}

// 反向：非公开变更不应产生任何差异。
func TestIgnoresUnexportedChanges(t *testing.T) {
	before := surfaceOf(t, map[string]string{"a.go": `package p

type T struct {
	Export string
}

func (t *T) M() {}

func hidden() {}
`})
	after := surfaceOf(t, map[string]string{"a.go": `package p

type T struct {
	Export string
	secret int
}

func (t *T) M() {}

func (t *T) hiddenMethod() {}

func hidden() {}
func anotherHidden() {}
`})
	if d := diffOf(before, after); d != "" {
		t.Fatalf("非公开变更不应出现在基线里:\n%s", d)
	}
}

// 别名的**目标身份**必须可区分：type Alias = A 与 type Alias = B 即使底层相同也不同。
func TestDetectsAliasTargetIdentity(t *testing.T) {
	before := surfaceOf(t, map[string]string{"a.go": `package p

type A int
type B int

type Alias = A
`})
	after := surfaceOf(t, map[string]string{"a.go": `package p

type A int
type B int

type Alias = B
`})
	if d := diffOf(before, after); d == "" {
		t.Fatalf("别名目标 A → B（底层相同）未被检出: %v", before)
	}
	if !strings.Contains(joined(before), "type Alias = A") || !strings.Contains(joined(after), "type Alias = B") {
		t.Fatalf("别名应输出目标身份而非底层类型: before=%v after=%v", before, after)
	}
}

// 别名指向结构体时，同样输出目标身份而不是展开的底层结构。
func TestAliasTargetKeepsNamedIdentity(t *testing.T) {
	lines := surfaceOf(t, map[string]string{"a.go": `package p

type Shape struct {
	W int
}

type Alias = Shape
`})
	got := joined(lines)
	if !strings.Contains(got, "type Alias = Shape") {
		t.Fatalf("别名应输出目标名 Shape: %v", lines)
	}
	if !strings.Contains(got, "type Shape struct { W int }") {
		t.Fatalf("目标类型本身仍应输出其结构: %v", lines)
	}
}
