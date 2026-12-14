package dict

// 初始化测试数据
func initTestData() {
	// 注册字典
	RegisterDict("status", map[string]string{
		"1": "启用",
		"0": "禁用",
		"2": "待审核",
		"3": "已拒绝",
	})

	RegisterDict("sex", map[string]string{
		"1": "男",
		"2": "女",
		"0": "未知",
	})

	RegisterDict("type", map[string]string{
		"1": "类型A",
		"2": "类型B",
		"3": "类型C",
	})

	// 注册枚举
	RegisterEnum("priority", map[string]string{
		"high":   "高优先级",
		"medium": "中优先级",
		"low":    "低优先级",
	})
}

// 测试结构体
type TestUser struct {
	ID           int
	Status       string `dict:"status" dictField:"StatusName"`
	StatusName   string
	Sex          string `dict:"sex" dictField:"SexName"`
	SexName      string
	Type         string `dict:"type" dictField:"TypeName"`
	TypeName     string
	Priority     string `enum:"priority" dictField:"PriorityName"`
	PriorityName string
}
type TestUserNested struct {
	ID         int
	Status     string `dict:"status" dictField:"StatusName"`
	StatusName string
	User       TestUser
	Device     TestDevice
}
type TestDevice struct {
	Status     string `dict:"status" dictField:"StatusName"`
	StatusName string
	Type       string `dict:"type" dictField:"TypeName"`
	TypeName   string
}
