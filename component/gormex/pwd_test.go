package gormex

import (
	"context"
	"database/sql/driver"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

var testPwdConfig = Argon2idConfig{
	Memory:      64,
	Iterations:  1,
	Parallelism: 1,
	SaltLength:  16,
	KeyLength:   32,
}

func TestHashArgon2idAndVerify(t *testing.T) {
	hash, err := HashArgon2idWithConfig("p@ssw0rd", testPwdConfig)
	if err != nil {
		t.Fatalf("HashArgon2idWithConfig() error = %v", err)
	}
	if !IsArgon2idHash(hash) {
		t.Fatalf("IsArgon2idHash(%q) = false", hash)
	}
	matched, err := VerifyArgon2id("p@ssw0rd", hash)
	if err != nil || !matched {
		t.Fatalf("VerifyArgon2id() = %v, %v; want true, nil", matched, err)
	}
	matched, err = VerifyArgon2id("wrong", hash)
	if err != nil || matched {
		t.Fatalf("VerifyArgon2id(wrong) = %v, %v; want false, nil", matched, err)
	}
}

func TestPasswordValueScanAndJSON(t *testing.T) {
	ctx := context.Background()
	password := Password("p@ssw0rd")
	value, err := password.Value(ctx, nil, reflect.Value{}, password)
	if err != nil {
		t.Fatalf("Password.Value() error = %v", err)
	}
	hash, ok := value.(string)
	if !ok || !IsArgon2idHash(hash) {
		t.Fatalf("Password.Value() = %#v, want Argon2id hash string", value)
	}

	stored := Password(hash)
	matched, err := stored.Verify("p@ssw0rd")
	if err != nil || !matched {
		t.Fatalf("Password.Verify() = %v, %v; want true, nil", matched, err)
	}
	if stored.Hash() != hash {
		t.Fatalf("Password.Hash() = %q, want %q", stored.Hash(), hash)
	}
	if stored.String() != "[REDACTED]" {
		t.Fatalf("Password.String() = %q, want [REDACTED]", stored.String())
	}
	payload, err := json.Marshal(stored)
	if err != nil {
		t.Fatalf("json.Marshal(Password) error = %v", err)
	}
	if string(payload) != `""` {
		t.Fatalf("json.Marshal(Password) = %s, want empty string", payload)
	}

	var scanned Password
	if err := scanned.Scan(ctx, nil, reflect.Value{}, []byte(hash)); err != nil {
		t.Fatalf("Password.Scan() error = %v", err)
	}
	if scanned != stored {
		t.Fatalf("Password.Scan() = %q, want %q", scanned, stored)
	}
}

func TestNewPasswordWithConfig(t *testing.T) {
	password, err := NewPasswordWithConfig("p@ssw0rd", testPwdConfig)
	if err != nil {
		t.Fatalf("NewPasswordWithConfig() error = %v", err)
	}
	if !password.IsHashed() {
		t.Fatalf("NewPasswordWithConfig() = %q, want Argon2id hash", password)
	}
	matched, err := password.Verify("p@ssw0rd")
	if err != nil || !matched {
		t.Fatalf("Password.Verify() = %v, %v; want true, nil", matched, err)
	}
}

func TestArgon2idSerializer(t *testing.T) {
	ctx := context.Background()
	serializer := Argon2idSerializer{Config: testPwdConfig}
	value, err := serializer.Value(ctx, nil, reflect.Value{}, "p@ssw0rd")
	if err != nil {
		t.Fatalf("Argon2idSerializer.Value() error = %v", err)
	}
	hash, ok := value.(string)
	if !ok || !IsArgon2idHash(hash) {
		t.Fatalf("Argon2idSerializer.Value() = %#v, want hash", value)
	}
	value, err = serializer.Value(ctx, nil, reflect.Value{}, hash)
	if err != nil || value != hash {
		t.Fatalf("Argon2idSerializer.Value(existing hash) = %#v, %v", value, err)
	}
	value, err = serializer.Value(ctx, nil, reflect.Value{}, "")
	if err != nil || value != "" {
		t.Fatalf("Argon2idSerializer.Value(empty) = %#v, %v", value, err)
	}

	var got string
	field := &schema.Field{Set: func(_ context.Context, _ reflect.Value, value interface{}) error {
		got = value.(string)
		return nil
	}}
	if err := serializer.Scan(ctx, field, reflect.Value{}, hash); err != nil {
		t.Fatalf("Argon2idSerializer.Scan() error = %v", err)
	}
	if got != hash {
		t.Fatalf("Argon2idSerializer.Scan() = %q, want %q", got, hash)
	}
}

type argon2idSerializerModel struct {
	ID       uint
	Password string `gorm:"column:password;serializer:argon2id;type:varchar(255)"`
}

type argon2idPasswordModel struct {
	ID       uint
	Password Password `gorm:"column:password;type:varchar(255)"`
}

type argon2idValueMatcher struct {
	password string
}

func (m argon2idValueMatcher) Match(value driver.Value) bool {
	hash, ok := value.(string)
	if !ok {
		return false
	}
	matched, err := VerifyArgon2id(m.password, hash)
	return err == nil && matched
}

func TestGormCreateAutomaticallyUsesArgon2id(t *testing.T) {
	t.Run("serializer", func(t *testing.T) {
		db, mock := newPwdTestDB(t)
		mock.ExpectExec("INSERT INTO `argon2id_serializer_models`").
			WithArgs(argon2idValueMatcher{password: "p@ssw0rd"}).
			WillReturnResult(sqlmock.NewResult(1, 1))
		if err := db.Table("argon2id_serializer_models").Create(&argon2idSerializerModel{Password: "p@ssw0rd"}).Error; err != nil {
			t.Fatalf("Create() error = %v", err)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("password type", func(t *testing.T) {
		db, mock := newPwdTestDB(t)
		mock.ExpectExec("INSERT INTO `argon2id_password_models`").
			WithArgs(argon2idValueMatcher{password: "p@ssw0rd"}).
			WillReturnResult(sqlmock.NewResult(1, 1))
		if err := db.Table("argon2id_password_models").Create(&argon2idPasswordModel{Password: Password("p@ssw0rd")}).Error; err != nil {
			t.Fatalf("Create() error = %v", err)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatal(err)
		}
	})
}

func newPwdTestDB(t *testing.T) (*gorm.DB, sqlmock.Sqlmock) {
	t.Helper()
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New() error = %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	db, err := gorm.Open(mysql.New(mysql.Config{
		Conn:                      sqlDB,
		SkipInitializeWithVersion: true,
	}), &gorm.Config{SkipDefaultTransaction: true})
	if err != nil {
		t.Fatalf("gorm.Open() error = %v", err)
	}
	return db, mock
}

func TestArgon2idEdgeCases(t *testing.T) {
	ctx := context.Background()
	serializer := Argon2idSerializer{Config: testPwdConfig}

	value, err := serializer.Value(ctx, nil, reflect.Value{}, "")
	if err != nil || value != "" {
		t.Fatalf("empty serializer value = %#v, %v; want empty string, nil", value, err)
	}
	var password Password
	value, err = password.Value(ctx, nil, reflect.Value{}, password)
	if err != nil || value != "" {
		t.Fatalf("empty Password value = %#v, %v; want empty string, nil", value, err)
	}

	if _, err := serializer.Value(ctx, nil, reflect.Value{}, 42); err == nil {
		t.Fatal("unsupported serializer field type error = nil")
	}
	if err := password.Scan(ctx, nil, reflect.Value{}, nil); err != nil || password != "" {
		t.Fatalf("Password.Scan(nil) = %q, %v; want empty, nil", password, err)
	}

	if _, err := VerifyArgon2id("p@ssw0rd", "invalid-hash"); err == nil {
		t.Fatal("VerifyArgon2id() invalid hash error = nil")
	}
}

func TestArgon2idInvalidConfig(t *testing.T) {
	config := Argon2idConfig{
		Memory:      1,
		Iterations:  1,
		Parallelism: 1,
		SaltLength:  16,
		KeyLength:   32,
	}
	if _, err := HashArgon2idWithConfig("p@ssw0rd", config); err == nil {
		t.Fatal("HashArgon2idWithConfig() error = nil, want invalid memory error")
	}
	if DefaultArgon2idConfig().Memory == 0 {
		t.Fatal("DefaultArgon2idConfig().Memory = 0")
	}
}
