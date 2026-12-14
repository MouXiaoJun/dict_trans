// Command apibaseline 打印一个 Go package 的结构化公开 API 基线（只用标准库）。
//
// 用途：v1.4.0 的兼容性验收。它用 go/ast + go/types 做类型检查，输出可机器 diff 的
// 单行条目，覆盖：
//
//	func        参数/返回值（含变参）、泛型约束
//	type        别名 vs 定义类型、底层类型、泛型约束
//	struct      导出字段（含 struct tag）与字段类型
//	interface   嵌入的接口 + 完整方法集（不只显式方法）
//	method      值接收者与指针接收者分别标注
//	const/var   类型；常量额外输出值
//
// 类型身份用**包路径**限定（如 *database/sql.DB），避免不同包的同名类型被混为一谈。
//
// 关于别名：go/types 的 (*TypeName).IsAlias 自 Go 1.9 起可用；types.Alias 节点是 Go 1.22
// 才引入的（1.23 起默认启用）。因此这里用 IsAlias 判定别名，再借 AST 取右值类型，
// 从而输出 "type Alias = A" 的**目标身份**（而不是底层类型），A/B 底层相同也能区分。
//
// 用法：
//
//	go run ./tools/apibaseline -dir . > /tmp/api.txt
//	diff -u tools/apibaseline/baseline-v1.3.3.txt /tmp/api.txt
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
	"strconv"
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

// surface 返回按字典序排序、去重的 API 描述行。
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
	files := make([]*ast.File, 0, len(bp.GoFiles))
	for _, name := range bp.GoFiles {
		f, err := parser.ParseFile(fset, filepath.Join(abs, name), nil, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		files = append(files, f)
	}
	info := &types.Info{
		Defs:  map[*ast.Ident]types.Object{},
		Types: map[ast.Expr]types.TypeAndValue{},
	}
	conf := types.Config{
		Importer: importer.ForCompiler(fset, "source", nil),
		Error:    func(err error) { fmt.Fprintln(os.Stderr, "typecheck:", err) },
	}
	pkg, err := conf.Check(bp.ImportPath, fset, files, info)
	if err != nil {
		return nil, err
	}
	// 别名的右值类型：IsAlias 能判定"是别名"，但目标身份要从 AST+Info 取。
	aliasRHS := map[*types.TypeName]types.Type{}
	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			ts, ok := n.(*ast.TypeSpec)
			if !ok || !ts.Assign.IsValid() { // 只看 "type X = Y"
				return true
			}
			obj, ok := info.Defs[ts.Name].(*types.TypeName)
			if !ok {
				return true
			}
			if tv, ok := info.Types[ts.Type]; ok {
				aliasRHS[obj] = tv.Type
			}
			return true
		})
	}
	return describe(pkg, aliasRHS), nil
}

// describe 把类型检查结果转成排序后的描述行。
func describe(pkg *types.Package, aliasRHS map[*types.TypeName]types.Type) []string {
	q := qualifier(pkg)
	seen := map[string]bool{}
	var out []string
	add := func(format string, args ...any) {
		s := fmt.Sprintf(format, args...)
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}

	for _, name := range pkg.Scope().Names() {
		obj := pkg.Scope().Lookup(name)
		if !obj.Exported() {
			continue
		}
		switch o := obj.(type) {
		case *types.Const:
			// 常量值也纳入基线：改值不改名同样是 API 变更
			add("const %s %s = %s", o.Name(), types.TypeString(o.Type(), q), o.Val().ExactString())
		case *types.Var:
			add("var %s %s", o.Name(), types.TypeString(o.Type(), q))
		case *types.Func:
			add("func %s%s", o.Name(), signature(o.Type().(*types.Signature), q, true))
		case *types.TypeName:
			describeType(o, aliasRHS, q, add)
		}
	}
	sort.Strings(out)
	return out
}

func describeType(o *types.TypeName, aliasRHS map[*types.TypeName]types.Type, q types.Qualifier, add func(string, ...any)) {
	if o.IsAlias() {
		// 输出别名**目标身份**：type A = X 与 type A = Y 即使底层相同也必须可区分。
		target := aliasRHS[o]
		if target == nil { // Info 缺失时退回别名自身类型（不会更差）
			target = o.Type()
		}
		add("type %s = %s", o.Name(), types.TypeString(target, q))
		return
	}
	named := o.Type().(*types.Named)

	if tp := named.TypeParams(); tp != nil && tp.Len() > 0 {
		add("type %s%s %s", o.Name(), typeParams(tp, q), types.TypeString(named.Underlying(), q))
		describeMembers(o, named, q, add)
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
			tag := u.Tag(i)
			if tag != "" {
				fields = append(fields, fmt.Sprintf("%s %s %s", f.Name(), types.TypeString(f.Type(), q), strconv.Quote(tag)))
				continue
			}
			fields = append(fields, fmt.Sprintf("%s %s", f.Name(), types.TypeString(f.Type(), q)))
		}
		add("type %s struct { %s }", o.Name(), strings.Join(fields, "; "))
	case *types.Interface:
		add("type %s interface { %s }", o.Name(), strings.Join(interfaceParts(u, q), "; "))
	default:
		add("type %s %s", o.Name(), types.TypeString(named.Underlying(), q))
	}
	describeMembers(o, named, q, add)
}

// describeMembers 输出方法集：值接收者与指针接收者分别标注，
// 这样"把方法从值接收者改成指针接收者"这类破坏性变更不会被漏报。
func describeMembers(o *types.TypeName, named *types.Named, q types.Qualifier, add func(string, ...any)) {
	valueSet := map[string]bool{}
	vs := types.NewMethodSet(named)
	for i := 0; i < vs.Len(); i++ {
		if sel := vs.At(i); sel.Obj().Exported() {
			valueSet[sel.Obj().Name()] = true
		}
	}
	pointerSet := map[string]*types.Signature{}
	ps := types.NewMethodSet(types.NewPointer(named))
	for i := 0; i < ps.Len(); i++ {
		sel := ps.At(i)
		if !sel.Obj().Exported() {
			continue
		}
		pointerSet[sel.Obj().Name()] = sel.Obj().Type().(*types.Signature)
	}
	names := make([]string, 0, len(pointerSet))
	for n := range pointerSet {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		recv := "(*" + o.Name() + ")"
		if valueSet[n] {
			recv = "(" + o.Name() + ")"
		}
		add("method %s.%s%s", recv, n, signature(pointerSet[n], q, false))
	}
}

// interfaceParts 输出嵌入接口（保持顺序）与**完整方法集**（含继承来的方法），
// 避免"只比显式方法"导致嵌入接口变化漏报。
func interfaceParts(u *types.Interface, q types.Qualifier) []string {
	parts := make([]string, 0, u.NumEmbeddeds()+u.NumMethods())
	for i := 0; i < u.NumEmbeddeds(); i++ {
		parts = append(parts, "embedded "+types.TypeString(u.EmbeddedType(i), q))
	}
	methods := make([]string, 0, u.NumMethods())
	for i := 0; i < u.NumMethods(); i++ {
		m := u.Method(i)
		if !m.Exported() {
			continue
		}
		methods = append(methods, m.Name()+signature(m.Type().(*types.Signature), q, false))
	}
	sort.Strings(methods)
	return append(parts, methods...)
}

// typeParams 输出泛型参数及其约束（constraint 变化必须可检出）。
func typeParams(tp *types.TypeParamList, q types.Qualifier) string {
	if tp == nil || tp.Len() == 0 {
		return ""
	}
	parts := make([]string, 0, tp.Len())
	for i := 0; i < tp.Len(); i++ {
		p := tp.At(i)
		parts = append(parts, p.Obj().Name()+" "+types.TypeString(p.Constraint(), q))
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

// signature 输出参数与返回值；nameParams=true 时附带泛型参数（函数声明用）。
func signature(sig *types.Signature, q types.Qualifier, nameParams bool) string {
	var b strings.Builder
	if nameParams {
		b.WriteString(typeParams(sig.TypeParams(), q))
	}
	b.WriteString("(")
	for i := 0; i < sig.Params().Len(); i++ {
		if i > 0 {
			b.WriteString(", ")
		}
		p := sig.Params().At(i)
		if sig.Variadic() && i == sig.Params().Len()-1 {
			if sl, ok := p.Type().(*types.Slice); ok {
				b.WriteString("...")
				b.WriteString(types.TypeString(sl.Elem(), q))
				continue
			}
		}
		b.WriteString(types.TypeString(p.Type(), q))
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
			b.WriteString(types.TypeString(r.At(i).Type(), q))
		}
		if r.Len() > 1 {
			b.WriteString(")")
		}
	}
	return b.String()
}

// qualifier 用包路径限定类型，避免"不同包同名类型"被混为同一条基线。
func qualifier(self *types.Package) types.Qualifier {
	return func(p *types.Package) string {
		if p == self {
			return ""
		}
		return p.Path()
	}
}
