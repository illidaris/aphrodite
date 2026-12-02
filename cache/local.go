package cache

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/dgraph-io/ristretto/v2"
	"github.com/illidaris/aphrodite/pkg/dependency"
)

// 编译期确认 LocalCache 实现了基础缓存接口。
var _ dependency.IBaseCache = (*LocalCache)(nil)

// LocalCache 是基于 ristretto 的进程内 L1 缓存实现。
type LocalCache struct {
	Core *ristretto.Cache[string, string]
}

// Get 查询本地缓存。未命中或缓存未初始化时返回 nil。
func (c *LocalCache) Get(key string) any {
	if c == nil || c.Core == nil {
		return nil
	}
	value, ok := c.Core.Get(key)
	if !ok {
		return nil
	}
	return value
}

// Set 写入本地缓存并设置过期时间。
// timeout 为相对过期时间，小于等于 0 时由 ristretto 按不过期处理。
func (c *LocalCache) Set(key string, val any, timeout time.Duration) error {
	if c == nil || c.Core == nil {
		return ErrCacheNil
	}

	value, ok := val.(string)
	if !ok {
		bs, err := json.Marshal(val)
		if err != nil {
			return err
		}
		value = string(bs)
	}

	// Shell 中的 maxCost 按字节配置，因此这里使用键和值的字节数作为成本。
	cost := int64(len(key) + len(value))
	if cost < 1 {
		cost = 1
	}
	if !c.Core.SetWithTTL(key, value, cost, timeout) {
		return fmt.Errorf("本地缓存写入失败, key: %s", key)
	}
	return nil
}

// Delete 删除本地缓存中的指定键。
func (c *LocalCache) Delete(key string) error {
	if c == nil || c.Core == nil {
		return nil
	}
	c.Core.Del(key)
	return nil
}
