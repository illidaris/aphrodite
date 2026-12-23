package dependency

// IDbRowWriter 定义统一的流式行写入接口。
//
// 调用顺序为 WriteHeader -> WriteRow（零次或多次）-> Close。Close 用于刷新缓冲并释放
// 底层资源，重复调用应为无副作用的空操作。
type IDbRowWriter interface {
	// WriteHeader 写入表头，columns 的顺序与后续 WriteRow 的 values 顺序一致。
	WriteHeader(columns []string) error
	// WriteRow 写入一行数据，values 应包含与表头相同数量的列。
	WriteRow(values []any) error
	// Close 刷新缓冲并释放写入器资源；多次调用应保持幂等。
	Close() error
}
