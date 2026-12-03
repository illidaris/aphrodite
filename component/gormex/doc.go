// Package gormex 提供 GORM 仓储、事务、字段序列化和密码安全存储等通用能力。
//
// # 密码自动 Argon2id
//
// 使用 serializer:argon2id 可以让普通 string 字段在 GORM 写入时自动生成
// Argon2id PHC 哈希：
//
//	type User struct {
//		ID       uint
//		Password string `gorm:"serializer:argon2id;type:varchar(255)"`
//	}
//
//	if err := db.Create(&User{Password: "p@ssw0rd"}).Error; err != nil {
//		return err
//	}
//
// 从数据库读取后，Password 字段保存的是哈希值，可以使用以下方式校验：
//
//	ok, err := gormex.VerifyArgon2id("p@ssw0rd", user.Password)
//
// # Password 类型
//
// 也可以直接使用 gormex.Password：
//
//	type User struct {
//		ID       uint
//		Password gormex.Password `gorm:"type:varchar(255)"`
//	}
//
// 读取数据库后可直接校验：
//
//	ok, err := user.Password.Verify("p@ssw0rd")
//
// Password 的 JSON 输出和 String 输出均已脱敏，原始哈希可通过 Hash 获取。
//
// # 自定义 Argon2id 参数
//
//	config := gormex.Argon2idConfig{
//		Memory:      64 * 1024,
//		Iterations:  3,
//		Parallelism: 2,
//		SaltLength:  16,
//		KeyLength:   32,
//	}
//	password, err := gormex.NewPasswordWithConfig("p@ssw0rd", config)
//
// # 字段加密
//
// EncryptedSerializer 可配合业务自己的加解密函数使用。先注册，再通过
// serializer:encrypted 标签启用：
//
//	gormex.RegisterEncryptedSerializer(
//		gormex.EncryptedSerializerName,
//		func(ctx context.Context, value string) (string, error) {
//			return encrypt(value)
//		},
//		func(ctx context.Context, value string) (string, error) {
//			return decrypt(value)
//		},
//	)
//
//	type User struct {
//		Secret string `gorm:"serializer:encrypted;type:text"`
//	}
//
// 空字符串会原样保存；密码值已经是合法 Argon2id 哈希时不会重复哈希。
package gormex
