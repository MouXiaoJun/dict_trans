//go:build integration

// MySQL 集成测试（真实数据库）。默认不编译、不运行：
//
//	DICT_TRANS_MYSQL_DSN='user:pass@tcp(127.0.0.1:3306)/dict_test?parseTime=true' \
//	  go test -tags integration ./tests/integration/ -run TestMySQL -v
//
// 未设置 DSN 时测试会 skip，因此 CI 不需要数据库也不会红。
//
// 覆盖：单表字典（dictTable）、双表字典（dictTableTwo）、普通 DB 翻译（db）、批量查询与预加载。
package integration

import (
	"context"
	"database/sql"
	"os"
	"testing"

	_ "github.com/go-sql-driver/mysql"

	dict "github.com/MouXiaoJun/dict_trans"
)

const (
	tblDict      = "p4_sys_dict"
	tblDictType  = "p4_sys_dict_type"
	tblDictData  = "p4_sys_dict_data"
	tblUser      = "p4_user"
	dictTypesDDL = `
CREATE TABLE p4_sys_dict (
  dict_type VARCHAR(32) NOT NULL,
  dict_key  VARCHAR(32) NOT NULL,
  dict_value VARCHAR(64) NOT NULL,
  status    VARCHAR(8) NOT NULL DEFAULT '1',
  PRIMARY KEY (dict_type, dict_key)
);
CREATE TABLE p4_sys_dict_type (
  dict_type_code VARCHAR(32) NOT NULL PRIMARY KEY,
  dict_type_name VARCHAR(64) NOT NULL,
  status VARCHAR(8) NOT NULL DEFAULT '1'
);
CREATE TABLE p4_sys_dict_data (
  dict_type_code VARCHAR(32) NOT NULL,
  dict_key VARCHAR(32) NOT NULL,
  dict_value VARCHAR(64) NOT NULL,
  status VARCHAR(8) NOT NULL DEFAULT '1',
  PRIMARY KEY (dict_type_code, dict_key)
);
CREATE TABLE p4_user (
  id BIGINT PRIMARY KEY,
  name VARCHAR(64) NOT NULL
);`
)

func openDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("DICT_TRANS_MYSQL_DSN")
	if dsn == "" {
		// CI 门禁：设置了 DICT_TRANS_MYSQL_REQUIRE 时必须真跑，不得静默 skip
		if os.Getenv("DICT_TRANS_MYSQL_REQUIRE") == "1" {
			t.Fatal("DICT_TRANS_MYSQL_REQUIRE=1 但未提供 DICT_TRANS_MYSQL_DSN")
		}
		t.Skip("未设置 DICT_TRANS_MYSQL_DSN，跳过 MySQL 集成测试")
	}
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.PingContext(context.Background()); err != nil {
		t.Fatalf("ping: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func setupData(t *testing.T, db *sql.DB) {
	t.Helper()
	// 可重复初始化：先删表再建表，避免第二个用例遇到 "Table already exists"。
	for _, tbl := range []string{tblDict, tblDictType, tblDictData, tblUser} {
		if _, err := db.Exec("DROP TABLE IF EXISTS " + tbl); err != nil {
			t.Fatalf("drop %s: %v", tbl, err)
		}
	}
	for _, stmt := range splitStatements(dictTypesDDL) {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("ddl: %v\n%s", err, stmt)
		}
	}
	exec := func(q string, args ...any) {
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	exec("INSERT IGNORE INTO p4_sys_dict (dict_type, dict_key, dict_value) VALUES ('sex','1','男'),('sex','2','女'),('sex','9','停用')")
	exec("UPDATE p4_sys_dict SET status='0' WHERE dict_key='9'")
	exec("INSERT IGNORE INTO p4_sys_dict_type (dict_type_code, dict_type_name) VALUES ('user_status','用户状态'),('disabled_type','停用类型')")
	exec("UPDATE p4_sys_dict_type SET status='0' WHERE dict_type_code='disabled_type'")
	// 停用类型下**确实有数据行**：用它们验证"类型停用"的过滤真的生效，而不是因为没数据才翻译不出来
	exec("INSERT IGNORE INTO p4_sys_dict_data (dict_type_code, dict_key, dict_value) VALUES ('disabled_type','1','不该被翻译')")
	exec("INSERT IGNORE INTO p4_sys_dict_data (dict_type_code, dict_key, dict_value) VALUES ('user_status','1','启用'),('user_status','0','禁用')")
	exec("INSERT IGNORE INTO p4_user (id, name) VALUES (1,'张三'),(2,'李四')")
}

func splitStatements(ddl string) []string {
	var out []string
	cur := ""
	for _, line := range splitLines(ddl) {
		cur += line + "\n"
		if len(cur) > 1 && cur[len(cur)-2] == ';' {
			out = append(out, cur)
			cur = ""
		}
	}
	return out
}

func splitLines(s string) []string {
	var lines []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			lines = append(lines, s[start:i])
			start = i + 1
		}
	}
	if start < len(s) {
		lines = append(lines, s[start:])
	}
	return lines
}

func TestMySQLSingleTableDict(t *testing.T) {
	db := openDB(t)
	setupData(t, db)

	m, err := dict.NewIsolatedManager(dict.ManagerOptions{})
	if err != nil {
		t.Fatal(err)
	}
	cfg := dict.DefaultTableConfig(tblDict)
	cfg.StatusField = &dict.StatusFieldConfig{FieldName: "status", EnabledValue: "1", DisabledValue: "0"}
	if err := m.RegisterDictTableTranslator(dict.CreateDictTableTranslatorFromDBWithConfig(db, cfg)); err != nil {
		t.Fatal(err)
	}

	type row struct {
		Sex     string `dictTable:"sex" dictField:"SexName"`
		SexName string
	}
	r := &row{Sex: "1"}
	if err := m.Translate(r); err != nil {
		t.Fatal(err)
	}
	if r.SexName != "男" {
		t.Fatalf("单表字典: %q", r.SexName)
	}

	// status=0 的行应被过滤
	r2 := &row{Sex: "9"}
	if err := m.Translate(r2); err != nil {
		t.Fatal(err)
	}
	if r2.SexName != "" {
		t.Fatalf("停用行不应被翻译: %q", r2.SexName)
	}

	// 批量：一次 IN 查询
	items := make([]row, 50)
	for i := range items {
		items[i] = row{Sex: "2"}
	}
	if err := m.Translate(&items); err != nil {
		t.Fatal(err)
	}
	if items[0].SexName != "女" {
		t.Fatalf("批量: %q", items[0].SexName)
	}

	// 预加载
	f, err := dict.NewFrameworkWithManager(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Preload("sex"); err != nil {
		t.Fatal(err)
	}
	if v, ok := f.Preloaded("sex", "2"); !ok || v != "女" {
		t.Fatalf("预加载: %q %v", v, ok)
	}
}

func TestMySQLTwoTableDict(t *testing.T) {
	db := openDB(t)
	setupData(t, db)

	m, err := dict.NewIsolatedManager(dict.ManagerOptions{})
	if err != nil {
		t.Fatal(err)
	}
	two := dict.CreateDictTableTwoTranslatorFromDB(db, tblDictType, tblDictData)
	if err := m.RegisterDictTableTwoTranslator(two); err != nil {
		t.Fatal(err)
	}
	type row struct {
		Status     string `dictTableTwo:"user_status" dictField:"StatusName"`
		StatusName string
	}
	r := &row{Status: "0"}
	if err := m.Translate(r); err != nil {
		t.Fatal(err)
	}
	if r.StatusName != "禁用" {
		t.Fatalf("双表字典: %q", r.StatusName)
	}

	// 类型表停用 → 不翻译
	r2 := &row{Status: "1"}
	_ = m.Translate(r2)
	type disabled struct {
		Status     string `dictTableTwo:"disabled_type" dictField:"StatusName"`
		StatusName string
	}
	d := &disabled{Status: "1"}
	if err := m.Translate(d); err != nil {
		t.Fatal(err)
	}
	if d.StatusName != "" {
		t.Fatalf("停用类型不应翻译: %q", d.StatusName)
	}
	// 直接查数据表确认"有数据但被类型表过滤"
	var n int
	if err := db.QueryRow("SELECT COUNT(1) FROM p4_sys_dict_data WHERE dict_type_code='disabled_type'").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n == 0 {
		t.Fatal("测试数据缺少停用类型的数据行，无法证明过滤生效")
	}
}

func TestMySQLDBTranslator(t *testing.T) {
	db := openDB(t)
	setupData(t, db)

	m, err := dict.NewIsolatedManager(dict.ManagerOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.RegisterDBTranslator(newUserTranslator(db)); err != nil {
		t.Fatal(err)
	}
	type row struct {
		UID   string `db:"table=p4_user,key=id,value=name" dictField:"UName"`
		UName string
	}
	r := &row{UID: "1"}
	if err := m.Translate(r); err != nil {
		t.Fatal(err)
	}
	if r.UName != "张三" {
		t.Fatalf("db 翻译: %q", r.UName)
	}

	// 批量（DBBatchTranslator）：一次 IN 查询
	rows := make([]row, 2)
	rows[0].UID, rows[1].UID = "1", "2"
	if err := m.Translate(&rows); err != nil {
		t.Fatal(err)
	}
	if rows[0].UName != "张三" || rows[1].UName != "李四" {
		t.Fatalf("db 批量: %q / %q", rows[0].UName, rows[1].UName)
	}

	// Context 路径（DBContextTranslator）：用真实 ctx 走一次
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	single := &row{UID: "2"}
	if err := m.TranslateWith(single, dict.WithContext(ctx)); err != nil {
		t.Fatal(err)
	}
	if single.UName != "李四" {
		t.Fatalf("db ctx 路径: %q", single.UName)
	}
}
