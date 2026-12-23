package imex

import (
	"bytes"
	"compress/gzip"
	"encoding/csv"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"
)

type failingWriter struct {
	err error
}

func (w failingWriter) Write([]byte) (int, error) {
	return 0, w.err
}

func readCSV(t *testing.T, r io.Reader) [][]string {
	t.Helper()
	rows, err := csv.NewReader(r).ReadAll()
	if err != nil {
		t.Fatalf("read CSV: %v", err)
	}
	return rows
}

func readGzip(t *testing.T, data []byte) []byte {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("create gzip reader: %v", err)
	}
	defer func() {
		if err := zr.Close(); err != nil {
			t.Errorf("close gzip reader: %v", err)
		}
	}()

	got, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("read gzip payload: %v", err)
	}
	return got
}

func TestNewRowWriterValidation(t *testing.T) {
	var buf bytes.Buffer
	tests := []struct {
		name     string
		writer   io.Writer
		format   Format
		opts     []RowWriterOption
		wantErr  error
		wantText string
	}{
		{
			name:    "nil writer",
			writer:  nil,
			format:  FormatCSV,
			wantErr: errNilOutputWriter,
		},
		{
			name:     "unsupported format",
			writer:   &buf,
			format:   Format("json"),
			wantText: "unsupported export format",
		},
		{
			name:    "excel max rows too small",
			writer:  &buf,
			format:  FormatExcel,
			opts:    []RowWriterOption{WithExcelMaxPerSheet(1)},
			wantErr: errInvalidExcelMaxRows,
		},
		{
			name:    "excel max rows too large",
			writer:  &buf,
			format:  FormatExcel,
			opts:    []RowWriterOption{WithExcelMaxPerSheet(excelize.TotalRows + 1)},
			wantErr: errInvalidExcelMaxRows,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rw, err := NewRowWriter(tt.writer, tt.format, tt.opts...)
			if err == nil {
				if rw != nil {
					_ = rw.Close()
				}
				t.Fatal("NewRowWriter() error = nil, want non-nil")
			}
			if tt.wantErr != nil && !errors.Is(err, tt.wantErr) {
				t.Fatalf("NewRowWriter() error = %v, want errors.Is(%v)", err, tt.wantErr)
			}
			if tt.wantText != "" && !strings.Contains(err.Error(), tt.wantText) {
				t.Fatalf("NewRowWriter() error = %q, want contains %q", err, tt.wantText)
			}
		})
	}
}

func TestCSVRowWriterLifecycle(t *testing.T) {
	var buf bytes.Buffer
	rw, err := NewRowWriter(&buf, FormatCSV, WithNullPlaceholder("NULL"))
	if err != nil {
		t.Fatalf("NewRowWriter() error = %v", err)
	}

	if err := rw.WriteRow([]any{1}); !errors.Is(err, errHeaderRequired) {
		t.Fatalf("WriteRow() before header error = %v, want %v", err, errHeaderRequired)
	}

	header := []string{"id", "name", "score", "note", "raw", "active"}
	if err := rw.WriteHeader(header); err != nil {
		t.Fatalf("WriteHeader() error = %v", err)
	}
	if err := rw.WriteHeader(header); !errors.Is(err, errHeaderAlreadyWritten) {
		t.Fatalf("second WriteHeader() error = %v, want %v", err, errHeaderAlreadyWritten)
	}
	if err := rw.WriteRow([]any{1, 2}); !errors.Is(err, errColumnCountMismatch) {
		t.Fatalf("short WriteRow() error = %v, want %v", err, errColumnCountMismatch)
	}
	if err := rw.WriteRow([]any{1, 2, 3, 4, 5, 6, 7}); !errors.Is(err, errColumnCountMismatch) {
		t.Fatalf("long WriteRow() error = %v, want %v", err, errColumnCountMismatch)
	}

	rows := [][]any{
		{int64(1), "张三,上海", float64(98.5), nil, []byte("bytes"), true},
		{int32(2), `say "hi"`, float64(0), "ok", int16(-3), false},
	}
	for _, row := range rows {
		if err := rw.WriteRow(row); err != nil {
			t.Fatalf("WriteRow(%v) error = %v", row, err)
		}
	}

	if err := rw.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if err := rw.Close(); err != nil {
		t.Fatalf("second Close() error = %v", err)
	}
	if err := rw.WriteRow([]any{3, "x", 1, 2, 3, 4}); !errors.Is(err, errRowWriterClosed) {
		t.Fatalf("WriteRow() after Close error = %v, want %v", err, errRowWriterClosed)
	}
	if err := rw.WriteHeader(header); !errors.Is(err, errRowWriterClosed) {
		t.Fatalf("WriteHeader() after Close error = %v, want %v", err, errRowWriterClosed)
	}

	got := readCSV(t, bytes.NewReader(buf.Bytes()))
	want := [][]string{
		{"id", "name", "score", "note", "raw", "active"},
		{"1", "张三,上海", "98.5", "NULL", "bytes", "true"},
		{"2", `say "hi"`, "0", "ok", "-3", "false"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("CSV rows = %#v, want %#v", got, want)
	}
}

func TestCSVRowWriterBOMAndGzip(t *testing.T) {
	var compressed bytes.Buffer
	rw, err := NewRowWriter(
		&compressed,
		FormatCSV,
		WithCSVBOM(true),
		WithGzip(true),
		WithNullPlaceholder("N/A"),
	)
	if err != nil {
		t.Fatalf("NewRowWriter() error = %v", err)
	}
	if err := rw.WriteHeader([]string{"name", "remark"}); err != nil {
		t.Fatalf("WriteHeader() error = %v", err)
	}
	if err := rw.WriteRow([]any{nil, "中文"}); err != nil {
		t.Fatalf("WriteRow() error = %v", err)
	}
	if err := rw.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	raw := readGzip(t, compressed.Bytes())
	bom := []byte{0xEF, 0xBB, 0xBF}
	if !bytes.HasPrefix(raw, bom) {
		t.Fatalf("decompressed CSV prefix = % X, want UTF-8 BOM", raw[:min(len(raw), len(bom))])
	}
	got := readCSV(t, bytes.NewReader(raw[len(bom):]))
	want := [][]string{{"name", "remark"}, {"N/A", "中文"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("CSV rows = %#v, want %#v", got, want)
	}
}

func TestCSVRowWriterCloseError(t *testing.T) {
	writeErr := errors.New("write failed")
	rw, err := NewRowWriter(failingWriter{err: writeErr}, FormatCSV)
	if err != nil {
		t.Fatalf("NewRowWriter() error = %v", err)
	}
	if err := rw.WriteHeader([]string{"id"}); err != nil {
		t.Fatalf("WriteHeader() error = %v", err)
	}
	if err := rw.WriteRow([]any{1}); err != nil {
		t.Fatalf("WriteRow() error = %v", err)
	}
	if err := rw.Close(); !errors.Is(err, writeErr) {
		t.Fatalf("Close() error = %v, want errors.Is(%v)", err, writeErr)
	}
}

func TestExcelRowWriterLifecycle(t *testing.T) {
	var buf bytes.Buffer
	tmpDir := t.TempDir()
	rw, err := NewRowWriter(
		&buf,
		FormatExcel,
		WithExcelMaxPerSheet(4),
		WithNullPlaceholder("NULL"),
		WithExcelTmpDir(tmpDir),
	)
	if err != nil {
		t.Fatalf("NewRowWriter() error = %v", err)
	}

	if err := rw.WriteRow([]any{1}); !errors.Is(err, errHeaderRequired) {
		t.Fatalf("WriteRow() before header error = %v, want %v", err, errHeaderRequired)
	}

	header := []string{"id", "name", "score", "note"}
	if err := rw.WriteHeader(header); err != nil {
		t.Fatalf("WriteHeader() error = %v", err)
	}
	header[0] = "mutated"
	if err := rw.WriteHeader([]string{"other"}); !errors.Is(err, errHeaderAlreadyWritten) {
		t.Fatalf("second WriteHeader() error = %v, want %v", err, errHeaderAlreadyWritten)
	}
	if err := rw.WriteRow([]any{1, 2}); !errors.Is(err, errColumnCountMismatch) {
		t.Fatalf("WriteRow() with wrong width error = %v, want %v", err, errColumnCountMismatch)
	}

	excelWriter, ok := rw.(*excelRowWriter)
	if !ok {
		t.Fatalf("NewRowWriter() returned %T, want *excelRowWriter", rw)
	}
	if excelWriter.excelOptions.TmpDir != tmpDir {
		t.Fatalf("excel TmpDir = %q, want %q", excelWriter.excelOptions.TmpDir, tmpDir)
	}

	row4 := []any{int64(4), "dave", float64(40), nil}
	rows := [][]any{
		{int64(1), "alice", float64(10.5), nil},
		{int64(2), "bob", float64(20), nil},
		{int64(3), "carol", float64(30), "ok"},
		row4,
	}
	for _, row := range rows {
		if err := rw.WriteRow(row); err != nil {
			t.Fatalf("WriteRow(%v) error = %v", row, err)
		}
	}
	if row4[3] != nil {
		t.Fatalf("WriteRow() mutated caller value: %#v", row4)
	}

	if err := rw.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if err := rw.Close(); err != nil {
		t.Fatalf("second Close() error = %v", err)
	}
	if err := rw.WriteRow([]any{5, "eve", 50, nil}); !errors.Is(err, errRowWriterClosed) {
		t.Fatalf("WriteRow() after Close error = %v, want %v", err, errRowWriterClosed)
	}

	f, err := excelize.OpenReader(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatalf("OpenReader() error = %v", err)
	}
	defer func() { _ = f.Close() }()

	sheets := f.GetSheetList()
	if !reflect.DeepEqual(sheets, []string{"Sheet1", "Sheet2"}) {
		t.Fatalf("sheet list = %#v, want [Sheet1 Sheet2]", sheets)
	}

	sheet1Rows, err := f.GetRows("Sheet1")
	if err != nil {
		t.Fatalf("GetRows(Sheet1) error = %v", err)
	}
	wantSheet1 := [][]string{
		{"id", "name", "score", "note"},
		{"1", "alice", "10.5", "NULL"},
		{"2", "bob", "20", "NULL"},
		{"3", "carol", "30", "ok"},
	}
	if !reflect.DeepEqual(sheet1Rows, wantSheet1) {
		t.Fatalf("Sheet1 rows = %#v, want %#v", sheet1Rows, wantSheet1)
	}

	sheet2Rows, err := f.GetRows("Sheet2")
	if err != nil {
		t.Fatalf("GetRows(Sheet2) error = %v", err)
	}
	wantSheet2 := [][]string{
		{"id", "name", "score", "note"},
		{"4", "dave", "40", "NULL"},
	}
	if !reflect.DeepEqual(sheet2Rows, wantSheet2) {
		t.Fatalf("Sheet2 rows = %#v, want %#v", sheet2Rows, wantSheet2)
	}

	headerStyle, err := f.GetCellStyle("Sheet1", "A1")
	if err != nil {
		t.Fatalf("GetCellStyle(Sheet1!A1) error = %v", err)
	}
	if headerStyle == 0 {
		t.Fatal("header style id = 0, want styled header")
	}
	dataStyle, err := f.GetCellStyle("Sheet1", "A2")
	if err != nil {
		t.Fatalf("GetCellStyle(Sheet1!A2) error = %v", err)
	}
	if dataStyle != 0 {
		t.Fatalf("data style id = %d, want 0", dataStyle)
	}
}

func TestExcelRowWriterGzipAndPassword(t *testing.T) {
	var compressed bytes.Buffer
	rw, err := NewRowWriter(
		&compressed,
		FormatExcel,
		WithGzip(true),
		WithExcelPassword("secret"),
	)
	if err != nil {
		t.Fatalf("NewRowWriter() error = %v", err)
	}
	if err := rw.WriteHeader([]string{"id", "name"}); err != nil {
		t.Fatalf("WriteHeader() error = %v", err)
	}
	if err := rw.WriteRow([]any{int64(7), "encrypted"}); err != nil {
		t.Fatalf("WriteRow() error = %v", err)
	}
	if err := rw.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	workbook := readGzip(t, compressed.Bytes())
	if _, err := excelize.OpenReader(bytes.NewReader(workbook)); err == nil {
		t.Fatal("OpenReader() without password error = nil, want non-nil")
	}
	f, err := excelize.OpenReader(bytes.NewReader(workbook), excelize.Options{Password: "secret"})
	if err != nil {
		t.Fatalf("OpenReader() with password error = %v", err)
	}
	defer func() { _ = f.Close() }()

	rows, err := f.GetRows("Sheet1")
	if err != nil {
		t.Fatalf("GetRows(Sheet1) error = %v", err)
	}
	want := [][]string{{"id", "name"}, {"7", "encrypted"}}
	if !reflect.DeepEqual(rows, want) {
		t.Fatalf("Sheet1 rows = %#v, want %#v", rows, want)
	}
}

func TestExcelRowWriterCloseError(t *testing.T) {
	writeErr := errors.New("write failed")
	rw, err := NewRowWriter(failingWriter{err: writeErr}, FormatExcel)
	if err != nil {
		t.Fatalf("NewRowWriter() error = %v", err)
	}
	if err := rw.WriteHeader([]string{"id"}); err != nil {
		t.Fatalf("WriteHeader() error = %v", err)
	}
	if err := rw.WriteRow([]any{1}); err != nil {
		t.Fatalf("WriteRow() error = %v", err)
	}
	if err := rw.Close(); !errors.Is(err, writeErr) {
		t.Fatalf("Close() error = %v, want errors.Is(%v)", err, writeErr)
	}
}

func TestFormatToString(t *testing.T) {
	tests := []struct {
		name    string
		value   any
		nullStr string
		want    string
	}{
		{name: "nil with placeholder", value: nil, nullStr: "NULL", want: "NULL"},
		{name: "nil without placeholder", value: nil, want: ""},
		{name: "string", value: "abc", want: "abc"},
		{name: "bytes", value: []byte("raw"), want: "raw"},
		{name: "int", value: int(-1), want: "-1"},
		{name: "int32", value: int32(32), want: "32"},
		{name: "int64", value: int64(64), want: "64"},
		{name: "uint64", value: uint64(184), want: "184"},
		{name: "float32", value: float32(1.25), want: "1.25"},
		{name: "float64", value: float64(100), want: "100"},
		{name: "bool", value: true, want: "true"},
		{name: "fallback", value: struct{ Name string }{Name: "x"}, want: "{x}"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := formatToString(tt.value, tt.nullStr); got != tt.want {
				t.Fatalf("formatToString(%#v, %q) = %q, want %q", tt.value, tt.nullStr, got, tt.want)
			}
		})
	}
}
