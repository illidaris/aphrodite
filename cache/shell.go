package cache

import (
	"context"
	"encoding/json"
	"time"

	acContextex "github.com/illidaris/aphrodite/pkg/contextex"
	"github.com/illidaris/aphrodite/pkg/dependency"
	"github.com/illidaris/aphrodite/pkg/exception"
	"github.com/illidaris/core"
	"github.com/spf13/cast"
)

// ShellOptionFunc 用于配置 ShellOptions。
type ShellOptionFunc func(option *ShellOptions)

// NewShellOptions 初始化并返回 ShellOptions。
// @param cache 用于 L2 操作的分布式缓存。
// @param request 提供缓存键、过期时间和跳过标记的请求。
// @param opts 可选的 Shell 配置项。
// @return 完成配置的 ShellOptions。
func NewShellOptions(cache dependency.ICache, request dependency.ICacheShellKey, opts ...ShellOptionFunc) *ShellOptions {
	option := &ShellOptions{
		cache: cache,
		key:   request.GetCacheKey(),
		dur:   request.GetCacheDuration(),
		skip:  request.GetSkip(),
	}
	for _, opt := range opts {
		opt(option)
	}
	return option
}

// ShellOptions 定义 Shell 的配置项。
type ShellOptions struct {
	ctx        context.Context                           // 日志上下文。
	cache      dependency.ICache                         // L2 分布式缓存。
	localCache dependency.IBaseCache                     // 可选的 L1 本地缓存。
	key        string                                    // 缓存键。
	dur        time.Duration                             // 缓存过期时间。
	skip       bool                                      // 是否跳过缓存。
	newCtxFUnc func(context.Context) context.Context     // 日志上下文构造函数。
	onFail     func(context.Context, any, string, error) // 执行失败时的回调函数。
}

// OnFail 在执行函数失败时调用失败回调。
func (c *ShellOptions) OnFail(param any, err error) {
	if c.onFail != nil {
		c.onFail(c.Context(), param, c.key, err)
	}
}

// Context 返回 ShellProxy 执行时使用的上下文。
// 未设置上下文时使用 context.Background，避免把 nil 传给上下文构造函数。
func (c *ShellOptions) Context() context.Context {
	ctx := c.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	if c.newCtxFUnc != nil {
		return c.newCtxFUnc(ctx)
	}
	return ctx
}

// Skip 判断是否跳过缓存。未配置任何缓存时也会跳过。
func (c *ShellOptions) Skip() bool {
	return c.skip || (c.cache == nil && c.localCache == nil)
}

// GetLocalCache 从 L1 本地缓存读取数据，未配置或未命中时返回 nil。
func (c *ShellOptions) GetLocalCache(key string) any {
	if c.localCache == nil {
		return nil
	}
	return c.localCache.Get(key)
}

// SetLocalCache 将数据写入 L1 本地缓存，未配置 L1 或值为空时直接返回。
func (c *ShellOptions) SetLocalCache(key, value string, ttl time.Duration) error {
	if c.localCache == nil || value == "" {
		return nil
	}
	return c.localCache.Set(key, value, ttl)
}

// getL1CacheTTL 计算 L1 的过期时间。
// L1 TTL 同时受 dur、l2CacheLockTTL 和 MAX_L1_CACHE_TTL 限制。
// 最终取三者最小值，并保证最小过期时间为 1 秒、最长不超过 3 分钟。
func getL1CacheTTL(l2CacheLockTTL, dur time.Duration) time.Duration {
	dur = min(dur, MAX_L1_CACHE_TTL)
	if l2CacheLockTTL > 0 {
		dur = min(dur, l2CacheLockTTL)
	}
	return max(dur, time.Second)
}

// WithContext 设置 ShellProxy 执行时使用的上下文。
func WithContext(ctx context.Context) ShellOptionFunc {
	return func(option *ShellOptions) {
		option.ctx = ctx
	}
}

// WithOnFail 设置 ShellProxy 执行失败时的回调。
func WithOnFail(fn func(context.Context, any, string, error)) ShellOptionFunc {
	return func(option *ShellOptions) {
		option.onFail = fn
	}
}

// WithCache 设置 L2 分布式缓存实例。
// @return 设置缓存实例的 ShellOptionFunc。
func WithCache(cache dependency.ICache) ShellOptionFunc {
	return func(option *ShellOptions) {
		option.cache = cache
	}
}

// WithLocalCache 设置自定义 L1 本地缓存实例。
// 该实例应在进程内复用，不要在每次 Shell 调用时重复创建。
// @return 设置 L1 本地缓存实例的 ShellOptionFunc。
func WithLocalCache(cache dependency.IBaseCache) ShellOptionFunc {
	return func(option *ShellOptions) {
		option.localCache = cache
	}
}

// WithDefaultLocalCache 启用进程内共享的 ristretto 默认 L1 缓存。
// 如果本地缓存创建失败，ShellProxy 会自动退化为仅使用 L2。
// @return 启用默认 L1 本地缓存的 ShellOptionFunc。
func WithDefaultLocalCache() ShellOptionFunc {
	return func(option *ShellOptions) {
		option.localCache = NewLocalCacheFromRistretto()
	}
}

// WithKey 设置缓存键。
// @return 设置缓存键的 ShellOptionFunc。
func WithKey(key string) ShellOptionFunc {
	return func(option *ShellOptions) {
		option.key = key
	}
}

// WithDuration 设置缓存过期时间。
// @return 设置缓存过期时间的 ShellOptionFunc。
func WithDuration(dur time.Duration) ShellOptionFunc {
	return func(option *ShellOptions) {
		option.dur = dur
	}
}

// WithSkip 设置是否跳过缓存。
// @return 设置跳过标记的 ShellOptionFunc。
func WithSkip(skip bool) ShellOptionFunc {
	return func(option *ShellOptions) {
		option.skip = skip
	}
}

// WithNoCtxCancel 设置不受原请求取消影响的新上下文构造函数。
func WithNoCtxCancel(v func(context.Context) context.Context) ShellOptionFunc {
	return func(option *ShellOptions) {
		option.newCtxFUnc = v
		// 未传入构造函数时使用默认实现。
		if option.newCtxFUnc == nil {
			option.newCtxFUnc = func(src context.Context) context.Context {
				newCtx := context.Background()
				newCtx = context.WithValue(newCtx, core.SessionID, core.SessionID.Get(src))
				newCtx = context.WithValue(newCtx, core.TraceID, core.TraceID.Get(src))
				newCtx = acContextex.WithBizId(newCtx, acContextex.GetBizId(src))
				return newCtx
			}
		}
	}
}

// ShellClear 清理指定缓存键的 L1 数据以及 L2 中的锁标识。
// @param request 提供缓存键的请求。
// @param opts 可选的 Shell 配置项。
// @return 清理失败时返回业务异常。
func ShellClear(request dependency.ICacheShellKey, opts ...ShellOptionFunc) exception.Exception {
	option := NewShellOptions(nil, request, opts...)
	if option.localCache != nil {
		if err := option.localCache.Delete(option.key); err != nil {
			return exception.ERR_BUSI.Wrap(err)
		}
	}
	if option.cache == nil {
		return nil
	}
	keyLocked := option.key + KEY_LOCK_SUFFIX
	if err := option.cache.Delete(keyLocked); err != nil {
		return exception.ERR_BUSI.Wrap(err)
	}
	return nil
}

// ShellTTL 返回指定缓存键在 L2 中的锁剩余时间。
func ShellTTL(request dependency.ICacheShellKey, opts ...ShellOptionFunc) time.Duration {
	option := NewShellOptions(nil, request, opts...)
	if option.cache == nil {
		return time.Duration(0)
	}
	keyLocked := option.key + KEY_LOCK_SUFFIX
	dur := option.cache.TTL(keyLocked)
	return dur
}

// Shell is a generic function that executes caching logic.
// @param ctx The context for logging and cancellation purposes.
// @param request The cache key request interface to get the cache key.
// @param f A function executed when cache is missed or unavailable, generating the result.
// @param opts One or more ShellOptionFuncs to further configure the Shell options.
// @return Returns the result of function f and a possible exception.
func Shell[T any](rawCtx context.Context, request dependency.ICacheShellKey, f func() (T, exception.Exception), opts ...ShellOptionFunc) (T, exception.Exception) {
	option := NewShellOptions(nil, request, opts...)
	if option.cache == nil || option.skip {
		return f()
	}
	ctx := rawCtx
	if option.newCtxFUnc != nil {
		ctx = option.newCtxFUnc(rawCtx)
	}
	key := option.key
	dur := option.dur
	cache := option.cache
	keyLocked := key + KEY_LOCK_SUFFIX
	if b, err := cache.SetNX(keyLocked, key, dur); err != nil || !b {
		response := new(T)
		cacheValue := cache.Get(key)
		resStr := cast.ToString(cacheValue)
		if len(resStr) > 0 {
			if err := json.Unmarshal([]byte(resStr), response); err != nil {
				logger().Warn(ctx, err.Error())
			}
		}
		logger().Info(ctx, "%s fallback to cache, value is %s", key, resStr)
		return *response, nil
	}
	res, ex := f()
	if ex != nil {
		defer func() {
			_ = cache.Delete(keyLocked)
		}()
		return res, ex
	}
	bs, _ := json.Marshal(res)
	if err := cache.Set(key, string(bs), dur*5); err != nil {
		logger().Warn(context.TODO(), err.Error())
	}
	return res, ex
}

// ShellProxy 基于请求参数执行 L1/L2 分层缓存读取。
//
// 执行流程：
//  1. 先读取 L1。L1 命中时直接返回，不访问 L2 和回源函数。
//  2. L1 未命中时，通过 L2 的 SetNX 获取 keyLocked 锁。
//  3. 未获取到锁时，读取 L2 已有数据；L2 无数据则返回零值，并由 L1 缓存 null。
//  4. 获取到锁时执行 exec，成功结果序列化后写入 L1/L2。
//  5. exec 失败或 JSON 序列化失败时仍写入 null，避免缓存穿透；exec 失败时继续返回原异常。
//
// TTL 规则：
//   - L2 使用 dur*5，允许在 L1 失效后继续作为旧数据兜底。
//   - L1 使用 min(dur, keyLocked 剩余 TTL)，且范围为 1 秒到 3 分钟，避免 L1 比分布式锁存活更久。
//
// null 规则：
//   - payload 默认为 "null"，所以 L2 无数据、exec 失败和序列化失败都会缓存 null。
//   - DecodeShellCacheValue 会将 "null" 视为有效命中，并返回 Resp 的零值。
func ShellProxy[Req dependency.ICacheShellKey, Resp any](param Req, exec func(context.Context, Req) (Resp, exception.Exception), opts ...ShellOptionFunc) (Resp, exception.Exception) {
	if exec == nil {
		return *new(Resp), exception.ERR_COMMON_BADPARAM.New("ShellProxy 未提供执行函数")
	}
	option := NewShellOptions(nil, param, opts...)
	ctx := option.Context()
	if option.Skip() {
		return exec(ctx, param)
	}
	key := option.key
	keyLocked := key + KEY_LOCK_SUFFIX
	dur := option.dur
	l2CacheTTL := dur * 5
	payload := "null" // 默认缓存 null，用于空结果、异常和序列化失败的占位。
	cache := option.cache

	// L1 命中直接返回。L1 未命中时注册写回逻辑，L2 命中和回源结果都会回填 L1。
	if option.localCache != nil {
		if v, ok := DecodeShellCacheValue[Resp](option.GetLocalCache(key)); ok {
			return v, nil
		}
		defer func() {
			// 在函数退出时读取锁的剩余 TTL，确保回源耗时后 L1 仍不会超过 keyLocked 的 TTL。
			var l2CacheLockTTL time.Duration
			if cache != nil {
				l2CacheLockTTL = cache.TTL(keyLocked)
			}
			l1CacheTTL := getL1CacheTTL(l2CacheLockTTL, dur)
			if err := option.SetLocalCache(key, payload, l1CacheTTL); err != nil {
				logger().Warn(ctx, "%s 写入 L1 缓存失败: %v", key, err)
			}
		}()
	}

	// 通过 L2 的 SetNX 抢锁。锁只用于限制同一 key 的并发回源，不主动释放，等待 dur 后自然过期。
	if cache != nil {
		if b, err := cache.SetNX(keyLocked, key, dur); err != nil || !b {
			// 未抢到锁：当前请求不执行 exec，只读取 L2 已有数据并回填 L1。
			raw := cache.Get(key)
			if v, ok := DecodeShellCacheValue[Resp](raw); ok {
				payload = EncodeShellCacheValue(raw)
				return v, nil
			}
			// L2 也没有数据：返回零值，L1 写回 defer 会缓存 null。
			return *new(Resp), nil
		}
		// 抢到锁：只有当前请求执行回源，并在函数退出时写入 L2。
		defer func() {
			if err := cache.Set(key, payload, l2CacheTTL); err != nil {
				logger().Warn(ctx, "%s 写入 L2 缓存失败: %v", key, err)
			}
		}()
	}

	// 执行回源。失败时仍保留锁并缓存 null，调用方继续收到原始异常。
	res, ex := exec(ctx, param)
	if ex != nil {
		option.OnFail(param, ex)
		return res, ex
	}

	// 序列化失败时使用 null 作为缓存值，但保留 exec 的原始返回结果。
	if bs, err := json.Marshal(res); err != nil {
		logger().Warn(ctx, "%s 缓存序列化失败，写入 null: %v", key, err)
	} else {
		payload = string(bs)
	}
	return res, nil
}
