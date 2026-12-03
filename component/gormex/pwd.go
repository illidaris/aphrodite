package gormex

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strconv"
	"strings"

	"golang.org/x/crypto/argon2"
	"gorm.io/gorm/schema"
)

// Argon2idConfig 定义 Argon2id 哈希参数。
// 字段全部为零值时使用 DefaultArgon2idConfig。
type Argon2idConfig struct {
	Memory      uint32 // 内存开销，单位 KiB
	Iterations  uint32 // 迭代次数
	Parallelism uint8  // 并行度
	SaltLength  uint32 // 盐长度
	KeyLength   uint32 // 摘要长度
}

// DefaultArgon2idConfig 返回推荐的 Argon2id 默认参数。
func DefaultArgon2idConfig() Argon2idConfig {
	return Argon2idConfig{
		Memory:      19 * 1024,
		Iterations:  2,
		Parallelism: 1,
		SaltLength:  16,
		KeyLength:   32,
	}
}

// Password 是可直接用作 GORM 模型字段的密码类型。
//
// 用法：
//
//	type User struct {
//		ID       uint
//		Password gormex.Password `gorm:"type:varchar(255)"`
//	}
//
// 写入数据库时自动生成 Argon2id 哈希，从数据库读取后字段保存哈希值。
type Password string

var _ schema.SerializerInterface = (*Password)(nil)

// String 返回脱敏字符串，避免密码哈希被日志或格式化输出泄露。
func (p Password) String() string {
	return "[REDACTED]"
}

// Hash 返回数据库中的原始密码哈希值。
func (p Password) Hash() string {
	return string(p)
}

// MarshalJSON 防止序列化返回给前端时意外泄露密码哈希。
func (p Password) MarshalJSON() ([]byte, error) {
	return []byte(`""`), nil
}

// IsHashed 判断当前值是否为合法的 Argon2id PHC 字符串。
func (p Password) IsHashed() bool {
	return IsArgon2idHash(string(p))
}

// Verify 校验明文密码是否与当前 Argon2id 哈希匹配。
func (p Password) Verify(password string) (bool, error) {
	return VerifyArgon2id(password, string(p))
}

// NewPassword 使用默认 Argon2id 参数生成 Password。
func NewPassword(password string) (Password, error) {
	return NewPasswordWithConfig(password, Argon2idConfig{})
}

// NewPasswordWithConfig 使用指定 Argon2id 参数生成 Password。
func NewPasswordWithConfig(password string, config Argon2idConfig) (Password, error) {
	hashed, err := HashArgon2idWithConfig(password, config)
	if err != nil {
		return "", err
	}
	return Password(hashed), nil
}

// Value 将 Password 中的明文转换为 Argon2id PHC 字符串。
func (p *Password) Value(_ context.Context, _ *schema.Field, _ reflect.Value, fieldValue interface{}) (interface{}, error) {
	value, ok := passwordStringValue(fieldValue)
	if !ok {
		return nil, fmt.Errorf("gormex: Password 不支持字段类型 %T", fieldValue)
	}
	return hashPasswordForStorage(value, Argon2idConfig{})
}

// Scan 将数据库中的密码哈希写入 Password。
func (p *Password) Scan(_ context.Context, _ *schema.Field, _ reflect.Value, dbValue interface{}) error {
	if dbValue == nil {
		*p = ""
		return nil
	}
	value, err := passwordDBString(dbValue)
	if err != nil {
		return err
	}
	*p = Password(value)
	return nil
}

// HashArgon2id 使用默认参数生成 Argon2id PHC 字符串。
func HashArgon2id(password string) (string, error) {
	return HashArgon2idWithConfig(password, Argon2idConfig{})
}

// HashArgon2idWithConfig 使用指定参数生成 Argon2id PHC 字符串。
func HashArgon2idWithConfig(password string, config Argon2idConfig) (string, error) {
	config, err := normalizeArgon2idConfig(config)
	if err != nil {
		return "", err
	}

	salt := make([]byte, config.SaltLength)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return "", err
	}
	digest := argon2.IDKey([]byte(password), salt, config.Iterations, config.Memory, config.Parallelism, config.KeyLength)
	return fmt.Sprintf(
		"%sv=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2idPrefix,
		argon2.Version,
		config.Memory,
		config.Iterations,
		config.Parallelism,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(digest),
	), nil
}

// VerifyArgon2id 校验明文密码与 Argon2id PHC 字符串是否匹配。
// 密码不匹配时返回 false、nil；哈希格式错误时返回 false、error。
func VerifyArgon2id(password, encodedHash string) (bool, error) {
	parsed, err := parseArgon2idHash(encodedHash)
	if err != nil {
		return false, err
	}
	digest := argon2.IDKey(
		[]byte(password),
		parsed.salt,
		parsed.config.Iterations,
		parsed.config.Memory,
		parsed.config.Parallelism,
		parsed.config.KeyLength,
	)
	return subtle.ConstantTimeCompare(digest, parsed.digest) == 1, nil
}

// IsArgon2idHash 判断字符串是否为可解析的 Argon2id PHC 哈希。
func IsArgon2idHash(encodedHash string) bool {
	_, err := parseArgon2idHash(encodedHash)
	return err == nil
}

type parsedArgon2idHash struct {
	config Argon2idConfig
	salt   []byte
	digest []byte
}

func parseArgon2idHash(encodedHash string) (parsedArgon2idHash, error) {
	var parsed parsedArgon2idHash
	parts := strings.Split(encodedHash, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" {
		return parsed, errors.New("gormex: 无效的 Argon2id PHC 格式")
	}

	version, err := parsePHCValue(parts[2], "v")
	if err != nil || version != argon2.Version {
		return parsed, fmt.Errorf("gormex: 不支持的 Argon2id 版本 %q", parts[2])
	}

	config := Argon2idConfig{}
	for _, item := range strings.Split(parts[3], ",") {
		pair := strings.SplitN(item, "=", 2)
		if len(pair) != 2 {
			return parsed, errors.New("gormex: 无效的 Argon2id 参数")
		}
		value, parseErr := strconv.ParseUint(pair[1], 10, 32)
		if parseErr != nil {
			return parsed, fmt.Errorf("gormex: 无效的 Argon2id 参数 %s", item)
		}
		switch pair[0] {
		case "m":
			config.Memory = uint32(value)
		case "t":
			config.Iterations = uint32(value)
		case "p":
			if value == 0 || value > 255 {
				return parsed, errors.New("gormex: 无效的 Argon2id 并行度")
			}
			config.Parallelism = uint8(value)
		default:
			return parsed, fmt.Errorf("gormex: 未知的 Argon2id 参数 %s", pair[0])
		}
	}
	if config.Memory == 0 || config.Iterations == 0 || config.Parallelism == 0 {
		return parsed, errors.New("gormex: 缺少 Argon2id 参数")
	}
	if config.Memory < 8*uint32(config.Parallelism) {
		return parsed, errors.New("gormex: Argon2id 内存参数小于最小值")
	}

	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(salt) == 0 {
		return parsed, errors.New("gormex: 无效的 Argon2id 盐")
	}
	digest, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(digest) == 0 {
		return parsed, errors.New("gormex: 无效的 Argon2id 摘要")
	}
	config.SaltLength = uint32(len(salt))
	config.KeyLength = uint32(len(digest))
	parsed.config = config
	parsed.salt = salt
	parsed.digest = digest
	return parsed, nil
}

func parsePHCValue(value, key string) (int, error) {
	prefix := key + "="
	if !strings.HasPrefix(value, prefix) {
		return 0, fmt.Errorf("gormex: 无效的 Argon2id 参数 %s", value)
	}
	return strconv.Atoi(strings.TrimPrefix(value, prefix))
}

func normalizeArgon2idConfig(config Argon2idConfig) (Argon2idConfig, error) {
	if config == (Argon2idConfig{}) {
		config = DefaultArgon2idConfig()
	}
	if config.Parallelism == 0 {
		return config, errors.New("gormex: Argon2id 并行度必须大于 0")
	}
	if config.Memory < 8*uint32(config.Parallelism) {
		return config, errors.New("gormex: Argon2id 内存参数小于最小值")
	}
	if config.Iterations == 0 {
		return config, errors.New("gormex: Argon2id 迭代次数必须大于 0")
	}
	if config.SaltLength == 0 {
		return config, errors.New("gormex: Argon2id 盐长度必须大于 0")
	}
	if config.KeyLength == 0 {
		return config, errors.New("gormex: Argon2id 摘要长度必须大于 0")
	}
	return config, nil
}

func hashPasswordForStorage(password string, config Argon2idConfig) (string, error) {
	if password == "" {
		return "", nil
	}
	if IsArgon2idHash(password) {
		return password, nil
	}
	return HashArgon2idWithConfig(password, config)
}

func passwordStringValue(value interface{}) (string, bool) {
	switch v := value.(type) {
	case string:
		return v, true
	case Password:
		return string(v), true
	case *Password:
		if v == nil {
			return "", false
		}
		return string(*v), true
	case *string:
		if v == nil {
			return "", false
		}
		return *v, true
	default:
		return "", false
	}
}

func passwordDBString(value interface{}) (string, error) {
	switch v := value.(type) {
	case string:
		return v, nil
	case []byte:
		return string(v), nil
	default:
		return "", fmt.Errorf("gormex: 不支持的密码数据库类型 %T", value)
	}
}
