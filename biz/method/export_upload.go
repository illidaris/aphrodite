package method

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
	"github.com/illidaris/aphrodite/pkg/exception"
)

// ExportUploadOption 定义导出、加密和上传流程的可选配置。
type ExportUploadOption func(*ExportUploadOptions)

// ExportUploadOptions 描述导出上传流程的配置。
type ExportUploadOptions struct {
	Busi        string                                                                // 业务名，同时用作本地临时目录前缀
	TmpRoot     string                                                                // 临时文件根目录，为空时使用系统临时目录
	Id          string                                                                // 导出文件唯一标识，为空时自动生成 UUID
	Encrypt     bool                                                                  // 是否对导出文件执行文件级加密
	Secret      string                                                                // 传给加密函数的密钥
	EncryptFunc func(src io.Reader, dst io.Writer, secret string) exception.Exception // 加密函数，Encrypt 为 true 时必须配置
}

const defaultExportUploadBusi = "def"

// WithExportUploadBusi 设置导出业务名。
func WithExportUploadBusi(v string) ExportUploadOption {
	return func(o *ExportUploadOptions) {
		o.Busi = v
	}
}

// WithExportUploadTmpRoot 设置临时文件根目录，目录不存在时会自动创建。
func WithExportUploadTmpRoot(v string) ExportUploadOption {
	return func(o *ExportUploadOptions) {
		o.TmpRoot = v
	}
}

// WithExportUploadId 设置导出文件唯一标识，标识中的路径部分会被清理。
func WithExportUploadId(v string) ExportUploadOption {
	return func(o *ExportUploadOptions) {
		o.Id = v
	}
}

// WithExportUploadEncrypt 启用文件级加密，并设置密钥及加密函数。
// 加密函数从 src 读取明文并将密文写入 dst。
func WithExportUploadEncrypt(secret string, f func(src io.Reader, dst io.Writer, secret string) exception.Exception) ExportUploadOption {
	return func(o *ExportUploadOptions) {
		o.Encrypt = true
		o.Secret = secret
		o.EncryptFunc = f
	}
}

// NewExportUploadOptions 合并所有可选项并填充默认值，nil 选项会被忽略。
func NewExportUploadOptions(opts ...ExportUploadOption) *ExportUploadOptions {
	o := &ExportUploadOptions{
		Busi: defaultExportUploadBusi,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(o)
		}
	}
	return o
}

// ExportResult 描述导出、加密及上传流程的执行结果。
type ExportResult struct {
	Affect   int64  // 导出函数返回的处理数量
	Id       string // 实际使用的导出文件唯一标识
	FilePath string // 上传成功后返回的文件地址或 URL
}

// ExportUpload 在独立临时目录中执行导出，按配置流式加密文件并上传。
// 临时目录会在函数返回前清理；只有导出和加密均成功后才会调用上传函数。
func ExportUpload(ctx context.Context,
	exportFunc func(context.Context, io.Writer, string) (int64, exception.Exception),
	uploadFunc func(context.Context, string, string) (string, exception.Exception),
	opts ...ExportUploadOption,
) (ExportResult, exception.Exception) {
	var result ExportResult
	if exportFunc == nil {
		return result, exception.ERR_COMMON_BADPARAM.New("导出函数不能为空")
	}
	if uploadFunc == nil {
		return result, exception.ERR_COMMON_BADPARAM.New("上传函数不能为空")
	}
	option := NewExportUploadOptions(opts...)
	if option.Encrypt && option.EncryptFunc == nil {
		return result, exception.ERR_COMMON_BADPARAM.New("加密函数不能为空")
	}
	if option.TmpRoot != "" {
		if err := os.MkdirAll(option.TmpRoot, 0o755); err != nil {
			return result, exception.ERR_BUSI.Wrap(fmt.Errorf("创建导出临时目录失败: %w", err))
		}
	}
	// 每次导出使用独立临时目录，函数返回前统一清理
	prefix := sanitizeExportFileName(option.Busi)
	if prefix == "" {
		prefix = defaultExportUploadBusi
	}
	tempDir, err := os.MkdirTemp(option.TmpRoot, prefix+"_*")
	if err != nil {
		return result, exception.ERR_BUSI.Wrap(fmt.Errorf("创建临时目录失败: %w", err))
	}
	defer os.RemoveAll(tempDir)
	// 本地文件名只使用清理后的唯一标识，防止路径穿越并避免并发覆盖
	result.Id = sanitizeExportFileName(option.Id)
	if result.Id == "" {
		result.Id = uuid.NewString()
	}
	dst := filepath.Join(tempDir, result.Id)
	f, err := os.Create(dst)
	if err != nil {
		return result, exception.ERR_BUSI.Wrap(fmt.Errorf("创建导出文件失败: %w", err))
	}
	closed := false
	defer func() {
		if !closed {
			_ = f.Close()
		}
	}()
	var (
		ex         exception.Exception
		encryptErr error
	)
	if !option.Encrypt {
		result.Affect, ex = exportFunc(ctx, f, tempDir)
	} else {
		// 用管道将明文流交给加密器，避免在内存中缓存整个导出文件
		pr, pw := io.Pipe()
		encryptDone := make(chan error, 1)
		go func() {
			var err error
			defer func() {
				if r := recover(); r != nil {
					err = fmt.Errorf("导出文件加密协程发生 panic: %v", r)
				}
				_ = pr.CloseWithError(err)
				encryptDone <- err
			}()
			err = option.EncryptFunc(pr, f, option.Secret)
		}()
		result.Affect, ex = exportFunc(ctx, pw, tempDir)
		if ex != nil {
			_ = pw.CloseWithError(fmt.Errorf("导出失败: %w", ex))
		} else {
			_ = pw.Close()
		}
		encryptErr = <-encryptDone
	}
	closeErr := f.Close()
	closed = true
	if ex != nil {
		return result, exception.ERR_BUSI.Wrap(fmt.Errorf("导出失败: %w", ex))
	}
	if encryptErr != nil {
		return result, exception.ERR_BUSI.Wrap(fmt.Errorf("加密导出文件失败: %w", encryptErr))
	}
	if closeErr != nil {
		return result, exception.ERR_BUSI.Wrap(fmt.Errorf("关闭导出文件失败: %w", closeErr))
	}
	// 导出文件关闭后上传，上传函数返回可访问的文件地址
	result.FilePath, ex = uploadFunc(ctx, dst, tempDir)
	return result, ex
}

// sanitizeExportFileName 清理文件名中的路径部分和首尾空白，防止路径穿越。
func sanitizeExportFileName(raw string) string {
	name := strings.TrimSpace(raw)
	if name == "" {
		return ""
	}
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	if name == "" || name == "." || name == string(filepath.Separator) {
		return ""
	}
	return name
}
