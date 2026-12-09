package cache

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/illidaris/aphrodite/pkg/exception"
)

// proxyTestRequest 是 ShellProxy 测试使用的缓存请求。
type proxyTestRequest struct {
	key  string
	dur  time.Duration
	skip bool
}

func (r proxyTestRequest) GetCacheKey() string             { return r.key }
func (r proxyTestRequest) GetCacheDuration() time.Duration { return r.dur }
func (r proxyTestRequest) GetSkip() bool                   { return r.skip }

// proxyTestBaseCache 模拟 L1 基础缓存。
type proxyTestBaseCache struct {
	values   map[string]any
	ttls     map[string]time.Duration
	setCalls int
	delCalls []string
}

func (c *proxyTestBaseCache) Get(key string) any {
	return c.values[key]
}

func (c *proxyTestBaseCache) Set(key string, val any, timeout time.Duration) error {
	c.setCalls++
	c.values[key] = val
	c.ttls[key] = timeout
	return nil
}

func (c *proxyTestBaseCache) Delete(key string) error {
	c.delCalls = append(c.delCalls, key)
	delete(c.values, key)
	return nil
}

// proxyTestL2Cache 模拟 L2 分布式缓存。
type proxyTestL2Cache struct {
	*proxyTestBaseCache
	setNX      bool
	setNXErr   error
	setNXCalls int
	lockTTL    time.Duration
	valueTTL   time.Duration
}

func (c *proxyTestL2Cache) TTL(key string) time.Duration {
	if strings.HasSuffix(key, KEY_LOCK_SUFFIX) && c.lockTTL > 0 {
		return c.lockTTL
	}
	if !strings.HasSuffix(key, KEY_LOCK_SUFFIX) && c.valueTTL > 0 {
		return c.valueTTL
	}
	return c.ttls[key]
}

func (c *proxyTestL2Cache) SetNX(key string, val any, timeout time.Duration) (bool, error) {
	c.setNXCalls++
	if c.setNXErr != nil {
		return false, c.setNXErr
	}
	if !c.setNX {
		return false, nil
	}
	c.values[key] = val
	c.ttls[key] = timeout
	return true, nil
}

func (c *proxyTestL2Cache) IsExist(key string) bool {
	_, ok := c.values[key]
	return ok
}

func newProxyTestBaseCache(values map[string]any) *proxyTestBaseCache {
	if values == nil {
		values = make(map[string]any)
	}
	return &proxyTestBaseCache{
		values: values,
		ttls:   make(map[string]time.Duration),
	}
}

func newProxyTestL2Cache(setNX bool, values map[string]any) *proxyTestL2Cache {
	return &proxyTestL2Cache{
		proxyTestBaseCache: newProxyTestBaseCache(values),
		setNX:              setNX,
	}
}

// TestShellProxyL1HitSkipsL2 验证 L1 命中时不会访问 L2 或回源。
func TestShellProxyL1HitSkipsL2(t *testing.T) {
	const key = "proxy-l1-hit"
	request := proxyTestRequest{key: key, dur: time.Minute}
	l1 := newProxyTestBaseCache(map[string]any{key: `"from-l1"`})
	l2 := newProxyTestL2Cache(true, nil)
	called := false

	got, ex := ShellProxy(request, func(context.Context, proxyTestRequest) (string, exception.Exception) {
		called = true
		return "fresh", nil
	}, WithContext(context.Background()), WithCache(l2), WithLocalCache(l1))

	if ex != nil {
		t.Fatalf("unexpected exception: %v", ex)
	}
	if got != "from-l1" {
		t.Fatalf("got %q, want %q", got, "from-l1")
	}
	if called {
		t.Fatal("exec should not be called on an L1 hit")
	}
	if l2.setNXCalls != 0 {
		t.Fatalf("L2 SetNX called %d times, want 0", l2.setNXCalls)
	}
}

// TestShellProxyL2HitBackfillsL1 验证 L2 命中后会回填 L1，并受 keyLocked TTL 限制。
func TestShellProxyL2HitBackfillsL1(t *testing.T) {
	const key = "proxy-l2-hit"
	request := proxyTestRequest{key: key, dur: time.Minute}
	l1 := newProxyTestBaseCache(nil)
	l2 := newProxyTestL2Cache(false, map[string]any{key: `"from-l2"`})
	l2.lockTTL = 3 * time.Second
	l2.valueTTL = 5 * time.Minute
	called := false

	got, ex := ShellProxy(request, func(context.Context, proxyTestRequest) (string, exception.Exception) {
		called = true
		return "fresh", nil
	}, WithCache(l2), WithLocalCache(l1))

	if ex != nil {
		t.Fatalf("unexpected exception: %v", ex)
	}
	if got != "from-l2" {
		t.Fatalf("got %q, want %q", got, "from-l2")
	}
	if called {
		t.Fatal("exec should not be called on an L2 hit")
	}
	if l1.values[key] != `"from-l2"` {
		t.Fatalf("L1 value = %v, want %q", l1.values[key], `"from-l2"`)
	}
	if l1.ttls[key] != 3*time.Second {
		t.Fatalf("L1 TTL = %s, want %s", l1.ttls[key], 3*time.Second)
	}
}

// TestShellProxyMissWritesL1AndL2 验证回源结果会写入 L1 和 L2。
func TestShellProxyMissWritesL1AndL2(t *testing.T) {
	const key = "proxy-miss"
	request := proxyTestRequest{key: key, dur: time.Minute}
	l1 := newProxyTestBaseCache(nil)
	l2 := newProxyTestL2Cache(true, nil)
	l2.lockTTL = 3 * time.Second

	got, ex := ShellProxy(request, func(context.Context, proxyTestRequest) (string, exception.Exception) {
		return "fresh", nil
	}, WithCache(l2), WithLocalCache(l1))

	if ex != nil {
		t.Fatalf("unexpected exception: %v", ex)
	}
	if got != "fresh" {
		t.Fatalf("got %q, want %q", got, "fresh")
	}
	if l1.values[key] != `"fresh"` {
		t.Fatalf("L1 value = %v, want %q", l1.values[key], `"fresh"`)
	}
	if l1.ttls[key] != 3*time.Second {
		t.Fatalf("L1 TTL = %s, want %s", l1.ttls[key], 3*time.Second)
	}
	if l2.values[key] != `"fresh"` {
		t.Fatalf("L2 value = %v, want %q", l2.values[key], `"fresh"`)
	}
	if l2.ttls[key] != 5*time.Minute {
		t.Fatalf("L2 TTL = %s, want %s", l2.ttls[key], 5*time.Minute)
	}
}

// TestShellProxyExecErrorCachesNull 验证回源失败时缓存 null，并保留 L2 锁。
func TestShellProxyExecErrorCachesNull(t *testing.T) {
	const key = "proxy-error"
	request := proxyTestRequest{key: key, dur: time.Minute}
	l1 := newProxyTestBaseCache(nil)
	l2 := newProxyTestL2Cache(true, nil)
	wantErr := errors.New("exec failed")
	onFailCalled := false

	_, ex := ShellProxy(request, func(context.Context, proxyTestRequest) (string, exception.Exception) {
		return "", exception.ERR_BUSI.Wrap(wantErr)
	}, WithCache(l2), WithLocalCache(l1), WithOnFail(func(context.Context, any, string, error) {
		onFailCalled = true
	}))

	if ex == nil {
		t.Fatal("expected exception")
	}
	if !onFailCalled {
		t.Fatal("onFail callback should be called")
	}
	if len(l2.delCalls) != 0 {
		t.Fatalf("L2 delete calls = %v, want none", l2.delCalls)
	}
	if l1.values[key] != "null" {
		t.Fatalf("L1 value = %v, want null", l1.values[key])
	}
	if l2.values[key] != "null" {
		t.Fatalf("L2 value = %v, want null", l2.values[key])
	}
	if l1.ttls[key] != time.Minute {
		t.Fatalf("L1 TTL = %s, want %s", l1.ttls[key], time.Minute)
	}
	if l2.ttls[key] != 5*time.Minute {
		t.Fatalf("L2 TTL = %s, want %s", l2.ttls[key], 5*time.Minute)
	}
}

// TestShellProxySupportsL1WithoutL2 验证 L2 不存在时仍可使用 L1。
func TestShellProxySupportsL1WithoutL2(t *testing.T) {
	const key = "proxy-l1-only"
	request := proxyTestRequest{key: key, dur: time.Minute}
	l1 := newProxyTestBaseCache(nil)
	calls := 0

	load := func(context.Context, proxyTestRequest) (string, exception.Exception) {
		calls++
		return "fresh", nil
	}
	got, ex := ShellProxy(request, load, WithLocalCache(l1))
	if ex != nil {
		t.Fatalf("unexpected exception: %v", ex)
	}
	if got != "fresh" {
		t.Fatalf("got %q, want %q", got, "fresh")
	}
	if l1.ttls[key] != time.Minute {
		t.Fatalf("L1 TTL = %s, want %s", l1.ttls[key], time.Minute)
	}

	got, ex = ShellProxy(request, load, WithLocalCache(l1))
	if ex != nil {
		t.Fatalf("unexpected exception on L1 hit: %v", ex)
	}
	if got != "fresh" {
		t.Fatalf("got %q, want %q", got, "fresh")
	}
	if calls != 1 {
		t.Fatalf("exec called %d times, want 1", calls)
	}
}

// TestShellProxyCachesNullWhenNoL2Data 验证未获得锁且 L2 无数据时返回并缓存 null。
func TestShellProxyCachesNullWhenNoL2Data(t *testing.T) {
	const key = "proxy-null"
	request := proxyTestRequest{key: key, dur: time.Minute}
	l1 := newProxyTestBaseCache(nil)
	l2 := newProxyTestL2Cache(false, nil)
	called := false

	got, ex := ShellProxy(request, func(context.Context, proxyTestRequest) (string, exception.Exception) {
		called = true
		return "fresh", nil
	}, WithCache(l2), WithLocalCache(l1))

	if ex != nil {
		t.Fatalf("unexpected exception: %v", ex)
	}
	if got != "" {
		t.Fatalf("got %q, want empty string", got)
	}
	if called {
		t.Fatal("exec should not be called when the L2 lock is unavailable")
	}
	if l1.values[key] != "null" {
		t.Fatalf("L1 value = %v, want null", l1.values[key])
	}
}

// TestShellProxyMaximumL1TTL 验证 L1 TTL 最长不超过 3 分钟。
func TestShellProxyMaximumL1TTL(t *testing.T) {
	const key = "proxy-max-ttl"
	request := proxyTestRequest{key: key, dur: 10 * time.Minute}
	l1 := newProxyTestBaseCache(nil)
	l2 := newProxyTestL2Cache(true, nil)
	l2.lockTTL = 5 * time.Minute

	_, ex := ShellProxy(request, func(context.Context, proxyTestRequest) (string, exception.Exception) {
		return "fresh", nil
	}, WithCache(l2), WithLocalCache(l1))

	if ex != nil {
		t.Fatalf("unexpected exception: %v", ex)
	}
	if l1.ttls[key] != 3*time.Minute {
		t.Fatalf("L1 TTL = %s, want %s", l1.ttls[key], 3*time.Minute)
	}
}

// TestShellProxyMinimumL1TTL 验证 L1 TTL 最小为 1 秒。
func TestShellProxyMinimumL1TTL(t *testing.T) {
	const key = "proxy-min-ttl"
	request := proxyTestRequest{key: key, dur: time.Minute}
	l1 := newProxyTestBaseCache(nil)
	l2 := newProxyTestL2Cache(true, nil)
	l2.lockTTL = 200 * time.Millisecond

	_, ex := ShellProxy(request, func(context.Context, proxyTestRequest) (string, exception.Exception) {
		return "fresh", nil
	}, WithCache(l2), WithLocalCache(l1))

	if ex != nil {
		t.Fatalf("unexpected exception: %v", ex)
	}
	if l1.ttls[key] != time.Second {
		t.Fatalf("L1 TTL = %s, want %s", l1.ttls[key], time.Second)
	}
}

// TestDecodeShellCacheValue 验证缓存值解码的命中与失败语义。
func TestDecodeShellCacheValue(t *testing.T) {
	if _, ok := DecodeShellCacheValue[string](nil); ok {
		t.Fatal("nil cache value should be a miss")
	}
	if _, ok := DecodeShellCacheValue[string](""); ok {
		t.Fatal("empty cache value should be a miss")
	}
	if _, ok := DecodeShellCacheValue[string]("not-json"); ok {
		t.Fatal("invalid JSON should be a miss")
	}
	if _, ok := DecodeShellCacheValue[string](123); ok {
		t.Fatal("mismatched type should be a miss")
	}
	nullValue, nullOK := DecodeShellCacheValue[string]("null")
	if !nullOK || nullValue != "" {
		t.Fatalf("null decode result = %q, %v; want empty, true", nullValue, nullOK)
	}
	got, ok := DecodeShellCacheValue[string](`"value"`)
	if !ok || got != "value" {
		t.Fatalf("decode result = %q, %v; want value, true", got, ok)
	}
}

// TestShellProxyMarshalErrorCachesNull 验证序列化失败时保留锁并使用 null 作为缓存值。
func TestShellProxyMarshalErrorCachesNull(t *testing.T) {
	const key = "proxy-marshal-error"
	request := proxyTestRequest{key: key, dur: time.Minute}
	l1 := newProxyTestBaseCache(nil)
	l2 := newProxyTestL2Cache(true, nil)

	_, ex := ShellProxy(request, func(context.Context, proxyTestRequest) (func(), exception.Exception) {
		return func() {}, nil
	}, WithCache(l2), WithLocalCache(l1))

	if ex != nil {
		t.Fatalf("unexpected exception: %v", ex)
	}
	if l1.values[key] != "null" {
		t.Fatalf("L1 value = %v, want null", l1.values[key])
	}
	if l2.values[key] != "null" {
		t.Fatalf("L2 value = %v, want null", l2.values[key])
	}
	if len(l2.delCalls) != 0 {
		t.Fatalf("L2 delete calls = %v, want none", l2.delCalls)
	}
}

// TestShellProxyNilExec 验证未提供执行函数时返回参数错误。
func TestShellProxyNilExec(t *testing.T) {
	request := proxyTestRequest{key: "proxy-nil-exec", dur: time.Minute}
	var exec func(context.Context, proxyTestRequest) (string, exception.Exception)
	_, ex := ShellProxy(request, exec)
	if ex == nil {
		t.Fatal("expected exception")
	}
	if ex.Code() != int32(exception.ERR_COMMON_BADPARAM) {
		t.Fatalf("exception code = %d, want %d", ex.Code(), exception.ERR_COMMON_BADPARAM)
	}
}
