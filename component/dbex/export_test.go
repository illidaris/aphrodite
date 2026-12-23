package dbex

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/illidaris/aphrodite/pkg/imex"
)

type spyRowWriter struct {
	headers    [][]string
	rows       [][]any
	closeCalls int

	headerErr error
	rowErr    error
	failAfter int
	closeErr  error
	onRow     func()
}

func (w *spyRowWriter) WriteHeader(columns []string) error {
	w.headers = append(w.headers, append([]string(nil), columns...))
	return w.headerErr
}

func (w *spyRowWriter) WriteRow(values []any) error {
	if w.rowErr != nil && len(w.rows) == w.failAfter {
		return w.rowErr
	}
	w.rows = append(w.rows, append([]any(nil), values...))
	if w.onRow != nil {
		w.onRow()
	}
	return nil
}

func (w *spyRowWriter) Close() error {
	w.closeCalls++
	return w.closeErr
}

func newExportMockRows() *sqlmock.Rows {
	columns := []*sqlmock.Column{
		sqlmock.NewColumn("id").OfType("INT", int64(0)),
		sqlmock.NewColumn("small_big").OfType("BIGINT", int64(0)),
		sqlmock.NewColumn("large_big").OfType("BIGINT", int64(0)),
		sqlmock.NewColumn("amount").OfType("DECIMAL", []byte("0")),
		sqlmock.NewColumn("name").OfType("VARCHAR", ""),
		sqlmock.NewColumn("note").OfType("VARCHAR", ""),
		sqlmock.NewColumn("unsigned_id").OfType("UNSIGNED INT", int64(0)),
		sqlmock.NewColumn("created_date").OfType("DATE", []byte("2026-12-23")),
	}
	return sqlmock.NewRowsWithColumnDefinition(columns...).
		AddRow(
			int64(1),
			int64(123456789012345),
			int64(1234567890123456),
			[]byte("12.50"),
			"alice",
			nil,
			int64(4294967295),
			[]byte("2026-12-23"),
		).
		AddRow(
			int64(2),
			int64(-123456789012345),
			[]byte("1234567890123456"),
			[]byte("0.25"),
			"bob",
			[]byte("note"),
			int64(7),
			[]byte("x"),
		)
}

func TestExportSQLRowsToWriterSuccess(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New() error = %v", err)
	}
	defer func() { _ = db.Close() }()

	mock.ExpectQuery("SELECT .* FROM demo").
		WithArgs(int64(7)).
		WillReturnRows(newExportMockRows())

	writer := &spyRowWriter{}
	gotRows, err := ExportSQLRowsToWriter(
		context.Background(),
		db,
		writer,
		"SELECT id, small_big, large_big, amount, name, note, unsigned_id, created_date FROM demo WHERE id = ?",
		int64(7),
	)
	if err != nil {
		t.Fatalf("ExportSQLRowsToWriter() error = %v", err)
	}
	if gotRows != 2 {
		t.Fatalf("ExportSQLRowsToWriter() rows = %d, want 2", gotRows)
	}

	wantHeader := []string{"id", "small_big", "large_big", "amount", "name", "note", "unsigned_id", "created_date"}
	if !reflect.DeepEqual(writer.headers, [][]string{wantHeader}) {
		t.Fatalf("headers = %#v, want %#v", writer.headers, [][]string{wantHeader})
	}
	wantRows := [][]any{
		{int64(1), int64(123456789012345), "1234567890123456", float64(12.5), "alice", nil, int64(4294967295), "2026-12-23"},
		{int64(2), int64(-123456789012345), "1234567890123456", float64(0.25), "bob", "note", int64(7), "x"},
	}
	if !reflect.DeepEqual(writer.rows, wantRows) {
		t.Fatalf("rows = %#v, want %#v", writer.rows, wantRows)
	}
	if writer.closeCalls != 1 {
		t.Fatalf("Close() calls = %d, want 1", writer.closeCalls)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL expectations not met: %v", err)
	}
}

func TestExportSQLRowsToWriterErrors(t *testing.T) {
	t.Run("nil database", func(t *testing.T) {
		writer := &spyRowWriter{}
		gotRows, err := ExportSQLRowsToWriter(context.Background(), nil, writer, "SELECT 1")
		if err == nil || gotRows != 0 {
			t.Fatalf("ExportSQLRowsToWriter() = (%d, %v), want (0, error)", gotRows, err)
		}
		if writer.closeCalls != 0 {
			t.Fatalf("Close() calls = %d, want 0", writer.closeCalls)
		}
	})

	t.Run("nil row writer", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		if err != nil {
			t.Fatalf("sqlmock.New() error = %v", err)
		}
		defer func() { _ = db.Close() }()

		gotRows, err := ExportSQLRowsToWriter(context.Background(), db, nil, "SELECT 1")
		if err == nil || gotRows != 0 {
			t.Fatalf("ExportSQLRowsToWriter() = (%d, %v), want (0, error)", gotRows, err)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatalf("SQL expectations not met: %v", err)
		}
	})

	t.Run("query error closes writer", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		if err != nil {
			t.Fatalf("sqlmock.New() error = %v", err)
		}
		defer func() { _ = db.Close() }()

		queryErr := errors.New("query failed")
		mock.ExpectQuery("SELECT .* FROM broken").WillReturnError(queryErr)
		writer := &spyRowWriter{}
		gotRows, err := ExportSQLRowsToWriter(context.Background(), db, writer, "SELECT * FROM broken")
		if !errors.Is(err, queryErr) || gotRows != 0 {
			t.Fatalf("ExportSQLRowsToWriter() = (%d, %v), want (0, %v)", gotRows, err, queryErr)
		}
		if writer.closeCalls != 1 {
			t.Fatalf("Close() calls = %d, want 1", writer.closeCalls)
		}
	})

	t.Run("header error closes writer", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		if err != nil {
			t.Fatalf("sqlmock.New() error = %v", err)
		}
		defer func() { _ = db.Close() }()

		mock.ExpectQuery("SELECT .* FROM demo").WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(int64(1)))
		headerErr := errors.New("header failed")
		writer := &spyRowWriter{headerErr: headerErr}
		gotRows, err := ExportSQLRowsToWriter(context.Background(), db, writer, "SELECT id FROM demo")
		if !errors.Is(err, headerErr) || gotRows != 0 {
			t.Fatalf("ExportSQLRowsToWriter() = (%d, %v), want (0, %v)", gotRows, err, headerErr)
		}
		if len(writer.headers) != 1 || len(writer.rows) != 0 {
			t.Fatalf("writer calls = headers:%d rows:%d, want headers:1 rows:0", len(writer.headers), len(writer.rows))
		}
		if writer.closeCalls != 1 {
			t.Fatalf("Close() calls = %d, want 1", writer.closeCalls)
		}
	})

	t.Run("row write error returns written count", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		if err != nil {
			t.Fatalf("sqlmock.New() error = %v", err)
		}
		defer func() { _ = db.Close() }()

		rows := sqlmock.NewRows([]string{"id"}).
			AddRow(int64(1)).
			AddRow(int64(2)).
			AddRow(int64(3))
		mock.ExpectQuery("SELECT .* FROM demo").WillReturnRows(rows)

		rowErr := errors.New("row failed")
		writer := &spyRowWriter{rowErr: rowErr, failAfter: 1}
		gotRows, err := ExportSQLRowsToWriter(context.Background(), db, writer, "SELECT id FROM demo")
		if !errors.Is(err, rowErr) || gotRows != 1 {
			t.Fatalf("ExportSQLRowsToWriter() = (%d, %v), want (1, %v)", gotRows, err, rowErr)
		}
		if len(writer.rows) != 1 {
			t.Fatalf("written rows = %d, want 1", len(writer.rows))
		}
		if writer.closeCalls != 1 {
			t.Fatalf("Close() calls = %d, want 1", writer.closeCalls)
		}
	})

	t.Run("rows iteration error closes writer", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		if err != nil {
			t.Fatalf("sqlmock.New() error = %v", err)
		}
		defer func() { _ = db.Close() }()

		iterationErr := errors.New("iteration failed")
		rows := sqlmock.NewRows([]string{"id"}).
			AddRow(int64(1)).
			AddRow(int64(2)).
			RowError(1, iterationErr)
		mock.ExpectQuery("SELECT .* FROM demo").WillReturnRows(rows)

		writer := &spyRowWriter{}
		gotRows, err := ExportSQLRowsToWriter(context.Background(), db, writer, "SELECT id FROM demo")
		if !errors.Is(err, iterationErr) || gotRows != 1 {
			t.Fatalf("ExportSQLRowsToWriter() = (%d, %v), want (1, %v)", gotRows, err, iterationErr)
		}
		if writer.closeCalls != 1 {
			t.Fatalf("Close() calls = %d, want 1", writer.closeCalls)
		}
	})

	t.Run("row and rows close errors are joined", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		if err != nil {
			t.Fatalf("sqlmock.New() error = %v", err)
		}
		defer func() { _ = db.Close() }()

		rowErr := errors.New("row failed")
		rowsCloseErr := errors.New("rows close failed")
		rows := sqlmock.NewRows([]string{"id"}).
			AddRow(int64(1)).
			CloseError(rowsCloseErr)
		mock.ExpectQuery("SELECT .* FROM demo").WillReturnRows(rows)

		writer := &spyRowWriter{rowErr: rowErr}
		gotRows, err := ExportSQLRowsToWriter(context.Background(), db, writer, "SELECT id FROM demo")
		if !errors.Is(err, rowErr) || !errors.Is(err, rowsCloseErr) || gotRows != 0 {
			t.Fatalf("ExportSQLRowsToWriter() = (%d, %v), want (0, joined row and rows close errors)", gotRows, err)
		}
		if writer.closeCalls != 1 {
			t.Fatalf("Close() calls = %d, want 1", writer.closeCalls)
		}
	})
	t.Run("context cancellation stops iteration", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		if err != nil {
			t.Fatalf("sqlmock.New() error = %v", err)
		}
		defer func() { _ = db.Close() }()

		rows := sqlmock.NewRows([]string{"id"}).
			AddRow(int64(1)).
			AddRow(int64(2))
		mock.ExpectQuery("SELECT .* FROM demo").WillReturnRows(rows)

		ctx, cancel := context.WithCancel(context.Background())
		writer := &spyRowWriter{onRow: cancel}
		gotRows, err := ExportSQLRowsToWriter(ctx, db, writer, "SELECT id FROM demo")
		if !errors.Is(err, context.Canceled) || gotRows != 1 {
			t.Fatalf("ExportSQLRowsToWriter() = (%d, %v), want (1, context.Canceled)", gotRows, err)
		}
		if writer.closeCalls != 1 {
			t.Fatalf("Close() calls = %d, want 1", writer.closeCalls)
		}
	})

	t.Run("close error is returned once", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		if err != nil {
			t.Fatalf("sqlmock.New() error = %v", err)
		}
		defer func() { _ = db.Close() }()

		mock.ExpectQuery("SELECT .* FROM demo").WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(int64(1)))
		closeErr := errors.New("close failed")
		writer := &spyRowWriter{closeErr: closeErr}
		gotRows, err := ExportSQLRowsToWriter(context.Background(), db, writer, "SELECT id FROM demo")
		if !errors.Is(err, closeErr) || gotRows != 1 {
			t.Fatalf("ExportSQLRowsToWriter() = (%d, %v), want (1, %v)", gotRows, err, closeErr)
		}
		if writer.closeCalls != 1 {
			t.Fatalf("Close() calls = %d, want 1", writer.closeCalls)
		}
	})
}

func TestConvertRawByDBType(t *testing.T) {
	tests := []struct {
		name   string
		value  string
		dbType string
		want   any
	}{
		{name: "integer", value: "42", dbType: "INTEGER", want: int64(42)},
		{name: "int", value: "43", dbType: "INT", want: int64(43)},
		{name: "tinyint lowercase", value: "1", dbType: " tinyint ", want: int64(1)},
		{name: "unsigned int", value: "4294967295", dbType: "UNSIGNED INT", want: int64(4294967295)},
		{name: "mediumint", value: "8388607", dbType: "MEDIUMINT", want: int64(8388607)},
		{name: "invalid int", value: "1.5", dbType: "INTEGER", want: "1.5"},
		{name: "bigint 15 digits", value: "123456789012345", dbType: "BIGINT", want: int64(123456789012345)},
		{name: "negative bigint 15 digits", value: "-123456789012345", dbType: "BIGINT", want: int64(-123456789012345)},
		{name: "bigint leading zeros", value: "0000000000000001", dbType: "BIGINT", want: int64(1)},
		{name: "bigint 16 digits", value: "1234567890123456", dbType: "BIGINT", want: "1234567890123456"},
		{name: "negative bigint 16 digits", value: "-1234567890123456", dbType: "BIGINT", want: "-1234567890123456"},
		{name: "unsigned bigint overflow", value: "9223372036854775808", dbType: "UNSIGNED BIGINT", want: "9223372036854775808"},
		{name: "bigint invalid", value: "not-a-number", dbType: "BIGINT", want: "not-a-number"},
		{name: "decimal", value: "12.50", dbType: "DECIMAL", want: float64(12.5)},
		{name: "double exponent", value: "1e3", dbType: "DOUBLE", want: float64(1000)},
		{name: "real invalid", value: "bad", dbType: "REAL", want: "bad"},
		{name: "float NaN stays string", value: "NaN", dbType: "FLOAT", want: "NaN"},
		{name: "double infinity stays string", value: "+Inf", dbType: "DOUBLE", want: "+Inf"},
		{name: "varchar remains string", value: "123", dbType: "VARCHAR", want: "123"},
		{name: "empty type remains string", value: "123", dbType: "", want: "123"},
		{name: "date remains string", value: "2026-12-23", dbType: "DATE", want: "2026-12-23"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := convertRawByDBType(tt.value, tt.dbType); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("convertRawByDBType(%q, %q) = %#v (%T), want %#v (%T)", tt.value, tt.dbType, got, got, tt.want, tt.want)
			}
		})
	}
}

func TestExportSQLRowsToWriterWithCSVWriter(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New() error = %v", err)
	}
	defer func() { _ = db.Close() }()

	columns := []*sqlmock.Column{
		sqlmock.NewColumn("id").OfType("INT", int64(0)),
		sqlmock.NewColumn("amount").OfType("DECIMAL", []byte("0")),
		sqlmock.NewColumn("name").OfType("VARCHAR", ""),
		sqlmock.NewColumn("note").OfType("VARCHAR", ""),
	}
	rows := sqlmock.NewRowsWithColumnDefinition(columns...).
		AddRow(int64(1), []byte("12.50"), "alice", nil)
	mock.ExpectQuery("SELECT .* FROM demo").WillReturnRows(rows)

	var buf bytes.Buffer
	rw, err := imex.NewRowWriter(&buf, imex.FormatCSV, imex.WithNullPlaceholder("NULL"))
	if err != nil {
		t.Fatalf("imex.NewRowWriter() error = %v", err)
	}

	gotRows, err := ExportSQLRowsToWriter(context.Background(), db, rw, "SELECT id, amount, name, note FROM demo")
	if err != nil {
		t.Fatalf("ExportSQLRowsToWriter() error = %v", err)
	}
	if gotRows != 1 {
		t.Fatalf("ExportSQLRowsToWriter() rows = %d, want 1", gotRows)
	}
	want := "id,amount,name,note\n1,12.5,alice,NULL\n"
	if got := buf.String(); got != want {
		t.Fatalf("CSV output = %q, want %q", got, want)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL expectations not met: %v", err)
	}
}
