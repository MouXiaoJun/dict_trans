package dict

import (
	"reflect"
	"strconv"
	"strings"
	"testing"
)

// db 标签两种写法（"t:k:v" / "table=t,key=k,value=v"）的解析器不能 panic，
// 三段齐全时必须返回翻译器，缺任一段必须返回 nil
func FuzzParseDBTag(f *testing.F) {
	for _, seed := range []string{
		"", "user:id:name", "table=user,key=id,value=name", "table=user,key=id",
		"a:b", "a:b:c:d", "table=,key=,value=", ":::", "table=t,key=k,value=v,extra=x", "t:k:v=1",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, tag string) {
		tr := parseDBTag(tag)
		if tr == nil {
			return
		}
		lt, ok := tr.(*lookupTranslator)
		if !ok {
			t.Fatalf("parseDBTag 应返回 *lookupTranslator，得到 %T", tr)
		}
		if len(lt.parts) != 3 || lt.parts[0] == "" || lt.parts[1] == "" || lt.parts[2] == "" {
			t.Fatalf("三段应齐全: tag=%q -> %q", tag, lt.parts)
		}
	})
}

// 脱敏：任意输入都不能 panic；已知格式必须把"内容"改掉（不能原样返回），且必须幂等。
//
// 注意不能直接断言"输出 != 输入"——输入里本来就可能带 '*'（例如 "0*" 用 name 格式
// 得到的结果就是 "0*"），那不是泄露。这里改用同长度的 A 串作为内容探针：
// 已知格式对任意非空内容都必须至少改动一个字符。
func FuzzMask(f *testing.F) {
	for _, seed := range []string{"", "张", "张三", "13800138000", "a@b.com", "ABC", "110101199001011234"} {
		f.Add(seed, "phone")
		f.Add(seed, "name")
		f.Add(seed, "3,4")
	}
	f.Fuzz(func(t *testing.T, value, format string) {
		// "" 与 "-" 是文档化的"不脱敏"写法，不算泄露
		if format == "" || format == "-" {
			return
		}
		apply := func(s string) (string, error) {
			typ := reflect.StructOf([]reflect.StructField{{
				Name: "Field",
				Type: reflect.TypeOf(""),
				Tag:  reflect.StructTag("mask:" + strconv.Quote(format)),
			}})
			v := reflect.New(typ)
			v.Elem().Field(0).SetString(s)
			err := Mask(v.Interface())
			return v.Elem().Field(0).String(), err
		}

		// 1) 不能 panic，且幂等
		once, err1 := apply(value)
		if err1 == nil {
			twice, err2 := apply(once)
			if err2 != nil {
				t.Fatalf("mask is not idempotent for format %q: %v", format, err2)
			}
			if twice != once {
				t.Fatalf("mask not idempotent for %q: %q -> %q -> %q", format, value, once, twice)
			}
		}

		// 2) 已知格式不能把非空内容原样留下
		if err1 != nil {
			// 未注册格式 / 非法 "n,m"：只要求报错而不是静默通过
			return
		}
		n := len([]rune(value))
		if n == 0 {
			return
		}
		if n > 32 {
			n = 32
		}
		probe := strings.Repeat("A", n)
		got, err := apply(probe)
		if err != nil {
			t.Fatalf("format %q rejected a plain A-string: %v", format, err)
		}
		if got == probe {
			t.Fatalf("format %q left the content untouched: %q", format, probe)
		}
	})
}
