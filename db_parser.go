package dict

import (
	"strings"
)

// parseDBTagParts 解析 db 标签，返回 table / keyField / valueField（缺失的为空串）。
// 支持两种写法：`user:id:name` 与 `table=user,key=id,value=name`。
func parseDBTagParts(tag string) (table, keyField, valueField string) {
	if tag == "" {
		return "", "", ""
	}
	// 简化格式 "table:key:value"
	if strings.Contains(tag, ":") && !strings.Contains(tag, "=") {
		parts := strings.Split(tag, ":")
		if len(parts) == 3 {
			return strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1]), strings.TrimSpace(parts[2])
		}
		return "", "", ""
	}
	// 完整格式 "table=user,key=id,value=name"
	for _, part := range strings.Split(tag, ",") {
		part = strings.TrimSpace(part)
		switch {
		case strings.HasPrefix(part, "table="):
			table = strings.TrimPrefix(part, "table=")
		case strings.HasPrefix(part, "key="):
			keyField = strings.TrimPrefix(part, "key=")
		case strings.HasPrefix(part, "value="):
			valueField = strings.TrimPrefix(part, "value=")
		}
	}
	return table, keyField, valueField
}

// parseDBTag 解析数据库翻译标签（包级：绑定默认 db 后端管理器）。
// 格式: db:"table=user,key=id,value=name" 或 db:"user:id:name"（简化格式）.
func parseDBTag(tag string) Translator {
	table, keyField, valueField := parseDBTagParts(tag)
	if table == "" || keyField == "" || valueField == "" {
		return nil
	}
	return createDBTranslator(table, keyField, valueField)
}

// parseDBTag 实例方法版本：绑定的后端管理器属于该 manager（Isolated 隔离用）。
func (dm *DictManager) parseDBTag(tag string) Translator {
	table, keyField, valueField := parseDBTagParts(tag)
	if table == "" || keyField == "" || valueField == "" {
		return nil
	}
	return dm.createDBTranslator(table, keyField, valueField)
}

// splitDBTag 与 parseDBTagParts 相同，但返回 ok（三段齐全）。
func splitDBTag(tag string) (table, keyField, valueField string, ok bool) {
	table, keyField, valueField = parseDBTagParts(tag)
	return table, keyField, valueField, table != "" && keyField != "" && valueField != ""
}
