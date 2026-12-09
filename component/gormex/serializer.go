package gormex

import (
	"context"
	"errors"
	"fmt"
	"reflect"

	"gorm.io/gorm/schema"
)

const (
	// Argon2idSerializerName 是 GORM 标签 serializer:argon2id 使用的注册名称。
	// EncryptedSerializerName 是 EncryptedSerializer 的默认注册名称。
	Argon2idSerializerName  = "argon2id"
	argon2idPrefix          = "$argon2id$"
	EncryptedSerializerName = "encrypted"
)

var _ = schema.SerializerInterface(&EncryptedSerializer{})

// EncryptedSerializer 在 GORM 读写字段时调用加解密函数。
// 空值和空字符串会按原样保存，避免对无内容的数据执行加解密。
type EncryptedSerializer struct {
	EncryptFunc func(context.Context, string) (string, error)
	DecryptFunc func(context.Context, string) (string, error)
}

// Value 将字段值转换为数据库值；非字符串类型按原有约定返回 nil。
func (s EncryptedSerializer) Value(ctx context.Context,
	field *schema.Field,
	dst reflect.Value,
	fieldValue interface{}) (interface{}, error) {
	if fieldValue == nil {
		return nil, nil
	}
	plain, ok := fieldValue.(string)
	if !ok {
		return nil, nil
	}
	if plain == "" {
		return "", nil
	}
	if s.EncryptFunc == nil {
		return nil, errors.New("gormex: EncryptFunc 未配置")
	}
	return s.EncryptFunc(ctx, plain)
}

// Scan 将数据库中的密文解密后写入目标字段。
func (s EncryptedSerializer) Scan(ctx context.Context,
	field *schema.Field,
	dst reflect.Value,
	dbValue interface{}) error {
	if dbValue == nil {
		return nil
	}
	var cipherText string
	switch v := dbValue.(type) {
	case string:
		cipherText = v
	case []byte:
		cipherText = string(v)
	default:
		return nil
	}
	if field == nil || field.Set == nil {
		return errors.New("gormex: EncryptedSerializer 字段未初始化")
	}
	if cipherText == "" {
		return field.Set(ctx, dst, "")
	}
	if s.DecryptFunc == nil {
		return errors.New("gormex: DecryptFunc 未配置")
	}
	plain, err := s.DecryptFunc(ctx, cipherText)
	if err != nil {
		return err
	}
	return field.Set(ctx, dst, plain)
}

// RegisterEncryptedSerializer 使用指定加解密函数注册 EncryptedSerializer。
// 注册后可以通过 gorm 标签 serializer:encrypted 使用：
//
//	gormex.RegisterEncryptedSerializer(gormex.EncryptedSerializerName, encrypt, decrypt)
//
//	type User struct {
//		Secret string `gorm:"serializer:encrypted;type:text"`
//	}
func RegisterEncryptedSerializer(name string, encryptFunc, decryptFunc func(context.Context, string) (string, error)) {
	if name == "" {
		name = EncryptedSerializerName
	}
	schema.RegisterSerializer(name, EncryptedSerializer{
		EncryptFunc: encryptFunc,
		DecryptFunc: decryptFunc,
	})
}

// Argon2idSerializer 实现 GORM serializer 接口。
//
// 用法：
//
//	type User struct {
//		ID       uint
//		Password string `gorm:"serializer:argon2id;type:varchar(255)"`
//	}
//
// 空字符串会原样保存；已经是合法 Argon2id PHC 字符串的值不会重复哈希。
type Argon2idSerializer struct {
	Config Argon2idConfig
}

var _ schema.SerializerInterface = Argon2idSerializer{}

func init() {
	schema.RegisterSerializer(Argon2idSerializerName, Argon2idSerializer{})
}

// Value 将明文密码转换为 Argon2id PHC 字符串。
func (s Argon2idSerializer) Value(_ context.Context, _ *schema.Field, _ reflect.Value, fieldValue interface{}) (interface{}, error) {
	value, ok := passwordStringValue(fieldValue)
	if !ok {
		return nil, fmt.Errorf("gormex: Argon2idSerializer 不支持字段类型 %T", fieldValue)
	}
	return hashPasswordForStorage(value, s.Config)
}

// Scan 将数据库中的 Argon2id PHC 字符串写回字段。
func (s Argon2idSerializer) Scan(ctx context.Context, field *schema.Field, dst reflect.Value, dbValue interface{}) error {
	if dbValue == nil {
		return nil
	}
	value, err := passwordDBString(dbValue)
	if err != nil {
		return err
	}
	if field == nil || field.Set == nil {
		return errors.New("gormex: Argon2idSerializer 字段未初始化")
	}
	return field.Set(ctx, dst, value)
}
