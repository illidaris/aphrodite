package dependency

import (
	"context"
	"time"
)

// IBaseCache 定义 L1/L2 缓存共用的基础操作。
type IBaseCache interface {
	// Get 根据键获取缓存值，未命中时返回 nil。
	Get(key string) any

	// Set 写入缓存并设置相对过期时间。
	Set(key string, val any, timeout time.Duration) error

	// Delete 删除指定键的缓存。
	Delete(key string) error
}

// ICache 定义 L2 分布式缓存需要具备的完整操作。
type ICache interface {
	IBaseCache

	// TTL 返回键的剩余有效期，键不存在时返回 0。
	TTL(key string) time.Duration

	// SetNX 仅在键不存在时写入，返回是否写入成功。
	SetNX(key string, val any, timeout time.Duration) (bool, error)

	// IsExist 判断键是否存在。
	IsExist(key string) bool
}

// ILuaCache 定义支持 Lua 脚本的缓存操作。
type ILuaCache interface {
	Eval(script string, keys []string, args ...any) (any, error)
	EvalContext(ctx context.Context, script string, keys []string, args ...any) (any, error)
	Delete(key string) (int64, error)
	DeleteContext(ctx context.Context, key string) (int64, error)
	Get(key string) (string, error)
	GetContext(ctx context.Context, key string) (string, error)
}
