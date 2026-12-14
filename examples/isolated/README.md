# 隔离实例示例（v1.4.0）

演示多租户 / 多数据源场景：

- 两个 `NewIsolatedManager` 各自拥有枚举、字典表后端与配置，互不干扰；
- 包级 `RegisterEnum` / `RegisterDictTableTranslator` **不会**污染隔离实例；
- `NewFrameworkWithManager` 组合隔离实例，提供预加载与指标；
- `nil` 与未初始化的 manager 会被明确拒绝（不回落 Legacy）。

```bash
cd examples && go run ./isolated
```

真实项目里把 `tenantDictTable` 换成
`dict.CreateDictTableTranslatorFromDB(db, "sys_dict")`，并按租户注册即可。
