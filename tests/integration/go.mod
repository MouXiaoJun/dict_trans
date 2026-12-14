// 独立 Module：MySQL 集成测试专用，不进入主 Module 的依赖图。
module github.com/MouXiaoJun/dict_trans/tests/integration

go 1.21

require (
	github.com/MouXiaoJun/dict_trans v0.0.0
	github.com/go-sql-driver/mysql v1.8.1
)

require filippo.io/edwards25519 v1.1.0 // indirect

replace github.com/MouXiaoJun/dict_trans => ../..
