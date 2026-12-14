# dict-trans

维护边界：保持已发布 API，继续修复缺陷、安全问题和 Go 兼容性，不主动扩展 API。

[English](README.md)

[![Go Reference](https://pkg.go.dev/badge/github.com/MouXiaoJun/dict_trans.svg)](https://pkg.go.dev/github.com/MouXiaoJun/dict_trans)
[![Go Version](https://img.shields.io/badge/go-1.21+-00ADD8?style=flat-square&logo=go)](https://golang.org)
[![License](https://img.shields.io/badge/license-MIT-green.svg?style=flat-square)](LICENSE)
[![GitHub release](https://img.shields.io/github/release/MouXiaoJun/dict_trans.svg?style=flat-square)](https://github.com/MouXiaoJun/dict_trans/releases)
[![Go Report Card](https://goreportcard.com/badge/github.com/MouXiaoJun/dict_trans?style=flat-square)](https://goreportcard.com/report/github.com/MouXiaoJun/dict_trans)

一个**高效率、高扩展性、高自定义**的 Go 语言翻译框架，支持字典翻译、数据脱敏、嵌套翻译等功能。

> 🚀 **高性能翻译框架**：批量查询优化、预加载机制、智能缓存、并行处理、性能监控
> 
> 🔌 **高扩展性**：中间件系统、插件机制、策略模式、工厂模式
> 
> 🎨 **高自定义**：灵活配置、自定义缓存、自定义翻译器、自定义策略

## 特性

- ✅ **字典翻译**：通过 struct tags 自动翻译字典值（内存字典）
- ✅ **字典表翻译**：从数据库字典表读取数据翻译（单表结构）
- ✅ **双表字典翻译**：从字典类型表+字典数据表读取数据翻译（双表结构）
- ✅ **枚举转换**：支持枚举类型的自动转换
- ✅ **数据库翻译**：支持从数据库自动查表翻译（类似 Easy Trans）
- ✅ **数据脱敏**：struct tag 驱动，内置手机号/身份证/银行卡/邮箱等格式（与翻译共存）
- ✅ **嵌套翻译**：支持嵌套结构体的自动翻译
- ✅ **自定义翻译器**：支持自定义翻译逻辑（可扩展支持 Redis、本地缓存等）
- ✅ **包装类型支持**：支持 Page、Result 等包装类型的自动解包
- ✅ **配置缓存**：转换配置首次处理后缓存，减少反射开销
- ✅ **结果缓存**：数据库翻译结果自动缓存，避免重复查询
- ✅ **批量并行翻译**：支持大批量数据的并行处理，提升性能
- ✅ **框架模式**：完整的高性能翻译框架（中间件、插件、策略、监控）
- ✅ **零依赖**：仅使用 Go 标准库（框架核心）

## 快速开始

### 基本使用

```go
package main

import (
    "fmt"
    "github.com/MouXiaoJun/dict_trans"
)

type User struct {
    Sex     string `dict:"sex" dictField:"SexName"`
    SexName string
}

func main() {
    // 注册字典
    dict.RegisterDict("sex", map[string]string{
        "1": "男",
        "2": "女",
    })
    
    // 翻译
    user := User{Sex: "1"}
    dict.Translate(&user)
    fmt.Println(user.SexName) // 输出: 男
}
```

### 切片翻译

```go
type Item struct {
    Status     string `dict:"status" dictField:"StatusName"`
    StatusName string
}

items := []Item{
    {Status: "1"},
    {Status: "0"},
}
dict.Translate(&items)
```

### 嵌套翻译

```go
type Device struct {
    Status     string `dict:"status" dictField:"StatusName"`
    StatusName string
}

type User struct {
    Sex     string `dict:"sex" dictField:"SexName"`
    SexName string
    Device  Device
}

user := User{
    Sex:    "1",
    Device: Device{Status: "1"},
}
dict.Translate(&user)
```

### 枚举转换

```go
// 注册枚举
dict.RegisterEnum("deviceStatus", map[string]string{
    "1": "未使用",
    "2": "试运行",
    "3": "运行中",
})

type Device struct {
    Status     string `enum:"deviceStatus" dictField:"StatusName"`
    StatusName string
}

device := Device{Status: "1"}
dict.Translate(&device)
// device.StatusName = "未使用"
```

### 自定义翻译器

```go
// 注册自定义翻译器
dict.RegisterTranslator("custom", dict.TranslatorFunc(func(value any, fieldName string, tagValue string) (string, error) {
    // 自定义翻译逻辑，可以连接 Redis、数据库等
    return "翻译结果", nil
}))

type User struct {
    ID     string `translate:"custom" dictField:"Name"`
    Name   string
}
```

### 字典表翻译（单表结构）

从单张字典表读取数据，适用于简单的字典场景。

```go
import (
    "database/sql"
    _ "github.com/go-sql-driver/mysql"
    "github.com/MouXiaoJun/dict_trans"
)

// 连接数据库
db, _ := sql.Open("mysql", "root:password@tcp(127.0.0.1:3306)/dbname")

// 注册字典表翻译器（从 sys_dict 表读取）
dictTableTranslator := dict.CreateDictTableTranslatorFromDB(db, "sys_dict")
dict.RegisterDictTableTranslator(dictTableTranslator)

// 使用
type User struct {
    Sex     string `dictTable:"sex" dictField:"SexName"`
    SexName string
}

user := User{Sex: "1"}
dict.Translate(&user)
// user.SexName = "男"（从数据库字典表查询）
```

**单表字典结构：**
```sql
CREATE TABLE sys_dict (
  dict_type VARCHAR(50) NOT NULL COMMENT '字典类型',
  dict_key VARCHAR(50) NOT NULL COMMENT '字典键',
  dict_value VARCHAR(200) NOT NULL COMMENT '字典值',
  status CHAR(1) DEFAULT '1' COMMENT '状态：1-启用，0-禁用',
  PRIMARY KEY (dict_type, dict_key)
);
```

### 双表字典翻译（字典类型表 + 字典数据表）⭐

从两张表读取数据，字典类型表和字典数据表分离，更符合数据库规范化设计。

#### 使用默认表结构

```go
import (
    "database/sql"
    _ "github.com/go-sql-driver/mysql"
    "github.com/MouXiaoJun/dict_trans"
)

// 连接数据库
db, _ := sql.Open("mysql", "root:password@tcp(127.0.0.1:3306)/dbname")

// 注册双表字典翻译器（从 sys_dict_type 和 sys_dict_data 表读取）
dictTableTwoTranslator := dict.CreateDictTableTwoTranslatorFromDB(db, "sys_dict_type", "sys_dict_data")
dict.RegisterDictTableTwoTranslator(dictTableTwoTranslator)

// 使用
type User struct {
    Sex     string `dictTableTwo:"sex" dictField:"SexName"`
    SexName string
}

user := User{Sex: "1"}
dict.Translate(&user)
// user.SexName = "男"（从双表字典查询）

// 缓存管理
dict.EnableDictTableTwoCache(true)  // 默认启用
dict.ClearDictTableTwoCache()       // 清空缓存
```

#### 自定义双表结构 ⭐

```go
// 自定义字典类型表配置
typeConfig := &dict.TableConfig{
    TableName: "dict_category",
    Fields: dict.TableFields{
        TypeField:  "category_code",
        ValueField: "category_name",
    },
    StatusField: &dict.StatusFieldConfig{
        FieldName:     "enabled",
        EnabledValue:  "1",
        DisabledValue: "0",
    },
}

// 自定义字典数据表配置
dataConfig := &dict.TableConfig{
    TableName: "dict_item",
    Fields: dict.TableFields{
        TypeField:  "category_code",
        KeyField:   "item_code",
        ValueField: "item_name",
    },
    StatusField: &dict.StatusFieldConfig{
        FieldName:     "enabled",
        EnabledValue:  "1",
        DisabledValue: "0",
    },
}

// 使用自定义配置创建翻译器
translator := dict.CreateDictTableTwoTranslatorFromDBWithConfig(db, typeConfig, dataConfig)
dict.RegisterDictTableTwoTranslator(translator)
```

**默认双表字典结构：**
```sql
-- 字典类型表
CREATE TABLE sys_dict_type (
  dict_type_code VARCHAR(50) NOT NULL COMMENT '字典类型编码',
  dict_type_name VARCHAR(100) NOT NULL COMMENT '字典类型名称',
  status CHAR(1) DEFAULT '1' COMMENT '状态：1-启用，0-禁用',
  PRIMARY KEY (dict_type_code)
);

-- 字典数据表
CREATE TABLE sys_dict_data (
  dict_type_code VARCHAR(50) NOT NULL COMMENT '字典类型编码',
  dict_key VARCHAR(50) NOT NULL COMMENT '字典键',
  dict_value VARCHAR(200) NOT NULL COMMENT '字典值',
  status CHAR(1) DEFAULT '1' COMMENT '状态：1-启用，0-禁用',
  PRIMARY KEY (dict_type_code, dict_key)
);
```

**自定义双表结构示例：**
```go
// 自定义字典类型表配置
typeConfig := &dict.TableConfig{
    TableName: "dict_category",
    Fields: dict.TableFields{
        TypeField:  "category_code",
        ValueField: "category_name",
    },
    StatusField: &dict.StatusFieldConfig{
        FieldName:     "enabled",
        EnabledValue:  "1",
        DisabledValue: "0",
    },
}

// 自定义字典数据表配置
dataConfig := &dict.TableConfig{
    TableName: "dict_item",
    Fields: dict.TableFields{
        TypeField:  "category_code",
        KeyField:   "item_code",
        ValueField: "item_name",
    },
    StatusField: &dict.StatusFieldConfig{
        FieldName:     "enabled",
        EnabledValue:  "1",
        DisabledValue: "0",
    },
}

translator := dict.CreateDictTableTwoTranslatorFromDBWithConfig(db, typeConfig, dataConfig)
dict.RegisterDictTableTwoTranslator(translator)
```

**双表字典的优势：**
- ✅ 字典类型信息更完整（名称、排序、备注等）
- ✅ 字典类型可以独立管理（启用/禁用）
- ✅ 更符合数据库规范化设计
- ✅ 支持字典类型的元数据管理

### 数据库翻译（类似 Easy Trans）

```go
// 注册数据库翻译器（实际项目中连接真实数据库）
dict.RegisterDBTranslator(dict.DBTranslatorFunc(func(table, keyField, valueField string, key any) (string, error) {
    // 这里实现数据库查询逻辑
    // 例如使用 GORM、database/sql 等
    return "查询结果", nil
}))

// 使用简化格式
type User struct {
    UserID   string `db:"user:id:name" dictField:"UserName"`
    UserName string
}

// 或使用完整格式
type Device struct {
    DeviceID   string `db:"table=device,key=id,value=name" dictField:"DeviceName"`
    DeviceName string
}

user := User{UserID: "1"}
dict.Translate(&user)
// user.UserName = "查询结果"（从数据库查询）

// 启用/禁用缓存
dict.EnableDBCache(true)  // 默认启用
dict.ClearDBCache()       // 清空缓存
```

### 包装类型支持

```go
// 定义包装类型
type Page struct {
    Data []Item `json:"data"`
}

type Item struct {
    Status     string `dict:"status" dictField:"StatusName"`
    StatusName string
}

// 注册解包器
dict.RegisterUnWrapper(dict.UnWrapperFunc(func(value any) (any, error) {
    if page, ok := value.(*Page); ok {
        return &page.Data, nil
    }
    return nil, nil
}))

page := &Page{Data: []Item{{Status: "1"}}}
dict.Translate(page)
```

### 数据脱敏

通过 `mask` tag 就地脱敏字符串字段，与翻译可以共存（先 `Translate` 后 `Mask`）。

```go
type User struct {
    Name     string `mask:"name"`     // 姓名：张三 → 张*
    Phone    string `mask:"phone"`    // 手机号：13800138000 → 138****8000
    IDCard   string `mask:"idcard"`   // 身份证：110101********1234
    Email    string `mask:"email"`    // 邮箱：zhangsan@example.com → z*******@example.com
    Password string `mask:"password"` // 密码：secret → ******
    BankCard string `mask:"4,4"`      // 通用：保留前 4 后 4
    Note     string                   // 无 tag 不脱敏
}

user := User{Name: "张三", Phone: "13800138000", Password: "secret"}
dict.Mask(&user)
// user.Phone = "138****8000"，user.Name = "张*"

// 顶层切片批量脱敏
users := []User{{Name: "李四"}, {Name: "王五"}}
dict.Mask(&users)

// 嵌套结构体 / 结构体指针 / 结构体切片自动递归
// 泛型入口：dict.MaskOf(&user)
```

**内置格式：**

| 格式 | 规则 | 示例 |
| --- | --- | --- |
| `phone` | 保留前 3 后 4 | `13800138000` → `138****8000` |
| `idcard` | 保留前 6 后 4 | `110101199003071234` → `110101********1234` |
| `bankcard` | 保留前 4 后 4 | `6222020200112233` → `6222********2233` |
| `email` | 本地部分保留首字符 | `zhangsan@example.com` → `z*******@example.com` |
| `name` | 保留首字符 | `张三` → `张*`，`张三四` → `张**` |
| `address` | 保留前 6 个字符 | — |
| `password` / `*` | 全部掩掉 | `secret123` → `*********` |
| `3,4`（通用） | 保留前 n 后 m 字符 | `6222020200112233` → `6222********2233` |

**自定义格式：** `mask:"-"` 忽略字段；`RegisterMaskFormat` 注册自定义格式（注册后即时生效）。

### 批量并行翻译

```go
type Item struct {
    Status     string `dict:"status" dictField:"StatusName"`
    StatusName string
}

// 创建大量数据
items := make([]Item, 1000)
for i := range items {
    items[i] = Item{Status: "1"}
}

// 顺序处理（小批量或禁用并行）
dict.BatchTranslate(&items, false)

// 并行处理（大批量数据，自动使用 worker pool）
dict.BatchTranslate(&items, true)
```

## 选项、ctx 与批量

内置 SQL 适配器使用 `?` 占位符（见 MySQL 示例），不自动适配所有数据库方言。表名/列名必须是可信应用配置，不能来自请求输入；其他后端实现已有翻译器接口即可。`sql.DB` 的生命周期由调用方负责。

`TranslateWith` 接受函数式选项，`Translate` / `BatchTranslate` 是它的薄封装：

```go
err := dict.TranslateWith(&rows,
    dict.WithContext(ctx),   // 进每个结构体前检查取消；传给实现了 ContextTranslator 的翻译器
    dict.WithParallel(),     // 切片 >= 10 个元素时用 worker pool
    dict.WithoutPrefetch(),  // 关闭下面的 DB 预取
)
```

泛型入口把指针/切片检查提前到编译期：`dict.TranslateOf(&user)`（`*T`）、`dict.BatchTranslateOf(items, true)`（`[]*T`）。反射核心不能泛型化（struct tag 只能运行时读）。

**批量查询。** 切片元素数 >= `Config.Performance.BatchQueryThreshold`（默认 10）时，先收集 DB 类字段（`db` / `dictTable` / `dictTableTwo`）的 key，每个有未命中 key 的后端/分组调用一次批查，再做翻译。实际 SQL 条数由后端决定；没有批查接口时仍逐 key 回退，不保证消除所有 N+1。后端通过实现可选接口开启这些能力：

| 后端 | 可选接口 | 开启 |
| --- | --- | --- |
| `DBTranslator` | `DBContextTranslator`、`DBBatchTranslator` | ctx、批量 |
| `DictTableTranslator` / `DictTableTwoTranslator` | `DictTableContextTranslator`、`DictTableBatchTranslator`、`DictTableLoader` | ctx、批量、预加载 |
| 任意 `Translator` | `ContextTranslator` | 收到 `WithContext` 的 ctx |

`CreateDictTableTranslatorFromDB` / `CreateDictTableTwoTranslatorFromDB` 的返回值已全部实现（`QueryRowContext`、`IN` 查询、整表加载）。后端没实现批量接口时静默退回单 key 查询。

批查结果（含未找到和空显示值）只在本次翻译调用内保留，并行回填同样复用。未找到/空值不改目标字段，也不持久化为负缓存，后续调用可看到新数据；关闭缓存或容量较小时仍成立。`WithoutPrefetch()` 禁用批查；批查错误直接返回，不缓存部分结果。

**结果缓存。** DB 结果使用 `SetConfig` 安装的全局配置，与 `Framework` 实例配置独立。`Config.Cache.Enabled` 和对应 `Enable*Cache` 必须同时启用；关闭仅绕过读写，不删除旧缓存，重新启用需全新数据时调用 `Clear*Cache`。

- 默认 `MemoryCache` 使用 `Cache.TTL`（秒，0 表示不过期）和每类 `Cache.MaxEntries`（默认 10000，<= 0 表示无上限）；改变 TTL/容量后，下次使用会重建本类内存缓存。`CustomCache` 接收 TTL，容量由其自己控制；只设置 `Cache.Type` 不会连接 Redis。
- 注册后端会原子替换后端与其缓存命名空间。进行中的旧查询可返回旧结果，但不能写入新后端的缓存。缓存键编码和注册命名空间是内部实现，不跨注册/进程共享。
- `ClearDBCache` / `ClearDictTableCache` / `ClearDictTableTwoCache` 只使本类命名空间失效，**不调用 `CustomCache.Clear()`**，不删除应用或其他类的数据。外部存储旧条目依靠其 TTL/淘汰回收；TTL 0 不会物理回收旧条目，应配置正 TTL 或回收策略。
- 独立的 `Framework.ClearCache()` 仍会调用其配置缓存的 `Clear()`；不能在会清空全库的共享缓存上把两种 API 混用。

**框架层。** `NewFramework(cfg).Init()` 按 `cfg.Performance.PreloadDicts` 通过 `DictTableLoader` 预加载（`fw.Preloaded(type, key)` 读取）；`fw.GetMetrics()["translate"]` 给出 `fw.Translate` 的次数 / 最小 / 最大 / 平均耗时与错误数。`NewDictManager()` 得到一个独立管理器（自己的字典、翻译器与配置缓存），适合多租户或测试隔离。

### 用到的设计模式（面试可指着讲）
- Strategy：`Translator` 接口，字典 / 枚举 / DB / 自定义各是一种策略
- 可选接口升级：`ContextTranslator`、`*BatchTranslator`、`DictTableLoader`——实现了就用，不破坏老接口
- Functional Options：`TranslateWith(v, WithContext(ctx), …)`
- Decorator：结果缓存包在 DB 后端外面，`EnableXCache(false)` 即摘掉装饰器，`CustomCache` 可换 Redis
- 两阶段（收集 → 执行）：`prefetchSlice` 收集 key，`BatchQueryOptimizer` 一次批量查询
- Copy-on-Write：字典 / 翻译器 / 枚举注册表用 `atomic.Pointer`，读无锁
- Registry / Facade（`Framework`）/ Chain of Responsibility（`Middleware`）/ Null Object（`noop` 配置、`emptyRegistry`）

## 性能

Apple M 系列，`go test -bench . -benchmem`（每次波动 ±20%）：

| 基准 | v1.0.0 | v1.2.1 |
| --- | --- | --- |
| 单结构体，内存字典 | 939 ns/op · 4 次分配 | **175 ns/op · 1 次分配** |
| 1000 元素切片，顺序 | 966 µs/op · 3000 次分配 | **205 µs/op · 0 次分配** |
| 1000 元素切片，并行 | 291 µs/op | ~230 µs/op（并行只对 I/O 型翻译器划算）|
| 嵌套结构体 | 1081 ns/op · 6 次分配 | **324 ns/op · 0 次分配** |

怎么来的：按类型缓存配置并预算遍历步骤（只看嵌套或带标签的字段）、预先拆好 tag 名与目标字段下标、注册表用写时复制替代 RWMutex、惰性 visited 集防环、两阶段预取把 N 次 DB 往返变成每组一次 `IN`。自己剖析：

```bash
go test -run xxx -bench 'BenchmarkTranslateBatch$' -cpuprofile cpu.out -o dict.test ./
go tool pprof -top -nodecount=20 dict.test cpu.out      # 或 -http=:8080 看火焰图
```

CI 在每个 PR 的 job summary 里贴 `benchstat` 对比（base vs head）；`go test -fuzz FuzzParseDBTag` 对 tag 解析做模糊测试。

## 并发与限制

- `Translate` / `BatchTranslate` 可并发调用；`RegisterDict` / `RegisterEnum` / `RegisterTranslator` 也可以与翻译并发调用——注册表是写时复制（atomic.Pointer），读路径无锁，写会拷贝一份小 map，请在启动期完成注册。
- 注册翻译器会使按类型缓存的配置失效，先翻译过的类型也能拿到新翻译器。
- 支持自引用 / 环形结构（父子链、树的 parent 指针）：同一指针目标在一次 `Translate` 内只翻译一次，顶层切片共享一份访问集，父子链数据是 O(n)。
- 翻译是尽力而为：字典不存在、目标字段不存在、目标不是 string 都会静默跳过，不报错；错误只来自翻译器本身（例如数据库查询失败）。
- 并行批量翻译在第一个翻译器错误后停止其余 worker 并返回该错误，已翻译的元素保留结果。
- 源字段支持 string 与整数类型（所有标签一致，含 `dict:`——整数按十进制字符串查表），目标字段必须是 string。
- 注册的字典 map 和配置对象在使用期间不得被外部修改；并发调用不能写同一个输出对象，自定义翻译器与缓存也须自行保证并发安全。
- `GetConfig` 返回不可变快照且永不为 nil，`SetConfig(nil)` 恢复默认配置；注册中间件/插件/工厂会发布新快照，之后就地修改已设置的 `*Config` 不再生效。
- `Mask` 遇到"带 mask 格式但不是字符串"的字段（如 `int`）会返回错误而不是静默跳过——静默跳过等于把明文留在结果里；`*string` 字段解引用后脱敏，单字符姓名也会被掩掉。
- `WithParallel` / `BatchTranslate(..., true)`：每次调用的每个对象最多翻译一次，包括"既是嵌套指针目标、又是顶层元素"的同一指针（两条路径共享 visited 集）。并行对 I/O 型翻译器（DB 查询）或 4k 条以上大切片划算，较小的纯内存批量用顺序路径更快——`ParallelThreshold` 因此默认 4096。

### 实例隔离边界

`NewDictManager()` 隔离的是**注册表**，不是整个进程。实际共享情况：

| 资源 | 是否随 `DictManager` 隔离 |
| --- | --- |
| 字典（`RegisterDict`）、自定义翻译器、脱敏格式 | ✅ 隔离 |
| 枚举（`RegisterEnum` / `EnumTranslator`） | ❌ 进程级全局 |
| DB / dictTable / dictTableTwo 后端及其结果缓存 | ❌ 进程级全局（每类一份，内部按命名空间隔离） |
| 全局配置（`SetConfig`、缓存配置、中间件、插件、工厂） | ❌ 进程级全局 |
| `Framework` 预加载（`Framework.Preloaded`）与指标 | ✅ 按 `Framework` 实例 |

也就是说，同进程内的多租户会共享枚举与数据库后端——这些请按进程注册，不要指望按管理器隔离。

## Struct Tags 说明

- `dict:"字典名"` - 指定使用的字典名称（内存字典翻译）
- `dictTable:"字典类型"` - 指定字典类型，从数据库单表字典读取（单表字典翻译）
- `dictTableTwo:"字典类型编码"` - 指定字典类型编码，从双表字典读取（双表字典翻译）
- `enum:"枚举名"` - 指定使用的枚举名称（枚举转换）
- `db:"table:key:value"` 或 `db:"table=table,key=key,value=value"` - 数据库翻译（类似 Easy Trans）
- `translate:"翻译器名"` - 指定使用的自定义翻译器
- `dictField:"字段名"` - 指定翻译结果存储的字段名（大小写不敏感）
- `mask:"格式名"` - 指定脱敏格式（如 `phone` / `idcard` / `3,4` / `-` / `*`）

## 标签优先级

翻译标签的优先级顺序：`translate` > `db` > `dictTableTwo` > `dictTable` > `enum` > `dict`

## 字典翻译方式对比

| 特性 | 内存字典 (`dict`) | 单表字典 (`dictTable`) | 双表字典 (`dictTableTwo`) |
|------|------------------|----------------------|-------------------------|
| 数据来源 | 内存（代码中注册） | 数据库单表 | 数据库双表 |
| 表结构 | 无 | 1张表 | 2张表（类型表+数据表） |
| 适用场景 | 固定不变的字典 | 简单字典场景 | 复杂字典场景 |
| 性能 | 最快（内存访问） | 较快（有缓存） | 较快（有缓存） |
| 灵活性 | 需要修改代码 | 可动态修改数据库 | 可动态修改数据库 |
| 类型管理 | 无 | 无 | 支持类型元数据管理 |
| 使用方式 | `dict:"sex"` | `dictTable:"sex"` | `dictTableTwo:"sex"` |

## 安装

```bash
go get github.com/MouXiaoJun/dict_trans
```

## 文档

详细文档请参考 [文档索引](#文档索引)

## 框架模式（高级功能）

`Framework` 封装独立字典管理器、预加载、策略分发和指标。它不是所有历史扩展接口都已接通的通用框架。

并发相关配置已接入：`Config.Performance.MaxConcurrency` 限制 worker 数（0 = 按 GOMAXPROCS），`BatchOptions.Concurrency` 覆盖单次调用的 worker 数，每个 worker 至少分到 256 个元素，`TranslateWithOptions` 的 `Parallel` 与 `SkipCache` 都会生效（`SkipCache` 只跳过本次调用的结果缓存）。仍为保留字段：`Performance.DBPoolSize`（已标 Deprecated——连接池请在自己的 `*sql.DB` 上设置 `SetMaxOpenConns`）、`TranslateOptions.BatchMode`，以及 `Framework.Translate` 中除 `Strategy` 外的字段。`ParallelThreshold` 用于 `TranslateBatch`，`WithParallel`/`BatchTranslate` 使用已说明的 10 元素阈值。插件由 `Framework.Init` 初始化，但 `Plugin.Execute` 与已注册工厂不自动调用。中间件只在 `TranslateWithOptions`（包括 Framework 默认路径）调用级执行，不是自动填充字段信息的逐字段事件；普通 `Translate` 不运行中间件。

### 核心优势

- 🚀 **高性能**：批量查询优化、预加载、智能缓存、并行处理
- 🔌 **已有扩展点**：调用级中间件、插件初始化、显式策略分发；其他声明保留兼容，不代表自动接入
- 🎨 **高自定义**：灵活配置、自定义缓存、自定义翻译器

### 快速开始

```go
// 1. 配置框架
config := &dict.Config{
    Performance: dict.PerformanceConfig{
        BatchQueryThreshold: 10,
        ParallelThreshold:   4096, // 实测交叉点：低于此值并行比顺序慢
    },
    Cache: dict.CacheConfig{
        Enabled:   true,
        TTL:      3600,
        MaxEntries: 50000,
    },
}
dict.SetConfig(config)

// 2. 创建实例并注册到该实例；GetFramework 不会随 SetConfig 重建
framework := dict.NewFramework(config)
framework.RegisterDict("sex", map[string]string{"1": "男", "2": "女"})
if err := framework.Init(); err != nil { panic(err) }
if err := framework.Translate(&user); err != nil { panic(err) }
```

### 详细文档

查看 [docs/framework.md](docs/framework.md) 了解完整的框架功能和使用方法。

### 框架示例

```bash
cd examples/framework
go run main.go
```

## 文档索引

| 文档 | 内容 |
| --- | --- |
| [docs/architecture.md](docs/architecture.md) | 文件职责、依赖方向、初始化顺序、并发模型、新增代码放哪里 |
| [docs/framework.md](docs/framework.md) | Framework 模式（预加载、策略、中间件、监控）与执行边界 |
| [docs/performance.md](docs/performance.md) | 性能测量方法、实测快照与结论 |
| [docs/compatibility.md](docs/compatibility.md) | 兼容承诺、版本策略、发布验收清单、已记录的行为变更 |
| [docs/roadmap.md](docs/roadmap.md) | 非承诺的路线图与待评估事项 |
| [docs/architecture-assessment-v1.4.md](docs/architecture-assessment-v1.4.md) | v1.4.0 架构可行性评估：状态所有权、缺陷清单、目标架构、兼容性与迁移 |
| [docs/api-contract-v1.4.md](docs/api-contract-v1.4.md) | v1.4.0 公开 API 契约（设计稿：模式、构造、注册、配置、缓存、错误与并发语义） |
| [docs/migration-v1.4.md](docs/migration-v1.4.md) | v1.4.0 迁移指南（Legacy 零迁移 / Isolated 步骤与检查清单） |
| [docs/release-notes-v1.4.0.md](docs/release-notes-v1.4.0.md) | v1.4.0 发布说明（候选） |
| [docs/adr/](docs/adr/) | 架构决策记录（ADR） |

## License

MIT
