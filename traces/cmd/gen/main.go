// Command gen 从真实的 MySQL 表生成 GORM 的 model 与类型安全 query。
// 用法（在 logs 或 traces 目录）：go run ./cmd/gen
package main

import (
	"fmt"
	"os"
	"time"

	"gorm.io/driver/mysql"
	"gorm.io/gen"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func main() {
	dsn := os.Getenv("GEN_DSN")
	if dsn == "" {
		dsn = "root:rootpass@tcp(127.0.0.1:3309)/logstudy?parseTime=true&charset=utf8mb4&loc=Local"
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		panic(err)
	}
	g := gen.NewGenerator(gen.Config{
		OutPath:           "query",
		ModelPkgPath:      "model",
		Mode:              gen.WithDefaultQuery | gen.WithQueryInterface,
		FieldWithIndexTag: true,
		FieldWithTypeTag:  true,
	})
	g.UseDB(db)
	g.ApplyBasic(g.GenerateAllTable()...)
	g.Execute()
	fmt.Println("GORM Gen done at", time.Now().Format(time.RFC3339))
}
