package imex

import (
	"bufio"
	"compress/gzip"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"strconv"

	"github.com/illidaris/aphrodite/pkg/dependency"
	"github.com/xuri/excelize/v2"
)

// Format 表示导出文件的格式。
type Format string

const (
	// FormatCSV 表示逗号分隔值（CSV）格式。
	FormatCSV Format = "csv"
	// FormatExcel 表示 Excel 工作簿（XLSX）格式。
	FormatExcel Format = "excel"
)

// RowWriter 是 dependency.IDbRowWriter 的别名，用于统一数据库导出层与文件导出层的写入协议。
// 调用方应先调用 WriteHeader，再逐行调用 WriteRow，最后必须调用 Close。
type RowWriter = dependency.IDbRowWriter

const (
	defaultExcelMaxPerSheet = 1000000
	outputBufferSize        = 256 * 1024
	csvFlushRowInterval     = 50000
)

var (
	errNilOutputWriter      = errors.New("imex: nil output writer")
	errRowWriterClosed      = errors.New("imex: row writer already closed")
	errHeaderRequired       = errors.New("imex: header must be written before rows")
	errHeaderAlreadyWritten = errors.New("imex: header already written")
	errColumnCountMismatch  = errors.New("imex: column count mismatch")
	errInvalidExcelMaxRows  = errors.New("imex: invalid excel max rows per sheet")
)

// RowWriterOption 定义 RowWriter 的函数式配置项。
type RowWriterOption func(*rowWriterOptions)

type rowWriterOptions struct {
	gzip             bool
	csvWithBOM       bool
	nullPlaceholder  string
	excelMaxPerSheet int
	excelPassword    string
	excelTmpDir      string
}

// WithGzip 启用或关闭输出流的 gzip 压缩，对 CSV 和 Excel 格式均生效。
func WithGzip(enable bool) RowWriterOption {
	return func(o *rowWriterOptions) { o.gzip = enable }
}

// WithCSVBOM 设置是否在 CSV 内容开头写入 UTF-8 BOM，仅 FormatCSV 生效。
func WithCSVBOM(enable bool) RowWriterOption {
	return func(o *rowWriterOptions) { o.csvWithBOM = enable }
}

// WithNullPlaceholder 设置 nil 值的占位字符串。CSV 会将其作为字段内容输出，
// Excel 会将其写入原本为 nil 的单元格；留空时保持空字段或空单元格。
func WithNullPlaceholder(s string) RowWriterOption {
	return func(o *rowWriterOptions) { o.nullPlaceholder = s }
}

// WithExcelMaxPerSheet 设置单个 Excel 工作表的最大行数（包含表头）。
// 默认值为 1000000，有效范围为 2 到 1048576，仅 FormatExcel 生效。
func WithExcelMaxPerSheet(max int) RowWriterOption {
	return func(o *rowWriterOptions) { o.excelMaxPerSheet = max }
}

// WithExcelPassword 设置 Excel 打开密码（仅 FormatExcel 生效，留空则不加密）。
func WithExcelPassword(password string) RowWriterOption {
	return func(o *rowWriterOptions) { o.excelPassword = password }
}

// WithExcelTmpDir 设置 Excel 流式写入临时目录（仅 FormatExcel 生效，需 excelize >= v2.10.0）。
func WithExcelTmpDir(dir string) RowWriterOption {
	return func(o *rowWriterOptions) { o.excelTmpDir = dir }
}

// NewRowWriter 根据导出格式创建流式行写入器。
// 调用方必须在写入完成后调用 Close，以刷新缓冲区并释放底层资源。
func NewRowWriter(w io.Writer, format Format, opts ...RowWriterOption) (RowWriter, error) {
	if w == nil {
		return nil, errNilOutputWriter
	}

	cfg := rowWriterOptions{excelMaxPerSheet: defaultExcelMaxPerSheet}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	switch format {
	case FormatCSV:
		return newCSVRowWriter(w, cfg)
	case FormatExcel:
		return newExcelRowWriter(w, cfg)
	default:
		return nil, fmt.Errorf("unsupported export format: %s", format)
	}
}

// outputEncoder 统一封装缓冲和可选的 gzip 压缩，供所有格式复用。
type outputEncoder struct {
	buf    *bufio.Writer
	gz     *gzip.Writer
	target io.Writer
}

func newOutputEncoder(w io.Writer, enableGzip bool) (*outputEncoder, error) {
	buf := bufio.NewWriterSize(w, outputBufferSize)
	var target io.Writer = buf
	var gz *gzip.Writer
	if enableGzip {
		var err error
		gz, err = gzip.NewWriterLevel(buf, gzip.BestSpeed)
		if err != nil {
			return nil, fmt.Errorf("create gzip writer: %w", err)
		}
		target = gz
	}
	return &outputEncoder{buf: buf, gz: gz, target: target}, nil
}

// close 先结束压缩流，再将缓冲刷新到目标 io.Writer，确保压缩尾部和缓冲数据均被写出。
func (e *outputEncoder) close() error {
	var firstErr error
	if e.gz != nil {
		if err := e.gz.Close(); err != nil {
			firstErr = err
		}
	}
	if err := e.buf.Flush(); err != nil && firstErr == nil {
		firstErr = err
	}
	return firstErr
}

// csvRowWriter 实现 CSV 流式写入，可按固定间隔刷新缓冲区。
type csvRowWriter struct {
	encoder       *outputEncoder
	csvWriter     *csv.Writer
	recordBuf     []string
	rowCount      int64
	columnCount   int
	nullString    string
	headerWritten bool
	closed        bool
}

func newCSVRowWriter(w io.Writer, cfg rowWriterOptions) (RowWriter, error) {
	encoder, err := newOutputEncoder(w, cfg.gzip)
	if err != nil {
		return nil, err
	}

	if cfg.csvWithBOM {
		if _, err := encoder.target.Write([]byte{0xEF, 0xBB, 0xBF}); err != nil {
			_ = encoder.close()
			return nil, fmt.Errorf("write csv BOM: %w", err)
		}
	}

	return &csvRowWriter{
		encoder:    encoder,
		csvWriter:  csv.NewWriter(encoder.target),
		nullString: cfg.nullPlaceholder,
	}, nil
}

func (c *csvRowWriter) WriteHeader(columns []string) error {
	if c.closed {
		return errRowWriterClosed
	}
	if c.headerWritten {
		return errHeaderAlreadyWritten
	}

	c.columnCount = len(columns)
	c.recordBuf = make([]string, c.columnCount)
	if err := c.csvWriter.Write(columns); err != nil {
		return fmt.Errorf("write csv header: %w", err)
	}
	c.headerWritten = true
	return nil
}

func (c *csvRowWriter) WriteRow(values []any) error {
	if c.closed {
		return errRowWriterClosed
	}
	if !c.headerWritten {
		return errHeaderRequired
	}
	if len(values) != c.columnCount {
		return fmt.Errorf("%w: got %d values, want %d", errColumnCountMismatch, len(values), c.columnCount)
	}

	for i, v := range values {
		c.recordBuf[i] = formatToString(v, c.nullString)
	}
	if err := c.csvWriter.Write(c.recordBuf); err != nil {
		return fmt.Errorf("write csv row: %w", err)
	}

	c.rowCount++
	if c.rowCount%csvFlushRowInterval == 0 {
		c.csvWriter.Flush()
		if err := c.csvWriter.Error(); err != nil {
			return fmt.Errorf("flush csv rows: %w", err)
		}
	}
	return nil
}

func (c *csvRowWriter) Close() error {
	if c.closed {
		return nil
	}
	c.closed = true

	c.csvWriter.Flush()
	firstErr := c.csvWriter.Error()
	if err := c.encoder.close(); err != nil && firstErr == nil {
		firstErr = err
	}
	if firstErr != nil {
		return fmt.Errorf("close csv writer: %w", firstErr)
	}
	return nil
}

// excelRowWriter 基于 Excelize StreamWriter 实现大结果集导出，并按行数上限自动拆分工作表。
type excelRowWriter struct {
	encoder       *outputEncoder
	file          *excelize.File
	sw            *excelize.StreamWriter
	excelOptions  excelize.Options
	columns       []string
	headerStyleID int
	sheetIndex    int
	currentRow    int
	maxPerSheet   int
	nullString    string
	headerWritten bool
	closed        bool
}

func newExcelRowWriter(w io.Writer, cfg rowWriterOptions) (RowWriter, error) {
	if cfg.excelMaxPerSheet < 2 || cfg.excelMaxPerSheet > excelize.TotalRows {
		return nil, fmt.Errorf("%w: got %d, want between 2 and %d", errInvalidExcelMaxRows, cfg.excelMaxPerSheet, excelize.TotalRows)
	}

	excelOptions := excelize.Options{
		Password: cfg.excelPassword,
		TmpDir:   cfg.excelTmpDir,
	}
	f := excelize.NewFile(excelOptions)

	styleID, err := f.NewStyle(&excelize.Style{
		Font: &excelize.Font{Bold: true},
		Fill: excelize.Fill{Type: "pattern", Color: []string{"#EFEFEF"}, Pattern: 1},
	})
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("create excel header style: %w", err)
	}

	encoder, err := newOutputEncoder(w, cfg.gzip)
	if err != nil {
		_ = f.Close()
		return nil, err
	}

	return &excelRowWriter{
		encoder:       encoder,
		file:          f,
		excelOptions:  excelOptions,
		headerStyleID: styleID,
		maxPerSheet:   cfg.excelMaxPerSheet,
		nullString:    cfg.nullPlaceholder,
	}, nil
}

// initNextSheet 创建下一个工作表并写入表头。已存在的 StreamWriter 会先 Flush，
// 以保证每个工作表的数据按非递减行号写入。
func (e *excelRowWriter) initNextSheet() error {
	if e.sw != nil {
		if err := e.sw.Flush(); err != nil {
			return fmt.Errorf("flush current excel sheet: %w", err)
		}
	}

	e.sheetIndex++
	sheetName := fmt.Sprintf("Sheet%d", e.sheetIndex)
	if e.sheetIndex > 1 {
		if _, err := e.file.NewSheet(sheetName); err != nil {
			return fmt.Errorf("create excel sheet %s: %w", sheetName, err)
		}
	}

	sw, err := e.file.NewStreamWriter(sheetName)
	if err != nil {
		return fmt.Errorf("create excel stream writer for %s: %w", sheetName, err)
	}
	e.sw = sw

	headerCells := make([]any, len(e.columns))
	for i, col := range e.columns {
		headerCells[i] = excelize.Cell{StyleID: e.headerStyleID, Value: col}
	}
	cell, err := excelize.CoordinatesToCellName(1, 1)
	if err != nil {
		return fmt.Errorf("build excel header cell name: %w", err)
	}
	if err := e.sw.SetRow(cell, headerCells); err != nil {
		return fmt.Errorf("write excel header: %w", err)
	}
	e.currentRow = 2
	return nil
}

func (e *excelRowWriter) WriteHeader(columns []string) error {
	if e.closed {
		return errRowWriterClosed
	}
	if e.headerWritten {
		return errHeaderAlreadyWritten
	}

	// 复制列名，避免调用方在写入期间修改切片导致表头与列数校验失配。
	e.columns = append([]string(nil), columns...)
	if err := e.initNextSheet(); err != nil {
		return err
	}
	e.headerWritten = true
	return nil
}

func (e *excelRowWriter) WriteRow(values []any) error {
	if e.closed {
		return errRowWriterClosed
	}
	if !e.headerWritten {
		return errHeaderRequired
	}
	if len(values) != len(e.columns) {
		return fmt.Errorf("%w: got %d values, want %d", errColumnCountMismatch, len(values), len(e.columns))
	}

	if e.currentRow > e.maxPerSheet {
		if err := e.initNextSheet(); err != nil {
			return err
		}
	}

	// 仅在有 nil 且配置了占位符时复制切片，避免修改调用方传入的数据。
	writeValues := values
	copied := false
	if e.nullString != "" {
		for i, value := range values {
			if value != nil {
				continue
			}
			if !copied {
				writeValues = append([]any(nil), values...)
				copied = true
			}
			writeValues[i] = e.nullString
		}
	}

	cell, err := excelize.CoordinatesToCellName(1, e.currentRow)
	if err != nil {
		return fmt.Errorf("build excel row cell name: %w", err)
	}
	if err := e.sw.SetRow(cell, writeValues); err != nil {
		return fmt.Errorf("write excel row %d: %w", e.currentRow-1, err)
	}
	e.currentRow++
	return nil
}

func (e *excelRowWriter) Close() error {
	if e.closed {
		return nil
	}
	e.closed = true

	var firstErr error
	if e.sw != nil {
		if err := e.sw.Flush(); err != nil {
			firstErr = fmt.Errorf("flush excel stream: %w", err)
		}
	}
	if firstErr == nil {
		if _, err := e.file.WriteTo(e.encoder.target, e.excelOptions); err != nil {
			firstErr = fmt.Errorf("write excel workbook: %w", err)
		}
	}
	if err := e.encoder.close(); err != nil && firstErr == nil {
		firstErr = fmt.Errorf("close excel output: %w", err)
	}
	if err := e.file.Close(); err != nil && firstErr == nil {
		firstErr = fmt.Errorf("close excel file: %w", err)
	}
	return firstErr
}

// formatToString 将常见 Go 标量转换为适合 CSV 的字符串表示。
func formatToString(v any, nullStr string) string {
	if v == nil {
		return nullStr
	}
	switch val := v.(type) {
	case string:
		return val
	case []byte:
		return string(val)
	case int:
		return strconv.Itoa(val)
	case int8:
		return strconv.FormatInt(int64(val), 10)
	case int16:
		return strconv.FormatInt(int64(val), 10)
	case int32:
		return strconv.FormatInt(int64(val), 10)
	case int64:
		return strconv.FormatInt(val, 10)
	case uint:
		return strconv.FormatUint(uint64(val), 10)
	case uint8:
		return strconv.FormatUint(uint64(val), 10)
	case uint16:
		return strconv.FormatUint(uint64(val), 10)
	case uint32:
		return strconv.FormatUint(uint64(val), 10)
	case uint64:
		return strconv.FormatUint(val, 10)
	case float32:
		return strconv.FormatFloat(float64(val), 'f', -1, 32)
	case float64:
		return strconv.FormatFloat(val, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(val)
	default:
		return fmt.Sprint(val)
	}
}
