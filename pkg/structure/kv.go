package structure

// KV 表示一个键值对，Index 用于排序；序列化为 JSON 时 Index 为零值会被省略。
type KV[K comparable, V any] struct {
	Key   K   `json:"key"`
	Value V   `json:"value"`
	Index int `json:"index,omitempty"`
}

// KVList 是键值对列表，实现了 sort.Interface，可按 Index 升序排序。
type KVList[K comparable, V any] []KV[K, V]

// Len 返回列表中的元素个数。
func (a KVList[K, V]) Len() int { return len(a) }

// Swap 交换下标 i 和 j 处的元素。
func (a KVList[K, V]) Swap(i, j int) { a[i], a[j] = a[j], a[i] }

// Less 判断下标 i 处元素的 Index 是否小于下标 j 处元素的 Index。
func (a KVList[K, V]) Less(i, j int) bool { return a[i].Index < a[j].Index }

// NewKVs 创建一个空的 KVs 集合。
func NewKVs[K comparable, V any]() *KVs[K, V] {
	return &KVs[K, V]{
		s: make([]*KV[K, V], 0),
		m: make(map[K]*KV[K, V]),
	}
}

// KVs 按键值对插入顺序保存数据，同时支持按键快速查找。
type KVs[K comparable, V any] struct {
	s []*KV[K, V]
	m map[K]*KV[K, V]
}

// Set 添加键值对；若 key 已存在则忽略本次写入，不覆盖原有值。
func (n *KVs[K, V]) Set(k K, v V) {
	if _, ok := n.m[k]; !ok {
		pair := &KV[K, V]{Key: k, Value: v}
		n.s = append(n.s, pair)
		n.m[k] = pair
	}
}

// Get 返回 key 对应的值；key 不存在时会触发 panic。
func (n KVs[K, V]) Get(k K) V {
	return n.m[k].Value
}

// ToSlice 按插入顺序返回内部键值对切片。
func (n KVs[K, V]) ToSlice() []*KV[K, V] {
	return n.s
}

// Len 返回集合中的键值对数量。
func (n KVs[K, V]) Len() int {
	return len(n.s)
}
