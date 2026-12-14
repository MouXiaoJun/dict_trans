package dict

import (
	"strconv"
	"strings"
)

// builtinMaskFormats 内置脱敏格式（所有管理器共享，只读）：
// 覆盖国内业务最常见的敏感字段。所有格式按 rune 处理，中文不截断。
var builtinMaskFormats = map[string]MaskFormatter{
	"phone":    maskKeepBoth(3, 4), // 手机号：138****8000
	"idcard":   maskKeepBoth(6, 4), // 身份证：110101********1234
	"bankcard": maskKeepBoth(4, 4), // 银行卡：6222********1234
	"address":  maskKeepBoth(6, 0), // 地址：保留前 6 个字符
	"email":    maskEmail,          // 邮箱：a***@b.com
	"name":     maskName,           // 姓名：张* / 张**
	"password": maskAll,            // 密码/密钥：全部掩掉
	"*":        maskAll,            // 通配：全部掩掉
}

// maskKeepBoth 保留前 head 与后 tail 个字符（按 rune 计），中间掩掉；
// 字符串太短（不足首尾之和）时全部掩掉。
func maskKeepBoth(head, tail int) MaskFormatter {
	return func(s string) string {
		r := []rune(s)
		if head >= len(r) || tail >= len(r)-head {
			return strings.Repeat("*", len(r))
		}
		return string(r[:head]) + strings.Repeat("*", len(r)-head-tail) + string(r[len(r)-tail:])
	}
}

// maskEmail 本地部分保留首字符，域名保留：zhangsan@example.com → z*******@example.com。
func maskEmail(s string) string {
	at := strings.IndexByte(s, '@')
	if at < 0 {
		return maskAll(s)
	}
	local, domain := s[:at], s[at:]
	r := []rune(local)
	if len(r) <= 1 {
		return "*" + domain
	}
	return string(r[:1]) + strings.Repeat("*", len(r)-1) + domain
}

// maskName 保留首字符，其余掩掉：张三 → 张*，张三四 → 张**。
// 单字符姓名也要掩掉（旧版本 len<=1 直接返回原文，等于泄露）。
func maskName(s string) string {
	r := []rune(s)
	switch len(r) {
	case 0:
		return ""
	case 1:
		return "*"
	}
	return string(r[:1]) + strings.Repeat("*", len(r)-1)
}

// maskAll 全部掩掉（保留原长度）。
func maskAll(s string) string {
	return strings.Repeat("*", len([]rune(s)))
}

// parseMaskKeep 解析 "3,4" 形式的通用保留参数。
func parseMaskKeep(tag string) (head, tail int, ok bool) {
	parts := strings.Split(tag, ",")
	if len(parts) != 2 {
		return 0, 0, false
	}
	h, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
	ta, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err1 != nil || err2 != nil || h < 0 || ta < 0 {
		return 0, 0, false
	}
	return h, ta, true
}
