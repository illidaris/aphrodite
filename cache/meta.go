package cache

import (
	"context"
	"encoding/json"
	"sync"

	"github.com/dgraph-io/ristretto/v2"
)

var (
	// localCacheMu 保护进程内共享 L1 缓存的创建和关闭。
	localCacheMu sync.Mutex
	// localCache 是进程内共享的 ristretto L1 缓存实例。
	localCache *LocalCache
)

// NewLocalCacheFromRistretto 创建或返回进程内共享的 ristretto L1 缓存。
// 多次调用只会初始化一次；初始化失败时返回 nil，Shell 会退化为仅使用 L2。
func NewLocalCacheFromRistretto() *LocalCache {
	localCacheMu.Lock()
	defer localCacheMu.Unlock()

	if localCache != nil {
		return localCache
	}

	core, err := ristretto.NewCache(&ristretto.Config[string, string]{
		NumCounters: 1e7,     // 跟踪约 1000 万个键的访问频率。
		MaxCost:     1 << 30, // 最大成本为 1GB，Set 时按键值字节数计费。
		BufferItems: 64,      // 每个 Get 缓冲区包含的键数量。
	})
	if err != nil {
		logger().Error(context.Background(), "创建 ristretto 本地缓存失败: %v", err)
		return nil
	}

	localCache = &LocalCache{Core: core}
	return localCache
}

// Close 关闭并释放进程内共享的 L1 缓存，关闭后可以重新创建。
func Close() {
	localCacheMu.Lock()
	defer localCacheMu.Unlock()

	if localCache != nil && localCache.Core != nil {
		localCache.Core.Close()
	}
	localCache = nil
}

// DecodeShellCacheValue 将缓存值反序列化为目标类型。
// 缓存值支持 JSON 字符串或已经是目标类型的值；未命中、空值或反序列化失败时返回 false。
func DecodeShellCacheValue[T any](raw any) (T, bool) {
	var zero T
	if raw == nil {
		return zero, false
	}

	if jsonStr, ok := raw.(string); ok {
		if jsonStr == "" {
			return zero, false
		}
		var response T
		if err := json.Unmarshal([]byte(jsonStr), &response); err != nil {
			logger().Warn(context.Background(), "缓存反序列化失败: %s", err.Error())
			return zero, false
		}
		return response, true
	}

	value, ok := raw.(T)
	if !ok {
		logger().Warn(context.Background(), "未知类型的缓存值: %T", raw)
		return zero, false
	}
	return value, true
}

// EncodeShellCacheValue 将缓存值转换为可写入 L1/L2 的字符串。
// 字符串值保持原样，其他类型统一序列化为 JSON。
func EncodeShellCacheValue(raw any) string {
	if raw == nil {
		return ""
	}
	if value, ok := raw.(string); ok {
		return value
	}
	bs, err := json.Marshal(raw)
	if err != nil {
		logger().Warn(context.Background(), "缓存序列化失败: %s", err.Error())
		return ""
	}
	return string(bs)
}
