package method

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/illidaris/aphrodite/pkg/convert"
	"github.com/illidaris/aphrodite/pkg/encrypter"
	"github.com/illidaris/aphrodite/pkg/exception"
)

// 下载流程默认参数。
const (
	defaultDownloadName         = "download.bin"
	defaultDownloadArchiveExt   = ".zip"
	defaultMultiDownloadArchive = "download_files.zip"
	defaultDownloadPackageDir   = "files"
	defaultDownloadTempPrefix   = "download_"
)

// DownloadSource 明确描述下载输入。URL 与 Reader 必须且只能设置一个。
// Name 可选，用于指定解密后的文件名；支持相对子路径，例如 reports/a.csv。
type DownloadSource struct {
	URL    string    // HTTP/HTTPS 下载地址
	Reader io.Reader // 文件流输入，例如 *os.File、*bytes.Buffer
	Name   string    // 解密后的文件名，可包含相对子目录
}

// DownloadOption 定义下载、解密和压缩流程的可选配置。
type DownloadOption func(*DownloadOptions)

// DownloadOptions 描述下载、解密和压缩流程的配置。
type DownloadOptions struct {
	TmpRoot         string                                                                // 临时文件根目录，为空时使用系统临时目录
	Name            string                                                                // 单文件原始文件名；多文件请使用 DownloadSource.Name
	ArchiveName     string                                                                // 压缩后归档名称，用于推断 zip/rar/7z/tar 及 gzip
	PackageDir      string                                                                // 多文件归档的根目录名；为空时使用归档文件名（去扩展名）
	Decrypt         bool                                                                  // 是否在压缩前执行解密
	Secret          string                                                                // 传给默认解密器或自定义解密函数的密钥
	DecryptFunc     func(src io.Reader, dst io.Writer, secret string) exception.Exception // 自定义解密函数；配置后优先于默认解密器
	DecryptOptions  []encrypter.Option                                                    // 默认流式解密器配置，例如 encrypter.WithAESGCM()
	CompressOptions []convert.CompressOption                                              // 传给 convert.Compress 的压缩配置
	HTTPClient      *http.Client                                                          // URL 下载使用的 HTTP 客户端，默认 http.DefaultClient
	Headers         http.Header                                                           // URL 下载附加请求头
	decryptFuncSet  bool                                                                  // 是否显式配置了自定义解密函数
}

// WithDownloadTmpRoot 设置临时文件根目录，目录不存在时会自动创建。
func WithDownloadTmpRoot(v string) DownloadOption {
	return func(o *DownloadOptions) { o.TmpRoot = v }
}

// WithDownloadName 设置单文件原始文件名，例如 report.csv；该名称也会作为归档内的默认文件名。
// 多文件下载请通过 DownloadSource.Name 指定每个文件名称。
func WithDownloadName(v string) DownloadOption {
	return func(o *DownloadOptions) { o.Name = v }
}

// WithDownloadArchiveName 设置压缩后的归档名称并用于推断格式，例如 bundle.zip、bundle.tar.gz、bundle.7z。
// 归档最终以字节流返回，不会写入该名称对应的本地文件。
func WithDownloadArchiveName(v string) DownloadOption {
	return func(o *DownloadOptions) { o.ArchiveName = v }
}

// WithDownloadPackageDir 设置多文件归档内的根目录名称。
// 例如设置为 reports 时，归档内路径为 reports/a.csv、reports/b.csv；为空时使用归档名（去扩展名）。
func WithDownloadPackageDir(v string) DownloadOption {
	return func(o *DownloadOptions) { o.PackageDir = v }
}

// WithDownloadDecrypt 启用 pkg/encrypter 流式解密，并设置密钥及解密模式。
// 多文件下载时，该配置会应用到每一个输入文件。
// 示例：
//
//	data, ex := Download(ctx, file,
//		WithDownloadDecrypt("secret", encrypter.WithAESGCM()),
//		WithDownloadCompressOptions(convert.WithGzip(true)),
//	)
func WithDownloadDecrypt(secret string, opts ...encrypter.Option) DownloadOption {
	return func(o *DownloadOptions) {
		o.Decrypt = true
		o.Secret = secret
		o.DecryptOptions = append([]encrypter.Option(nil), opts...)
		o.DecryptFunc = nil
		o.decryptFuncSet = false
	}
}

// WithDownloadDecryptFunc 启用自定义流式解密函数，并设置传给该函数的密钥。
// 多文件下载时，该配置会应用到每一个输入文件。
// 示例：
//
//	data, ex := Download(ctx, reader, WithDownloadDecryptFunc("secret", decryptFunc))
func WithDownloadDecryptFunc(secret string, f func(src io.Reader, dst io.Writer, secret string) exception.Exception) DownloadOption {
	return func(o *DownloadOptions) {
		o.Decrypt = true
		o.Secret = secret
		o.DecryptFunc = f
		o.decryptFuncSet = true
	}
}

// WithDownloadCompressOptions 追加传给 pkg/convert.Compress 的压缩选项。
// 可多次调用；压缩选项按传入顺序生效。
func WithDownloadCompressOptions(opts ...convert.CompressOption) DownloadOption {
	return func(o *DownloadOptions) {
		o.CompressOptions = append(o.CompressOptions, opts...)
	}
}

// WithDownloadHTTPClient 设置 URL 下载使用的 HTTP 客户端。
func WithDownloadHTTPClient(client *http.Client) DownloadOption {
	return func(o *DownloadOptions) { o.HTTPClient = client }
}

// WithDownloadHeader 为 URL 下载请求追加一个请求头；多文件下载时应用到所有 URL 请求。
func WithDownloadHeader(key, value string) DownloadOption {
	return func(o *DownloadOptions) {
		if o.Headers == nil {
			o.Headers = make(http.Header)
		}
		o.Headers.Add(key, value)
	}
}

// NewDownloadOptions 合并所有可选项并填充默认值，nil 选项会被忽略。
func NewDownloadOptions(opts ...DownloadOption) *DownloadOptions {
	o := &DownloadOptions{
		HTTPClient: http.DefaultClient,
		Headers:    make(http.Header),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(o)
		}
	}
	if o.Headers == nil {
		o.Headers = make(http.Header)
	}
	return o
}

// Download 支持从 URL、文件流或多个文件读取内容，按需解密后调用 pkg/convert.Compress 压缩，并返回归档字节流。
//
// src 支持以下类型：
//   - string 或 *url.URL：单个 HTTP/HTTPS URL；
//   - io.Reader：单个文件流，例如 *os.File、*bytes.Buffer；调用方负责关闭该流；
//   - DownloadSource 或 *DownloadSource：显式指定 URL、Reader 及可选文件名；
//   - []DownloadSource、[]*DownloadSource：多个文件，可混合 URL 与 Reader；
//   - []string：多个 HTTP/HTTPS URL。
//
// 未配置 WithDownloadDecrypt/WithDownloadDecryptFunc 时，输入按明文处理。
// 单文件未配置 WithDownloadArchiveName 时，默认以“原始文件名.zip”压缩，归档内保留原始文件名。
// 多文件默认以 download_files.zip 压缩，并统一放入 download_files/ 根目录；根目录可通过 WithDownloadPackageDir 修改。
// 重名文件会自动生成 report_2.csv、report_3.csv 等名称，避免互相覆盖。
// 压缩密码、gzip、7z/rar 格式及归档内目录均通过 WithDownloadCompressOptions 传入。
// 临时文件会在函数返回前自动清理，最终仅返回压缩文件字节。
//
// 示例：
//
//	// 单文件 URL -> AES-GCM 解密 -> zip.gz -> bytes
//	data, ex := Download(ctx, "https://example.com/report.csv",
//		WithDownloadHeader("Authorization", "Bearer token"),
//		WithDownloadDecrypt("secret", encrypter.WithAESGCM()),
//		WithDownloadArchiveName("report.zip.gz"),
//		WithDownloadCompressOptions(convert.WithName("reports/report.csv")),
//	)
//
//	// 多个 URL 与文件流 -> 逐个解密 -> 打包为一个 zip
//	file, err := os.Open("encrypted.dat")
//	if err != nil {
//		return err
//	}
//	defer file.Close()
//
//	data, ex = Download(ctx, []DownloadSource{
//		{URL: "https://example.com/a.csv"},
//		{URL: "https://example.com/b.csv"},
//		{Reader: file, Name: "c.csv"},
//	},
//		WithDownloadDecrypt("secret", encrypter.WithAESGCM()),
//		WithDownloadArchiveName("reports.zip"),
//		WithDownloadPackageDir("reports"),
//	)
//
//	// 也可以直接调用 DownloadFiles
//	data, ex = DownloadFiles(ctx, []DownloadSource{
//		{URL: "https://example.com/a.csv"},
//		{URL: "https://example.com/b.csv"},
//	}, WithDownloadArchiveName("bundle.tar.gz"))
func Download(ctx context.Context, src any, opts ...DownloadOption) ([]byte, exception.Exception) {
	if ctx == nil {
		return nil, exception.ERR_COMMON_BADPARAM.New("上下文不能为空")
	}
	if isNilDownloadValue(src) {
		return nil, exception.ERR_COMMON_BADPARAM.New("下载输入不能为空")
	}

	// 切片输入统一交给多文件打包流程；单值输入保留单文件归档行为。
	switch value := src.(type) {
	case []DownloadSource:
		return DownloadFiles(ctx, value, opts...)
	case []*DownloadSource:
		sources := make([]DownloadSource, 0, len(value))
		for i, source := range value {
			if source == nil {
				return nil, exception.ERR_COMMON_BADPARAM.New(fmt.Sprintf("第%d个下载源不能为空", i+1))
			}
			sources = append(sources, *source)
		}
		return DownloadFiles(ctx, sources, opts...)
	case []string:
		sources := make([]DownloadSource, 0, len(value))
		for _, rawURL := range value {
			sources = append(sources, DownloadSource{URL: rawURL})
		}
		return DownloadFiles(ctx, sources, opts...)
	default:
		return downloadSingle(ctx, src, opts...)
	}
}

// DownloadFiles 同时下载或读取多个文件，逐个解密后调用 pkg/convert.Compress 打包为一个归档并返回字节流。
//
// 多文件归档默认名为 download_files.zip，归档内默认根目录为 download_files/。
// 可通过 WithDownloadArchiveName 设置归档名称及压缩格式，通过 WithDownloadPackageDir 设置归档内根目录。
// 每个文件的名称优先取 DownloadSource.Name（支持相对子路径）；URL 未指定名称时依次使用 Content-Disposition 和 URL 文件名。
// 相同文件名会自动追加 _2、_3 等序号。
//
// 示例：
//
//	data, ex := DownloadFiles(ctx, []DownloadSource{
//		{URL: "https://example.com/a.csv"},
//		{URL: "https://example.com/b.csv", Name: "orders/b.csv"},
//	}, WithDownloadArchiveName("bundle.zip"))
func DownloadFiles(ctx context.Context, sources []DownloadSource, opts ...DownloadOption) ([]byte, exception.Exception) {
	if ctx == nil {
		return nil, exception.ERR_COMMON_BADPARAM.New("上下文不能为空")
	}
	if len(sources) == 0 {
		return nil, exception.ERR_COMMON_BADPARAM.New("下载文件列表不能为空")
	}
	return downloadMany(ctx, sources, opts...)
}

// downloadSingle 将单个文件下载或读取到临时目录，解密后调用 convert.Compress 生成单文件归档。
func downloadSingle(ctx context.Context, src any, opts ...DownloadOption) ([]byte, exception.Exception) {
	option := NewDownloadOptions(opts...)
	if ex := validateDownloadOptions(option); ex != nil {
		return nil, ex
	}
	tempDir, ex := createDownloadTempDir(option)
	if ex != nil {
		return nil, ex
	}
	defer func() { _ = os.RemoveAll(tempDir) }()

	sourceName, ex := materializeDownloadSource(ctx, src, tempDir, option, nil)
	if ex != nil {
		return nil, ex
	}
	if ex := checkDownloadContext(ctx); ex != nil {
		return nil, ex
	}

	archiveName := sanitizeDownloadFileName(option.ArchiveName)
	if archiveName == "" {
		archiveName = sanitizeDownloadFileName(sourceName) + defaultDownloadArchiveExt
	}
	plainPath := filepath.Join(tempDir, filepath.FromSlash(sourceName))
	return compressDownloadPackage(ctx, tempDir, convert.FileInput(plainPath, sourceName), archiveName, option)
}

// downloadMany 将多个输入逐个物化到统一的归档根目录，再交给 convert.Compress 一次性打包。
func downloadMany(ctx context.Context, sources []DownloadSource, opts ...DownloadOption) ([]byte, exception.Exception) {
	option := NewDownloadOptions(opts...)
	if option.Name != "" {
		return nil, exception.ERR_COMMON_BADPARAM.New("多文件下载请使用 DownloadSource.Name 指定各文件名称")
	}
	if ex := validateDownloadOptions(option); ex != nil {
		return nil, ex
	}
	tempDir, ex := createDownloadTempDir(option)
	if ex != nil {
		return nil, ex
	}
	defer func() { _ = os.RemoveAll(tempDir) }()

	archiveName := sanitizeDownloadFileName(option.ArchiveName)
	if archiveName == "" {
		archiveName = defaultMultiDownloadArchive
	}
	packageDir := sanitizeDownloadFileName(option.PackageDir)
	if packageDir == "" {
		packageDir = downloadPackageDirFromArchiveName(archiveName)
	}
	if packageDir == "" {
		packageDir = defaultDownloadPackageDir
	}

	packagePath := filepath.Join(tempDir, packageDir)
	if err := os.MkdirAll(packagePath, 0o755); err != nil {
		return nil, exception.ERR_BUSI.Wrap(fmt.Errorf("创建归档目录失败: %w", err))
	}

	// 记录已使用的名称，后续重名文件会生成 _2、_3 等后缀。
	usedNames := make(map[string]int, len(sources))
	// 逐个下载并解密文件，保持输入顺序；任一文件失败都会中止整个打包流程。
	for i, source := range sources {
		if source.URL == "" && source.Reader == nil {
			return nil, exception.ERR_COMMON_BADPARAM.New(fmt.Sprintf("第%d个下载源必须设置URL或Reader", i+1))
		}
		if ex := checkDownloadContext(ctx); ex != nil {
			return nil, ex
		}
		if _, ex := materializeDownloadSource(ctx, source, packagePath, option, usedNames); ex != nil {
			return nil, ex
		}
	}
	if ex := checkDownloadContext(ctx); ex != nil {
		return nil, ex
	}

	// 将整个归档根目录一次性交给 pkg/convert，生成包含全部文件的单一归档。
	input := convert.FolderInput(packagePath, packageDir)
	return compressDownloadPackage(ctx, tempDir, input, archiveName, option)
}

// compressDownloadPackage 调用 pkg/convert.Compress 生成归档，读取归档字节并在返回前清理临时文件。
func compressDownloadPackage(ctx context.Context, tempDir string, input convert.CompressInput, archiveName string, option *DownloadOptions) ([]byte, exception.Exception) {
	archivePath := filepath.Join(tempDir, archiveName)
	if err := convert.Compress(input, archivePath, option.CompressOptions...); err != nil {
		return nil, exception.ERR_BUSI.Wrap(fmt.Errorf("压缩下载文件失败: %w", err))
	}
	if ex := checkDownloadContext(ctx); ex != nil {
		return nil, ex
	}
	data, err := os.ReadFile(archivePath)
	if err != nil {
		return nil, exception.ERR_BUSI.Wrap(fmt.Errorf("读取压缩结果失败: %w", err))
	}
	return data, nil
}

// validateDownloadOptions 校验 HTTP 客户端、解密配置以及临时目录是否可用。
func validateDownloadOptions(option *DownloadOptions) exception.Exception {
	if option.HTTPClient == nil {
		return exception.ERR_COMMON_BADPARAM.New("HTTP客户端不能为空")
	}
	if option.Decrypt && option.decryptFuncSet && option.DecryptFunc == nil {
		return exception.ERR_COMMON_BADPARAM.New("解密函数不能为空")
	}
	if option.Decrypt && option.DecryptFunc == nil && option.Secret == "" {
		return exception.ERR_COMMON_BADPARAM.New("解密密钥不能为空")
	}
	if option.TmpRoot != "" {
		if err := os.MkdirAll(option.TmpRoot, 0o755); err != nil {
			return exception.ERR_BUSI.Wrap(fmt.Errorf("创建下载临时目录失败: %w", err))
		}
	}
	return nil
}

// createDownloadTempDir 在用户指定目录或系统临时目录中创建独立工作目录。
func createDownloadTempDir(option *DownloadOptions) (string, exception.Exception) {
	tempDir, err := os.MkdirTemp(option.TmpRoot, defaultDownloadTempPrefix+"*")
	if err != nil {
		return "", exception.ERR_BUSI.Wrap(fmt.Errorf("创建下载临时目录失败: %w", err))
	}
	return tempDir, nil
}

// materializeDownloadSource 打开一个下载源，经可选解密后写入目标目录，并返回归档内相对文件名。
func materializeDownloadSource(ctx context.Context, src any, destDir string, option *DownloadOptions, usedNames map[string]int) (string, exception.Exception) {
	rawReader, sourceName, closeReader, ex := openDownloadSource(ctx, src, option)
	if ex != nil {
		return "", ex
	}
	// HTTP 响应体由本函数负责关闭；调用方传入的文件流由调用方负责关闭。
	if closeReader != nil {
		defer func() { _ = closeReader() }()
	}

	// 清理归档内相对路径，并为同名文件生成唯一名称。
	sourceName = normalizeDownloadRelativeName(sourceName)
	if sourceName == "" {
		sourceName = defaultDownloadName
	}
	sourceName = uniqueDownloadFileName(sourceName, usedNames)

	plainPath := filepath.Join(destDir, filepath.FromSlash(sourceName))
	if err := os.MkdirAll(filepath.Dir(plainPath), 0o755); err != nil {
		return "", exception.ERR_BUSI.Wrap(fmt.Errorf("创建下载文件目录失败: %w", err))
	}
	// 解密后明文只写入本次调用专属的临时目录，函数返回前会整体删除。
	plainFile, err := os.OpenFile(plainPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return "", exception.ERR_BUSI.Wrap(fmt.Errorf("创建下载临时文件失败: %w", err))
	}

	stageEx := writeDownloadContent(rawReader, plainFile, option)
	closeErr := plainFile.Close()
	if stageEx != nil {
		return "", stageEx
	}
	if closeErr != nil {
		return "", exception.ERR_BUSI.Wrap(fmt.Errorf("关闭下载临时文件失败: %w", closeErr))
	}
	return sourceName, nil
}

// openDownloadSource 根据输入类型创建统一的 Reader，并返回原始文件名及清理函数。
func openDownloadSource(ctx context.Context, src any, option *DownloadOptions) (io.Reader, string, func() error, exception.Exception) {
	// 根据输入类型选择 URL 下载、显式 DownloadSource 或直接 Reader。
	switch value := src.(type) {
	case DownloadSource:
		return openExplicitDownloadSource(ctx, value, option)
	case *DownloadSource:
		if value == nil {
			return nil, "", nil, exception.ERR_COMMON_BADPARAM.New("下载输入不能为空")
		}
		return openExplicitDownloadSource(ctx, *value, option)
	case string:
		return openDownloadURL(ctx, value, option)
	case *url.URL:
		if value == nil {
			return nil, "", nil, exception.ERR_COMMON_BADPARAM.New("下载URL不能为空")
		}
		return openDownloadURL(ctx, value.String(), option)
	case io.Reader:
		name := option.Name
		if name == "" {
			name = downloadReaderName(value)
		}
		return value, name, nil, nil
	default:
		return nil, "", nil, exception.ERR_COMMON_BADPARAM.New(fmt.Sprintf("不支持的下载输入类型: %T", src))
	}
}

// openExplicitDownloadSource 处理 DownloadSource，校验 URL 与 Reader 互斥并确定文件名称。
func openExplicitDownloadSource(ctx context.Context, source DownloadSource, option *DownloadOptions) (io.Reader, string, func() error, exception.Exception) {
	if source.URL != "" && source.Reader != nil {
		return nil, "", nil, exception.ERR_COMMON_BADPARAM.New("下载源的URL与Reader不能同时设置")
	}
	if source.URL != "" {
		reader, urlName, closeFn, ex := openDownloadURL(ctx, source.URL, option)
		if ex != nil {
			return nil, "", nil, ex
		}
		if source.Name != "" {
			urlName = source.Name
		}
		return reader, urlName, closeFn, nil
	}
	if source.Reader == nil {
		return nil, "", nil, exception.ERR_COMMON_BADPARAM.New("下载源必须设置URL或Reader")
	}
	name := source.Name
	if name == "" {
		name = option.Name
	}
	if name == "" {
		name = downloadReaderName(source.Reader)
	}
	return source.Reader, name, nil, nil
}

// downloadReaderName 从 *os.File 等带 Name 方法的 Reader 中提取默认文件名。
func downloadReaderName(reader io.Reader) string {
	if named, ok := reader.(interface{ Name() string }); ok {
		return named.Name()
	}
	return ""
}

// openDownloadURL 发起 HTTP GET 请求，校验状态码并返回响应体、推断文件名和关闭函数。
func openDownloadURL(ctx context.Context, rawURL string, option *DownloadOptions) (io.Reader, string, func() error, exception.Exception) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return nil, "", nil, exception.ERR_COMMON_BADPARAM.New("下载URL必须为有效的HTTP或HTTPS地址")
	}
	// 使用请求上下文，确保调用方取消或超时时能终止下载。
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return nil, "", nil, exception.ERR_COMMON_BADPARAM.Wrap(fmt.Errorf("创建下载请求失败: %w", err))
	}
	// 复制附加请求头到本次请求，避免修改共享的 Header。
	for key, values := range option.Headers {
		for _, value := range values {
			request.Header.Add(key, value)
		}
	}

	response, err := option.HTTPClient.Do(request)
	if err != nil {
		errorType := exception.ERR_UNRESPONSE
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			errorType = exception.ERR_COMMON_TIMEOUT
		}
		return nil, "", nil, errorType.Wrap(fmt.Errorf("下载文件失败: %w", err))
	}
	// 仅 2xx 响应视为下载成功；失败时立即关闭响应体，避免连接泄漏。
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		_ = response.Body.Close()
		return nil, "", nil, exception.ERR_UNRESPONSE.New(fmt.Sprintf("下载文件失败: HTTP %s", response.Status))
	}

	name := option.Name
	if name == "" {
		nameURL := parsed
		if response.Request != nil && response.Request.URL != nil {
			nameURL = response.Request.URL
		}
		name = downloadNameFromResponse(nameURL, response.Header)
	}
	return response.Body, name, response.Body.Close, nil
}

// downloadNameFromResponse 优先从 Content-Disposition 提取文件名，其次从 URL 路径提取。
func downloadNameFromResponse(parsed *url.URL, header http.Header) string {
	if disposition := header.Get("Content-Disposition"); disposition != "" {
		_, params, err := mime.ParseMediaType(disposition)
		if err == nil {
			if name := params["filename"]; name != "" {
				return sanitizeDownloadFileName(name)
			}
			if name := params["filename*"]; name != "" {
				if _, encoded, ok := strings.Cut(name, "''"); ok {
					if decoded, unescapeErr := url.PathUnescape(encoded); unescapeErr == nil {
						return sanitizeDownloadFileName(decoded)
					}
				}
				return sanitizeDownloadFileName(name)
			}
		}
	}
	if parsed.Path == "" || strings.HasSuffix(parsed.Path, "/") {
		return ""
	}
	name := path.Base(parsed.Path)
	if name == "." || name == "/" {
		return ""
	}
	return sanitizeDownloadFileName(name)
}

// writeDownloadContent 按配置将输入流原样写入、使用默认 encrypter 解密或调用自定义解密函数。
func writeDownloadContent(src io.Reader, dst io.Writer, option *DownloadOptions) exception.Exception {
	// 未启用解密时按原始字节流式写入临时文件。
	if !option.Decrypt {
		if _, err := io.Copy(dst, src); err != nil {
			return exception.ERR_BUSI.Wrap(fmt.Errorf("读取下载内容失败: %w", err))
		}
		return nil
	}
	// 自定义解密函数优先于 pkg/encrypter 的默认解密流程。
	if option.DecryptFunc != nil {
		return invokeDownloadDecrypt(option.DecryptFunc, src, dst, option.Secret)
	}
	if err := encrypter.DecryptStream(src, dst, []byte(option.Secret), option.DecryptOptions...); err != nil {
		return exception.ERR_BUSI.Wrap(fmt.Errorf("解密下载文件失败: %w", err))
	}
	return nil
}

// invokeDownloadDecrypt 为自定义解密函数增加 panic 防护，避免异常终止整个下载流程。
func invokeDownloadDecrypt(fn func(src io.Reader, dst io.Writer, secret string) exception.Exception, src io.Reader, dst io.Writer, secret string) (ex exception.Exception) {
	defer func() {
		if recovered := recover(); recovered != nil {
			ex = exception.ERR_BUSI.Wrap(fmt.Errorf("解密下载文件发生panic: %v", recovered))
		}
	}()
	if fn == nil {
		return exception.ERR_COMMON_BADPARAM.New("解密函数不能为空")
	}
	return fn(src, dst, secret)
}

// checkDownloadContext 在耗时阶段之间检查取消或超时状态。
func checkDownloadContext(ctx context.Context) exception.Exception {
	if err := ctx.Err(); err != nil {
		return exception.ERR_COMMON_TIMEOUT.Wrap(fmt.Errorf("下载处理已取消: %w", err))
	}
	return nil
}

// isNilDownloadValue 判断接口值是否为 nil，同时识别包含 typed nil 的切片、指针等输入。
func isNilDownloadValue(value any) bool {
	if value == nil {
		return true
	}
	rv := reflect.ValueOf(value)
	switch rv.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Ptr, reflect.Slice:
		return rv.IsNil()
	default:
		return false
	}
}

// downloadPackageDirFromArchiveName 根据归档名推导默认的归档内根目录名，例如 bundle.tar.gz -> bundle。
func downloadPackageDirFromArchiveName(archiveName string) string {
	name := sanitizeDownloadFileName(archiveName)
	lower := strings.ToLower(name)
	for _, suffix := range []string{".tar.gz", ".zip.gz", ".rar.gz", ".7z.gz", ".tar.bz2", ".tar.xz", ".zip", ".rar", ".7z", ".tar", ".gz"} {
		if strings.HasSuffix(lower, suffix) {
			return sanitizeDownloadFileName(name[:len(name)-len(suffix)])
		}
	}
	return sanitizeDownloadFileName(name)
}

// uniqueDownloadFileName 以大小写不敏感方式检测重名，并生成 file_2.ext、file_3.ext 等名称。
func uniqueDownloadFileName(name string, usedNames map[string]int) string {
	if usedNames == nil {
		return name
	}
	key := strings.ToLower(name)
	if _, exists := usedNames[key]; !exists {
		usedNames[key] = 1
		return name
	}

	stem, ext := splitDownloadFileExtension(name)
	for index := 2; ; index++ {
		candidate := fmt.Sprintf("%s_%d%s", stem, index, ext)
		candidateKey := strings.ToLower(candidate)
		if _, exists := usedNames[candidateKey]; !exists {
			usedNames[candidateKey] = 1
			return candidate
		}
	}
}

// splitDownloadFileExtension 识别常见复合扩展名，使重名序号追加在文件主名之后。
func splitDownloadFileExtension(name string) (string, string) {
	lower := strings.ToLower(name)
	for _, suffix := range []string{".tar.gz", ".zip.gz", ".rar.gz", ".7z.gz", ".tar.bz2", ".tar.xz"} {
		if strings.HasSuffix(lower, suffix) {
			return name[:len(name)-len(suffix)], name[len(name)-len(suffix):]
		}
	}
	ext := filepath.Ext(name)
	return strings.TrimSuffix(name, ext), ext
}

// normalizeDownloadRelativeName 优先保留安全相对路径；绝对路径或路径穿越输入会回退为纯文件名。
func normalizeDownloadRelativeName(raw string) string {
	if safe := sanitizeDownloadRelativePath(raw); safe != "" {
		return safe
	}
	return sanitizeDownloadFileName(raw)
}

// sanitizeDownloadRelativePath 清理多级归档路径，拒绝绝对路径、盘符及上级目录，防止路径穿越。
func sanitizeDownloadRelativePath(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.ContainsRune(raw, '\x00') {
		return ""
	}
	raw = strings.ReplaceAll(raw, "\\", "/")
	if strings.HasPrefix(raw, "/") || path.IsAbs(raw) || filepath.IsAbs(raw) || filepath.VolumeName(raw) != "" || (len(raw) >= 2 && raw[1] == ':') {
		return ""
	}
	cleaned := path.Clean(raw)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return ""
	}
	// 对每一级目录名单独清理，确保所有路径片段都可用于本地临时文件。
	parts := strings.Split(cleaned, "/")
	for i, part := range parts {
		safePart := sanitizeDownloadFileName(part)
		if safePart == "" || safePart == "." || safePart == ".." {
			return ""
		}
		parts[i] = safePart
	}
	return strings.Join(parts, "/")
}

// sanitizeDownloadFileName 清理文件名中的路径、控制字符和跨平台非法字符，只保留单个安全文件名。
func sanitizeDownloadFileName(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	raw = strings.ReplaceAll(raw, "\\", "/")
	raw = path.Base(raw)
	if raw == "" || raw == "." || raw == ".." || raw == "/" || strings.ContainsRune(raw, '\x00') {
		return ""
	}
	replacement := strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune(`<>:"/\|?*`, r) {
			return '_'
		}
		return r
	}, raw)
	replacement = strings.TrimRight(replacement, ". ")
	if replacement == "" || replacement == "." || replacement == ".." {
		return ""
	}
	return replacement
}
