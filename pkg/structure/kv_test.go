package structure

import (
	"encoding/json"
	"sort"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var _ sort.Interface = KVList[string, int]{}

func TestKVJSON(t *testing.T) {
	t.Run("marshal uses compact field names", func(t *testing.T) {
		tests := []struct {
			name     string
			kv       KV[string, int]
			wantJSON string
		}{
			{
				name:     "omits zero index",
				kv:       KV[string, int]{Key: "a", Value: 1},
				wantJSON: `{"k":"a","v":1}`,
			},
			{
				name:     "includes non-zero index",
				kv:       KV[string, int]{Key: "a", Value: 1, Index: 2},
				wantJSON: `{"k":"a","v":1,"i":2}`,
			},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				data, err := json.Marshal(tt.kv)
				require.NoError(t, err)
				assert.JSONEq(t, tt.wantJSON, string(data))
			})
		}
	})

	t.Run("unmarshal uses compact field names", func(t *testing.T) {
		tests := []struct {
			name  string
			input string
			want  KV[string, int]
		}{
			{
				name:  "with index",
				input: `{"k":"a","v":1,"i":3}`,
				want:  KV[string, int]{Key: "a", Value: 1, Index: 3},
			},
			{
				name:  "without index defaults to zero",
				input: `{"k":"a","v":1}`,
				want:  KV[string, int]{Key: "a", Value: 1},
			},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				var got KV[string, int]

				err := json.Unmarshal([]byte(tt.input), &got)
				require.NoError(t, err)
				assert.Equal(t, tt.want, got)
			})
		}
	})
}

func TestKVList(t *testing.T) {
	t.Run("Len", func(t *testing.T) {
		assert.Zero(t, KVList[string, int]{}.Len())
		assert.Equal(t, 3, KVList[string, int]{
			{Key: "a", Value: 1},
			{Key: "b", Value: 2},
			{Key: "c", Value: 3},
		}.Len())
	})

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

	t.Run("sort.Sort handles empty list", func(t *testing.T) {
		list := KVList[string, int]{}

		assert.NotPanics(t, func() { sort.Sort(list) })
		assert.Empty(t, list)
	})

	t.Run("JSON round trip uses compact field names", func(t *testing.T) {
		list := KVList[string, int]{
			{Key: "a", Value: 1},
			{Key: "b", Value: 2, Index: 5},
		}

		data, err := json.Marshal(list)
		require.NoError(t, err)
		assert.JSONEq(t, `[{"k":"a","v":1},{"k":"b","v":2,"i":5}]`, string(data))

		var got KVList[string, int]
		err = json.Unmarshal(data, &got)
		require.NoError(t, err)
		assert.Equal(t, list, got)
	})
}

func TestKVs(t *testing.T) {
	t.Run("Set adds new keys and ignores duplicate keys", func(t *testing.T) {
		kvs := NewKVs[string, int]()

		kvs.Set("a", 1)
		kvs.Set("b", 2)
		kvs.Set("a", 99)

		assert.Equal(t, 2, kvs.Len())
		assert.Equal(t, 1, kvs.Get("a"))
		assert.Equal(t, 2, kvs.Get("b"))
		assert.Equal(t, []*KV[string, int]{
			{Key: "a", Value: 1},
			{Key: "b", Value: 2},
		}, kvs.ToSlice())
	})

	t.Run("Get panics for missing key", func(t *testing.T) {
		kvs := NewKVs[rune, float64]()
		kvs.Set('x', 3.14)

		assert.Equal(t, 3.14, kvs.Get('x'))
		assert.Panics(t, func() { _ = kvs.Get('y') })
	})

	t.Run("ToSlice returns insertion order", func(t *testing.T) {
		kvs := NewKVs[string, any]()
		want := []*KV[string, any]{
			{Key: "a", Value: 1},
			{Key: "b", Value: "two"},
			{Key: "c", Value: struct{}{}},
		}

		for _, item := range want {
			kvs.Set(item.Key, item.Value)
		}

		assert.Equal(t, want, kvs.ToSlice())
		assert.Empty(t, NewKVs[bool, bool]().ToSlice())
	})

	t.Run("Len", func(t *testing.T) {
		kvs := NewKVs[complex128, uint]()
		assert.Zero(t, kvs.Len())

		for i := 0; i < 100; i++ {
			kvs.Set(complex(float64(i), 0), uint(i))
		}
		assert.Equal(t, 100, kvs.Len())
	})
}
