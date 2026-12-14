package dict

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// ---------------------------------------------------------------------------
// 零依赖的假 driver：真实走 database/sql 的 Prepare/Query 路径，
// 用来覆盖 CreateDictTableTranslatorFromDB / CreateDictTableTwoTranslatorFromDB
// （以及它们生成的 SQL 与 scanKeyValues）。不引入 sqlite 等外部依赖。
// ---------------------------------------------------------------------------

var fakeDriverSeq int64

type fakeDB struct {
	mu      sync.Mutex
	queries []string
	args    [][]driver.NamedValue
	handle  func(query string, args []driver.NamedValue) (*fakeResult, error)
}

type fakeResult struct {
	cols []string
	rows [][]driver.Value
}

func (f *fakeDB) record(query string, args []driver.NamedValue) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queries = append(f.queries, query)
	f.args = append(f.args, args)
}

func (f *fakeDB) lastQuery() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.queries) == 0 {
		return ""
	}
	return f.queries[len(f.queries)-1]
}

func (f *fakeDB) queryCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.queries)
}

type fakeDriver struct{ db *fakeDB }
type fakeConn struct{ db *fakeDB }
type fakeRows struct {
	cols []string
	rows [][]driver.Value
	i    int
}

// Open 由 database/sql 的 dsnConnector 调用（sql.Open 走 Driver.Open，不是 DriverContext）
func (d fakeDriver) Open(string) (driver.Conn, error) { return fakeConn{db: d.db}, nil }

func (c fakeConn) Prepare(string) (driver.Stmt, error) {
	return nil, fmt.Errorf("fake driver: unprepared statement not supported")
}
func (c fakeConn) Close() error { return nil }
func (c fakeConn) Begin() (driver.Tx, error) {
	return nil, fmt.Errorf("fake driver: transactions not supported")
}

func (c fakeConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	c.db.record(query, args)
	res, err := c.db.handle(query, args)
	if err != nil {
		return nil, err
	}
	return &fakeRows{cols: res.cols, rows: res.rows}, nil
}

func (r *fakeRows) Columns() []string { return r.cols }
func (r *fakeRows) Close() error      { return nil }

func (r *fakeRows) Next(dest []driver.Value) error {
	if r.i >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.i])
	r.i++
	return nil
}

// newFakeSQLDB 注册一个唯一名字的驱动并返回 *sql.DB
func newFakeSQLDB(t *testing.T, handle func(query string, args []driver.NamedValue) (*fakeResult, error)) (*sql.DB, *fakeDB) {
	t.Helper()
	fdb := &fakeDB{handle: handle}
	name := fmt.Sprintf("dicttrans-fake-%d", atomic.AddInt64(&fakeDriverSeq, 1))
	sql.Register(name, fakeDriver{db: fdb})
	db, err := sql.Open(name, "")
	if err != nil {
		t.Fatalf("open fake db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db, fdb
}

// dictTableHandler 按 SQL 形状返回字典表结果：用占位符个数区分
// 单点（type,key[,status]）/ 全量（type[,status]）/ IN（type,keys...,[status]）。
func dictTableHandler(data map[string]string) func(string, []driver.NamedValue) (*fakeResult, error) {
	return func(query string, args []driver.NamedValue) (*fakeResult, error) {
		if strings.HasPrefix(query, "SELECT COUNT(1)") {
			n := int64(0)
			if len(args) > 0 && fmt.Sprint(args[0].Value) != "" {
				n = 1
			}
			return &fakeResult{cols: []string{"count"}, rows: [][]driver.Value{{n}}}, nil
		}
		cols := selectColumns(query)
		var rows [][]driver.Value
		switch {
		case strings.Contains(query, " IN ("):
			for _, a := range args[1:] { // 第一个是 dict_type
				k := fmt.Sprint(a.Value)
				if v, ok := data[k]; ok {
					rows = append(rows, rowFor(cols, k, v))
				}
			}
		case strings.Contains(query, "dict_key = ?"):
			k := fmt.Sprint(args[1].Value)
			if v, ok := data[k]; ok {
				rows = append(rows, rowFor(cols, k, v))
			}
		default: // 全量：只有 type（+ status）
			for k, v := range data {
				rows = append(rows, rowFor(cols, k, v))
			}
		}
		return &fakeResult{cols: cols, rows: rows}, nil
	}
}

// selectColumns 从 "SELECT a, b FROM ..." 里取出列名，让假 driver 按真实投影返回列
func selectColumns(query string) []string {
	rest := strings.TrimPrefix(query, "SELECT ")
	if i := strings.Index(rest, " FROM "); i >= 0 {
		rest = rest[:i]
	}
	parts := strings.Split(rest, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		out = append(out, strings.TrimSpace(p))
	}
	return out
}

func rowFor(cols []string, k, v string) []driver.Value {
	if len(cols) == 1 {
		return []driver.Value{v}
	}
	return []driver.Value{k, v}
}

// ---------------------------------------------------------------------------

func TestSQLDictTableSingleTable(t *testing.T) {
	db, fdb := newFakeSQLDB(t, dictTableHandler(map[string]string{"1": "男", "2": "女"}))
	backend := CreateDictTableTranslatorFromDB(db, "sys_dict")

	if v, err := backend.QueryDict("sex", "1"); err != nil || v != "男" {
		t.Fatalf("QueryDict = %q, %v", v, err)
	}
	if q := fdb.lastQuery(); !strings.Contains(q, "FROM sys_dict") || !strings.Contains(q, "dict_type = ?") ||
		!strings.Contains(q, "dict_key = ?") || !strings.Contains(q, "status = ?") {
		t.Fatalf("单表查询 SQL 不对: %s", q)
	}

	// 未命中：返回空串且不报错
	if v, err := backend.QueryDict("sex", "9"); err != nil || v != "" {
		t.Fatalf("missing key = %q, %v; want empty, nil", v, err)
	}

	// 批量 IN
	bt, ok := backend.(DictTableBatchTranslator)
	if !ok {
		t.Fatal("FromDB 返回值应实现 DictTableBatchTranslator")
	}
	got, err := bt.QueryDictBatch(context.Background(), "sex", []string{"1", "2", "3"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got["1"] != "男" || got["2"] != "女" {
		t.Fatalf("QueryDictBatch = %v", got)
	}
	if q := fdb.lastQuery(); !strings.Contains(q, " IN (?, ?, ?)") {
		t.Fatalf("批量 SQL 应使用 IN: %s", q)
	}

	// 空 key 列表不应打库
	before := fdb.queryCount()
	if got, err := bt.QueryDictBatch(context.Background(), "sex", nil); err != nil || len(got) != 0 {
		t.Fatalf("empty batch = %v, %v", got, err)
	}
	if fdb.queryCount() != before {
		t.Fatal("空 key 列表不应查询数据库")
	}

	// LoadDict 全量
	ld, ok := backend.(DictTableLoader)
	if !ok {
		t.Fatal("FromDB 返回值应实现 DictTableLoader")
	}
	all, err := ld.LoadDict(context.Background(), "sex")
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 || all["1"] != "男" {
		t.Fatalf("LoadDict = %v", all)
	}
	if q := fdb.lastQuery(); !strings.Contains(q, "dict_key, dict_value") {
		t.Fatalf("全量查询应取 key/value 两列: %s", q)
	}
}

func TestSQLDictTableTwoTables(t *testing.T) {
	data := map[string]string{"1": "启用", "0": "禁用"}
	db, fdb := newFakeSQLDB(t, func(query string, args []driver.NamedValue) (*fakeResult, error) {
		if strings.HasPrefix(query, "SELECT COUNT(1)") {
			// dictTypeCode == "disabled" 视为类型不存在/已停用
			enabled := int64(1)
			if len(args) > 0 && fmt.Sprint(args[0].Value) == "disabled" {
				enabled = 0
			}
			return &fakeResult{cols: []string{"count"}, rows: [][]driver.Value{{enabled}}}, nil
		}
		return dictTableHandler(data)(query, args)
	})

	backend := CreateDictTableTwoTranslatorFromDB(db, "sys_dict_type", "sys_dict_data")
	if v, err := backend.QueryDict("user_status", "1"); err != nil || v != "启用" {
		t.Fatalf("QueryDict = %q, %v", v, err)
	}
	if q := fdb.lastQuery(); !strings.Contains(q, "FROM sys_dict_data") ||
		!strings.Contains(q, "dict_type_code = ?") || !strings.Contains(q, "dict_key = ?") {
		t.Fatalf("双表数据查询 SQL 不对: %s", q)
	}

	// 类型表校验失败 → 空结果且不查数据表
	before := fdb.queryCount()
	if v, err := backend.QueryDict("disabled", "1"); err != nil || v != "" {
		t.Fatalf("disabled type = %q, %v", v, err)
	}
	if fdb.queryCount() != before+1 {
		t.Fatalf("类型校验失败后不应再查数据表，queries=%d", fdb.queryCount()-before)
	}

	bt := backend.(DictTableBatchTranslator)
	got, err := bt.QueryDictBatch(context.Background(), "user_status", []string{"1", "0"})
	if err != nil || len(got) != 2 {
		t.Fatalf("QueryDictBatch = %v, %v", got, err)
	}
	ld := backend.(DictTableLoader)
	all, err := ld.LoadDict(context.Background(), "user_status")
	if err != nil || len(all) != 2 {
		t.Fatalf("LoadDict = %v, %v", all, err)
	}
}

// 端到端：注册 SQL 后端后，dictTableTwo 标签真的能翻译出来
func TestSQLBackendEndToEndTranslate(t *testing.T) {
	data := map[string]string{"1": "启用", "0": "禁用"}
	db, fdb := newFakeSQLDB(t, dictTableHandler(data))
	RegisterDictTableTranslator(CreateDictTableTranslatorFromDB(db, "sys_dict"))
	ClearDictTableCache()

	type row struct {
		Status     string `dictTable:"user_status" dictField:"StatusName"`
		StatusName string
	}
	r := &row{Status: "0"}
	if err := Translate(r); err != nil {
		t.Fatal(err)
	}
	if r.StatusName != "禁用" {
		t.Fatalf("StatusName = %q, want 禁用", r.StatusName)
	}

	// 命中缓存：同样的翻译不应再打库
	before := fdb.queryCount()
	r2 := &row{Status: "0"}
	if err := Translate(r2); err != nil {
		t.Fatal(err)
	}
	if fdb.queryCount() != before {
		t.Fatalf("结果缓存未命中：多打了 %d 次库", fdb.queryCount()-before)
	}

	// SkipCache：必须重新查库（两次 = 批量预取关掉后的一次单点查询）
	before = fdb.queryCount()
	r3 := &row{Status: "0"}
	if err := TranslateWithOptions(r3, &TranslateOptions{SkipCache: true}); err != nil {
		t.Fatal(err)
	}
	if r3.StatusName != "禁用" {
		t.Fatalf("SkipCache 翻译结果 = %q", r3.StatusName)
	}
	if fdb.queryCount() == before {
		t.Fatal("SkipCache 仍然读了结果缓存")
	}
}

// 自定义表结构也要按配置的列名生成 SQL
func TestSQLBackendCustomTableConfig(t *testing.T) {
	db, fdb := newFakeSQLDB(t, func(query string, args []driver.NamedValue) (*fakeResult, error) {
		return &fakeResult{cols: []string{"label"}, rows: [][]driver.Value{{"男"}}}, nil
	})
	cfg := &TableConfig{
		TableName: "t_lookup",
		Fields:    TableFields{TypeField: "kind", KeyField: "code", ValueField: "label"},
	}
	backend := CreateDictTableTranslatorFromDBWithConfig(db, cfg)
	if v, err := backend.QueryDict("sex", "1"); err != nil || v != "男" {
		t.Fatalf("QueryDict = %q, %v", v, err)
	}
	q := fdb.lastQuery()
	for _, want := range []string{"FROM t_lookup", "kind = ?", "code = ?", "SELECT label"} {
		if !strings.Contains(q, want) {
			t.Fatalf("自定义表结构 SQL 缺少 %q: %s", want, q)
		}
	}
	if strings.Contains(q, "status") {
		t.Fatalf("未配置 StatusField 时不应拼 status 条件: %s", q)
	}
}
