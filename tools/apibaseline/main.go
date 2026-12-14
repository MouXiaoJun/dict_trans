// Command apibaseline 打印一个 Go package 的结构化公开 API 基线（stdlib only）。
//
// 用途：v1.4.0 的兼容性验收。它用 go/ast + go/types 做类型检查，输出可机器 diff 的
// 单行条目（函数签名、类型底层、结构体导出字段、接口方法、泛型约束），
// 而不是依赖 go doc 的排版或符号计数。
//
// 用法：
//
//	go run ./tools/apibaseline -dir . > /tmp/api.txt
//	diff -u tools/apibaseline/baseline-v1.3.3.txt /tmp/api.txt
//
// 退出码：0 表示输出成功（不代表与基线一致，diff 由调用方做）。
package main

import (
	"flag"
	"fmt"
	"go/ast"
	"go/build"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

func main() {
	dir := flag.String("dir", ".", "package directory to inspect")
	flag.Parse()

	lines, err := surface(*dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "apibaseline:", err)
		os.Exit(1)
	}
	for _, l := range lines {
		fmt.Println(l)
	}
}

func surface(dir string) ([]string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	bp, err := build.ImportDir(abs, 0) // 0 = 不含测试文件
	if err != nil {
		return nil, err
	}
	fset := token.NewFileSet()
	var files []*ast.File
	for _, name := range bp.GoFiles {
		f, err := parser.ParseFile(fset, filepath.Join(abs, name), nil, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		files = append(files, f)
	}
	conf := types.Config{
		Importer: importer.ForCompiler(fset, "source", nil),
		Error:    func(err error) { fmt.Fprintln(os.Stderr, "typecheck:", err) },
	}
	pkg, err := conf.Check(bp.ImportPath, fset, files, nil)
	if err != nil {
		return nil, err
	}

	qual := func(p *types.Package) string {
		if p == pkg {
			return ""
		}
		return p.Name()
	}
	seen := map[string]bool{}
	var out []string
	add := func(format string, args ...any) {
		s := fmt.Sprintf(format, args...)
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}

	scope := pkg.Scope()
	for _, name := range scope.Names() {
		obj := scope.Lookup(name)
		if !obj.Exported() {
			continue
		}
		switch o := obj.(type) {
		case *types.Const:
			add("const %s %s", o.Name(), types.TypeString(o.Type(), qual))
		case *types.Var:
			add("var %s %s", o.Name(), types.TypeString(o.Type(), qual))
		case *types.Func:
			add("func %s%s", o.Name(), signature(o.Type().(*types.Signature), qual))
		case *types.TypeName:
			addType(o, qual, add)
		}
	}
	sort.Strings(out)
	return out, nil
}

func addType(o *types.TypeName, qual types.Qualifier, add func(string, ...any)) {
	named, ok := o.Type().(*types.Named)
	if !ok { // 别名 / 从其他地方引入
		add("type %s = %s", o.Name(), types.TypeString(o.Type(), qual))
		return
	}
	switch u := named.Underlying().(type) {
	case *types.Struct:
		fields := make([]string, 0, u.NumFields())
		for i := 0; i < u.NumFields(); i++ {
			f := u.Field(i)
			if !f.Exported() {
				continue
			}
			fields = append(fields, fmt.Sprintf("%s %s", f.Name(), types.TypeString(f.Type(), qual)))
		}
		add("type %s struct { %s }", o.Name(), strings.Join(fields, "; "))
	case *types.Interface:
		methods := make([]string, 0, u.NumExplicitMethods())
		for i := 0; i < u.NumExplicitMethods(); i++ {
			m := u.ExplicitMethod(i)
			methods = append(methods, m.Name()+signature(m.Type().(*types.Signature), qual))
		}
		add("type %s interface { %s }", o.Name(), strings.Join(methods, "; "))
	default:
		add("type %s %s", o.Name(), types.TypeString(named.Underlying(), qual))
	}

	mset := types.NewMethodSet(types.NewPointer(named))
	names := make([]string, 0, mset.Len())
	sigs := map[string]*types.Signature{}
	for i := 0; i < mset.Len(); i++ {
		sel := mset.At(i)
		if !sel.Obj().Exported() {
			continue
		}
		names = append(names, sel.Obj().Name())
		sigs[sel.Obj().Name()] = sel.Obj().Type().(*types.Signature)
	}
	sort.Strings(names)
	for _, n := range names {
		add("method %s.%s%s", o.Name(), n, signature(sigs[n], qual))
	}
}

func signature(sig *types.Signature, qual types.Qualifier) string {
	var b strings.Builder
	b.WriteString("(")
	for i := 0; i < sig.Params().Len(); i++ {
		if i > 0 {
			b.WriteString(", ")
		}
		p := sig.Params().At(i)
		if sig.Variadic() && i == sig.Params().Len()-1 {
			b.WriteString("...")
			b.WriteString(types.TypeString(p.Type().(*types.Slice).Elem(), qual))
			continue
		}
		b.WriteString(types.TypeString(p.Type(), qual))
	}
	b.WriteString(")")
	if r := sig.Results(); r.Len() > 0 {
		b.WriteString(" ")
		if r.Len() > 1 {
			b.WriteString("(")
		}
		for i := 0; i < r.Len(); i++ {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(types.TypeString(r.At(i).Type(), qual))
		}
		if r.Len() > 1 {
			b.WriteString(")")
		}
	}
	return b.String()
}
