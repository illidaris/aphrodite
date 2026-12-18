package structure

import (
	"encoding/json"
	"sort"
	"testing"

	"github.com/stretchr/testify/assert"
)

// 编译期断言 KVList 实现了 sort.Interface 接口。
var _ sort.Interface = KVList[string, int]{}

// TestKV 测试 KV 的 JSON 序列化与反序列化。
func TestKV(t *testing.T) {
	// JSON 序列化应使用 key、value、index 字段。
	t.Run("JSON marshal", func(t *testing.T) {
		// Index 为零值时应省略 index 字段。
		t.Run("omits zero index", func(t *testing.T) {
			kv := KV[string, int]{Key: "a", Value: 1}

			data, err := json.Marshal(kv)
			assert.NoError(t, err)
			assert.JSONEq(t, `{"key":"a","value":1}`, string(data))
		})

		// Index 非零时应包含 index 字段。
		t.Run("includes non-zero index", func(t *testing.T) {
			kv := KV[string, int]{Key: "a", Value: 1, Index: 2}

			data, err := json.Marshal(kv)
			assert.NoError(t, err)
			assert.JSONEq(t, `{"key":"a","value":1,"index":2}`, string(data))
		})
	})

	// JSON 反序列化应正确还原 KV 的各个字段。
	t.Run("JSON unmarshal", func(t *testing.T) {
		// JSON 中包含 index 时应还原 Index 字段。
		t.Run("with index", func(t *testing.T) {
			var kv KV[string, int]

			err := json.Unmarshal([]byte(`{"key":"a","value":1,"index":3}`), &kv)
			assert.NoError(t, err)
			assert.Equal(t, KV[string, int]{Key: "a", Value: 1, Index: 3}, kv)
		})

		// JSON 中缺少 index 时 Index 应默认为零值。
		t.Run("without index defaults to zero", func(t *testing.T) {
			var kv KV[string, int]

			err := json.Unmarshal([]byte(`{"key":"a","value":1}`), &kv)
			assert.NoError(t, err)
			assert.Equal(t, KV[string, int]{Key: "a", Value: 1}, kv)
		})
	})
}

// TestKVList 测试 KVList 的长度、交换、比较、排序以及 JSON 编解码。
func TestKVList(t *testing.T) {
	// Len 应返回列表中的元素个数。
	t.Run("Len", func(t *testing.T) {
		assert.Zero(t, KVList[string, int]{}.Len())
		assert.Equal(t, 3, KVList[string, int]{
			{Key: "a", Value: 1},
			{Key: "b", Value: 2},
			{Key: "c", Value: 3},
		}.Len())
	})

	// Swap 应交换指定下标处的元素。
	t.Run("Swap", func(t *testing.T) {
		list := KVList[string, int]{
			{Key: "a", Value: 1, Index: 1},
			{Key: "b", Value: 2, Index: 2},
		}

		list.Swap(0, 1)

		assert.Equal(t, KVList[string, int]{
			{Key: "b", Value: 2, Index: 2},
			{Key: "a", Value: 1, Index: 1},
		}, list)
	})

	// Less 应按 Index 大小比较元素。
	t.Run("Less compares by index", func(t *testing.T) {
		list := KVList[string, int]{
			{Key: "a", Value: 1, Index: 2},
			{Key: "b", Value: 2, Index: 1},
			{Key: "c", Value: 3, Index: 2},
		}

		assert.False(t, list.Less(0, 1))
		assert.True(t, list.Less(1, 0))
		assert.False(t, list.Less(0, 2))
		assert.False(t, list.Less(2, 0))
	})

	// sort.Sort 应按 Index 升序重排列表。
	t.Run("sort.Sort orders by index", func(t *testing.T) {
		list := KVList[string, int]{
			{Key: "c", Value: 3, Index: 30},
			{Key: "a", Value: 1, Index: 10},
			{Key: "b", Value: 2, Index: 20},
		}

		sort.Sort(list)

		assert.Equal(t, KVList[string, int]{
			{Key: "a", Value: 1, Index: 10},
			{Key: "b", Value: 2, Index: 20},
			{Key: "c", Value: 3, Index: 30},
		}, list)
	})

	// 对空列表排序不应触发 panic。
	t.Run("sort.Sort empty list", func(t *testing.T) {
		list := KVList[string, int]{}

		assert.NotPanics(t, func() { sort.Sort(list) })
		assert.Empty(t, list)
	})

	// KVList 经 JSON 序列化再反序列化后应与原数据一致。
	t.Run("JSON round trip", func(t *testing.T) {
		list := KVList[string, int]{
			{Key: "a", Value: 1},
			{Key: "b", Value: 2, Index: 5},
		}

		data, err := json.Marshal(list)
		assert.NoError(t, err)
		assert.JSONEq(t, `[{"key":"a","value":1},{"key":"b","value":2,"index":5}]`, string(data))

		var got KVList[string, int]
		err = json.Unmarshal(data, &got)
		assert.NoError(t, err)
		assert.Equal(t, list, got)
	})
}

// TestKVs 测试 KVs 集合的 Set、Get、ToSlice 和 Len 方法。
func TestKVs(t *testing.T) {
	// Set 应在 key 不存在时新增，在 key 已存在时忽略本次写入。
	t.Run("Set", func(t *testing.T) {
		// 新增不存在的 key 后，集合长度、查询结果和切片均应更新。
		t.Run("adds new key", func(t *testing.T) {
			kvs := NewKVs[string, int]()
			kvs.Set("a", 1)

			assert.Equal(t, 1, kvs.Len())
			assert.Equal(t, 1, kvs.Get("a"))
			assert.Len(t, kvs.ToSlice(), 1)
		})

		// 重复设置相同的 key 时，应保留首次写入的值。
		t.Run("ignores duplicate keys", func(t *testing.T) {
			kvs := NewKVs[int, string]()
			kvs.Set(1, "first")
			kvs.Set(1, "second")

			assert.Equal(t, 1, kvs.Len())
			assert.Equal(t, "first", kvs.Get(1))
		})
	})

	// Get 应返回 key 对应的值，key 不存在时应触发 panic。
	t.Run("Get", func(t *testing.T) {
		kvs := NewKVs[rune, float64]()
		kvs.Set('x', 3.14)

		// 查询已存在的 key 应返回对应的值。
		t.Run("existing key", func(t *testing.T) {
			assert.Equal(t, 3.14, kvs.Get('x'))
		})

		// 查询不存在的 key 应触发 panic。
		t.Run("non-existent key panics", func(t *testing.T) {
			defer func() {
				if r := recover(); r == nil {
					t.Error("Expected panic for missing key")
				}
			}()
			kvs.Get('y') // This should panic
		})
	})

	// ToSlice 应按插入顺序返回键值对。
	t.Run("ToSlice", func(t *testing.T) {
		// 多次插入后，切片顺序应与插入顺序一致。
		t.Run("returns insertion order", func(t *testing.T) {
			kvs := NewKVs[string, interface{}]()
			values := []*KV[string, interface{}]{
				{Key: "a", Value: 1},
				{Key: "b", Value: "two"},
				{Key: "c", Value: struct{}{}},
			}

			for _, v := range values {
				kvs.Set(v.Key, v.Value)
			}

			assert.Equal(t, values, kvs.ToSlice())
		})

		// 空集合应返回空切片。
		t.Run("empty collection", func(t *testing.T) {
			kvs := NewKVs[bool, bool]()
			assert.Empty(t, kvs.ToSlice())
		})
	})

	// Len 应返回集合中键值对的数量。
	t.Run("Len", func(t *testing.T) {
		// 新建的空集合长度应为零。
		t.Run("empty", func(t *testing.T) {
			kvs := NewKVs[complex128, uint]()
			assert.Zero(t, kvs.Len())
		})

		// 批量插入后长度应等于插入数量。
		t.Run("after multiple inserts", func(t *testing.T) {
			kvs := NewKVs[int, int]()
			for i := 0; i < 100; i++ {
				kvs.Set(i, i*2)
			}
			assert.Equal(t, 100, kvs.Len())
		})
	})
}
