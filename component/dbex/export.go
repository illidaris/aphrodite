package dbex

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/illidaris/aphrodite/pkg/dependency"
)

// ExportSQLRowsToWriter 执行 SQL 查询，并将结果集逐行流式写入 rw。
//
// 列值转换规则如下：
//   - SQL NULL 原样写为 nil；
//   - INTEGER/INT/SMALLINT/TINYINT/MEDIUMINT 等整数列转为 int64；
//   - BIGINT 位数不超过 15 位时转为 int64，超过 15 位时保留 string，避免 Excel 精度丢失；
//   - DOUBLE/REAL/FLOAT/DECIMAL 转为 float64；
//   - 其余类型以及转换失败的值保留 string。
//
// 返回值 totalRows 表示成功写入的数据行数，不包含表头。rw 的生命周期由本函数接管：
// 无论导出成功还是失败，函数都会尝试调用 rw.Close；调用方不应重复关闭。
func ExportSQLRowsToWriter(ctx context.Context, db *sql.DB, rw dependency.IDbRowWriter, sqlstr string, args ...any) (totalRows int64, retErr error) {
	if db == nil {
		return 0, errors.New("database is nil")
	}
	if rw == nil {
		return 0, errors.New("row writer is nil")
	}

	closed := false
	defer func() {
		if closed {
			return
		}
		if err := rw.Close(); err != nil {
			closeErr := fmt.Errorf("close exporter failed: %w", err)
			if retErr == nil {
				retErr = closeErr
			} else {
				retErr = errors.Join(retErr, closeErr)
			}
		}
	}()

	rows, err := db.QueryContext(ctx, sqlstr, args...)
	if err != nil {
		return 0, fmt.Errorf("query failed: %w", err)
	}
	defer func() {
		if err := rows.Close(); err != nil {
			closeErr := fmt.Errorf("close rows failed: %w", err)
			if retErr == nil {
				retErr = closeErr
			} else {
				retErr = errors.Join(retErr, closeErr)
			}
		}
	}()

	columns, err := rows.Columns()
	if err != nil {
		return 0, fmt.Errorf("get columns failed: %w", err)
	}
	colTypes, err := rows.ColumnTypes()
	if err != nil {
		return 0, fmt.Errorf("get column types failed: %w", err)
	}
	if len(colTypes) != len(columns) {
		return 0, fmt.Errorf("column type count %d does not match column count %d", len(colTypes), len(columns))
	}

	if err := rw.WriteHeader(columns); err != nil {
		return 0, fmt.Errorf("write header failed: %w", err)
	}

	colCount := len(columns)
	rawValues := make([]sql.RawBytes, colCount)
	scanArgs := make([]any, colCount)
	rowValues := make([]any, colCount)
	for i := range rawValues {
		scanArgs[i] = &rawValues[i]
	}

	for rows.Next() {
		select {
		case <-ctx.Done():
			return totalRows, ctx.Err()
		default:
		}

		if err := rows.Scan(scanArgs...); err != nil {
			return totalRows, fmt.Errorf("scan row %d failed: %w", totalRows, err)
		}

		for i, raw := range rawValues {
			if raw == nil {
				rowValues[i] = nil
				continue
			}
			rowValues[i] = convertRawByDBType(string(raw), colTypes[i].DatabaseTypeName())
		}

		if err := rw.WriteRow(rowValues); err != nil {
			return totalRows, fmt.Errorf("write row %d failed: %w", totalRows, err)
		}
		totalRows++
	}

	if err := rows.Err(); err != nil {
		return totalRows, fmt.Errorf("rows iteration error: %w", err)
	}

	closed = true
	if err := rw.Close(); err != nil {
		return totalRows, fmt.Errorf("close exporter failed: %w", err)
	}
	return totalRows, nil
}

// convertRawByDBType 根据数据库列类型将扫描到的原始文本转换为适合表格导出的 Go 类型。
// 对于超大 BIGINT 保留字符串是为了避免 Excel 的 15 位有效数字限制，而不是为了保留 Go 精度。
func convertRawByDBType(val string, dbType string) any {
	switch strings.ToUpper(strings.TrimSpace(dbType)) {
	case "TINYINT", "SMALLINT", "INT", "INTEGER", "MEDIUMINT",
		"UNSIGNED TINYINT", "UNSIGNED SMALLINT", "UNSIGNED INT":
		if n, err := strconv.ParseInt(val, 10, 64); err == nil {
			return n
		}
	case "BIGINT", "UNSIGNED BIGINT":
		if significantDecimalDigits(val) <= 15 {
			if n, err := strconv.ParseInt(val, 10, 64); err == nil {
				return n
			}
		}
	case "DOUBLE", "REAL", "FLOAT", "DECIMAL":
		if f, err := strconv.ParseFloat(val, 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
			return f
		}
	}
	return val
}

// significantDecimalDigits 返回十进制整数的有效数字位数（忽略正负号和前导零）。
func significantDecimalDigits(val string) int {
	s := strings.TrimSpace(val)
	if strings.HasPrefix(s, "+") || strings.HasPrefix(s, "-") {
		s = s[1:]
	}
	return len(strings.TrimLeft(s, "0"))
}
