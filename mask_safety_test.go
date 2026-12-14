package dict

import (
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func TestMaskRetainCountOverflow(t *testing.T) {
	max := strconv.Itoa(int(^uint(0) >> 1))
	for _, format := range []string{max + ",1", "1," + max, max + "," + max, "1,1"} {
		t.Run(format, func(t *testing.T) {
			typ := reflect.StructOf([]reflect.StructField{{
				Name: "Secret", Type: reflect.TypeOf(""), Tag: reflect.StructTag("mask:" + strconv.Quote(format)),
			}})
			v := reflect.New(typ)
			v.Elem().Field(0).SetString("中文")
			if err := Mask(v.Interface()); err != nil {
				t.Fatal(err)
			}
			if got := v.Elem().Field(0).String(); got != "**" {
				t.Fatalf("Secret = %q, want **", got)
			}
		})
	}
}

func TestMaskCyclicAndSharedNodes(t *testing.T) {
	calls := 0
	RegisterMaskFormat("cycle-once", func(s string) string {
		calls++
		if calls > 4 {
			panic("the same object was visited repeatedly")
		}
		return s + "!"
	})
	type part struct {
		Secret string `mask:"cycle-once"`
	}
	type node struct {
		Part   part
		Secret string `mask:"cycle-once"`
		Next   *node
		Items  []*node
		Skip   *node `mask:"-"`
	}
	root := &node{Part: part{Secret: "a"}, Secret: "b"}
	child := &node{Part: part{Secret: "c"}, Secret: "d", Next: root}
	root.Next = root
	root.Items = []*node{child, child, nil}
	root.Skip = &node{Secret: "untouched"}
	defer func() {
		if p := recover(); p != nil {
			t.Fatalf("Mask did not terminate safely: %v", p)
		}
	}()
	if err := Mask(root); err != nil {
		t.Fatal(err)
	}
	if calls != 4 || root.Part.Secret != "a!" || root.Secret != "b!" ||
		child.Part.Secret != "c!" || child.Secret != "d!" || root.Skip.Secret != "untouched" {
		t.Fatalf("calls=%d, root=%+v, child=%+v", calls, root, child)
	}
}

func TestMaskDeepPointers(t *testing.T) {
	type child struct {
		Secret string `mask:"*"`
	}
	p := &child{Secret: "secret"}
	pp := &p
	v := struct{ Child ***child }{Child: &pp}
	if err := Mask(&v); err != nil {
		t.Fatal(err)
	}
	if p.Secret != "******" {
		t.Fatalf("Secret = %q", p.Secret)
	}
}

func TestMaskInterfaceFields(t *testing.T) {
	type child struct {
		Secret string `mask:"*"`
	}
	for _, value := range []any{nil, "plain", &child{Secret: "secret"}} {
		v := struct {
			Extra   any
			Skipped any `mask:"-"`
			Items   []any
			Secret  string `mask:"*"`
		}{Extra: value, Skipped: value, Items: []any{value}, Secret: "secret"}
		if err := Mask(&v); err != nil {
			t.Fatal(err)
		}
		if v.Secret != "******" {
			t.Fatalf("Secret = %q", v.Secret)
		}
		if c, ok := value.(*child); ok && c.Secret != "secret" {
			t.Fatal("interface fields should remain outside static traversal")
		}
	}
}

// 单字符姓名旧版本原样返回，等于泄露；必须掩掉
func TestMaskNameSingleRune(t *testing.T) {
	for _, in := range []string{"张", "A", "8"} {
		if got := maskName(in); got != "*" {
			t.Fatalf("maskName(%q) = %q, want *", in, got)
		}
	}
	if got := maskName(""); got != "" {
		t.Fatalf("maskName(\"\") = %q, want empty", got)
	}
}

// *string 字段带 mask 格式时必须脱敏（旧版本只处理 Kind()==String，指针被静默跳过）
func TestMaskStringPointer(t *testing.T) {
	type Req struct {
		Phone *string `mask:"phone"`
		Alias *string `mask:"name"`
	}
	phone := "13800138000"
	alias := "张"
	r := Req{Phone: &phone, Alias: &alias}
	if err := Mask(&r); err != nil {
		t.Fatal(err)
	}
	if phone != "138****8000" {
		t.Fatalf("*string phone = %q, want 138****8000", phone)
	}
	if *r.Alias != "*" {
		t.Fatalf("*string alias = %q, want *", *r.Alias)
	}
}

// nil 的 *string 没有明文可脱敏：不报错，也不能 panic
func TestMaskNilStringPointer(t *testing.T) {
	type Req struct {
		Phone *string `mask:"phone"`
	}
	r := Req{}
	if err := Mask(&r); err != nil {
		t.Fatalf("nil *string should be skipped, got %v", err)
	}
}

// 别名类型（type Phone string）仍走 SetString，必须脱敏
func TestMaskNamedStringType(t *testing.T) {
	type Phone string
	type Req struct {
		P Phone `mask:"phone"`
	}
	r := Req{P: "13800138000"}
	if err := Mask(&r); err != nil {
		t.Fatal(err)
	}
	if r.P != "138****8000" {
		t.Fatalf("named string type = %q", r.P)
	}
}

// 未注册格式：报错，且错误必须点名字段，避免调用方忽略后以为已脱敏
func TestMaskUnknownFormatNamesField(t *testing.T) {
	type Req struct {
		Secret string `mask:"no-such-format"`
	}
	r := Req{Secret: "plain"}
	err := Mask(&r)
	if err == nil || !strings.Contains(err.Error(), "no-such-format") || !strings.Contains(err.Error(), "Secret") {
		t.Fatalf("want error naming field and format, got %v", err)
	}
	if r.Secret != "plain" {
		t.Fatalf("value should stay untouched when the format is unknown, got %q", r.Secret)
	}
}

// 接口字段带 mask 格式：装的是字符串时无法就地改写，必须报错而不是 panic 或静默放过
func TestMaskInterfaceFieldIsError(t *testing.T) {
	type Req struct {
		Any any `mask:"phone"`
	}
	r := Req{Any: "13800138000"}
	err := Mask(&r)
	if err == nil || !strings.Contains(err.Error(), "Any") {
		t.Fatalf("interface field should yield an error naming the field, got %v", err)
	}
	// nil 接口没有明文可脱敏：不报错
	if err := Mask(&Req{}); err != nil {
		t.Fatalf("nil interface should be skipped, got %v", err)
	}
}
