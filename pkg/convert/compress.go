package convert

import (
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

var (
	// ErrCompressUnsupportedInput 表示 Compress 收到不支持的输入类型。
	ErrCompressUnsupportedInput = errors.New("convert: unsupported compress input")
	// ErrCompressUnsupportedFormat 表示无法识别或不支持目标压缩格式。
	ErrCompressUnsupportedFormat = errors.New("convert: unsupported compress format")
	// ErrCompressPasswordUnsupported 表示目标格式不支持密码保护。
	ErrCompressPasswordUnsupported = errors.New("convert: password protection is not supported for this format")
	// ErrCompressToolNotFound 表示未找到所需的 7z 或 rar 可执行文件。
	ErrCompressToolNotFound = errors.New("convert: compressor executable not found")
	// ErrCompressInvalidName 表示归档内名称非法，例如包含绝对路径或上级目录。
	ErrCompressInvalidName = errors.New("convert: invalid archive entry name")
	// ErrCompressDestinationIsSource 表示输出路径与输入文件相同。
	ErrCompressDestinationIsSource = errors.New("convert: destination path is the same as source file")
)

// CompressFormat 表示压缩归档格式。
type CompressFormat string

const (
	// CompressZIP 表示 zip 格式。
	CompressZIP CompressFormat = "zip"
	// CompressRAR 表示 rar 格式。
	CompressRAR CompressFormat = "rar"
	// Compress7Z 表示 7z 格式。
	Compress7Z CompressFormat = "7z"
	// CompressTAR 表示 tar 格式。
	CompressTAR CompressFormat = "tar"
)

// CompressInput 明确描述一个压缩输入。
// Path 非空时表示文件或文件夹路径；否则 Data 作为原始内容写入归档。
type CompressInput struct {
	// Name 是归档内的文件或根目录名称；为空时使用默认名称。
	Name string
	// Path 是待压缩的文件或文件夹路径，与 Data 互斥。
	Path string
	// Data 是字符串或二进制内容，与 Path 互斥。
	Data []byte
}

// StringInput 创建字符串内容输入，name 为归档内文件名，content 为原始字符串。
//
// 示例：
//
//	input := StringInput("sub/hello.txt", "hello world")
func StringInput(name, content string) CompressInput {
	return CompressInput{Name: name, Data: []byte(content)}
}

// FileInput 创建文件输入，path 为文件路径，name 为归档内文件名；name 为空时使用文件名。
//
// 示例：
//
//	input := FileInput("D:/data/report.pdf", "reports/report.pdf")
func FileInput(path, name string) CompressInput {
	return CompressInput{Name: name, Path: path}
}

// FolderInput 创建文件夹输入，path 为文件夹路径，name 为归档内根目录名；name 为空时使用文件夹名。
//
// 示例：
//
//	input := FolderInput("D:/data/docs", "docs")
func FolderInput(path, name string) CompressInput {
	return CompressInput{Name: name, Path: path}
}

// CompressOption 定义 Compress 的函数式配置项。
type CompressOption func(*compressOptions)

type compressCommandRunner func(binary, dir string, args []string) error

type compressOptions struct {
	format         CompressFormat
	password       string
	gzip           bool
	gzipSet        bool
	name           string
	compressorPath string
	commandRunner  compressCommandRunner
}

// WithFormat 指定输出格式，优先级高于目标文件扩展名。
//
// 示例：
//
//	err := Compress("hello", "out/archive.bin", WithFormat(CompressTAR))
func WithFormat(format CompressFormat) CompressOption {
	return func(o *compressOptions) { o.format = format }
}

// WithPassword 设置归档打开密码。
// zip、7z、rar 支持密码保护；tar 格式不支持密码并会返回 ErrCompressPasswordUnsupported。
// zip 密码保护依赖 7z 可执行文件，rar 压缩依赖 rar 可执行文件。
//
// 示例：
//
//	err := Compress(FolderInput("D:/data/docs", "docs"), "out/docs.7z", WithPassword("secret"))
func WithPassword(password string) CompressOption {
	return func(o *compressOptions) { o.password = password }
}

// WithGzip 设置是否在最终归档之外再应用 gzip 压缩；显式配置时优先于目标文件扩展名。
//
// 示例：
//
//	err := Compress(StringInput("a.txt", "hello"), "out/data.tar.gz", WithGzip(true))
func WithGzip(enable bool) CompressOption {
	return func(o *compressOptions) {
		o.gzip = enable
		o.gzipSet = true
	}
}

// WithName 设置归档内的文件或根目录名称，优先级高于输入对象中的 Name。
//
// 示例：
//
//	err := Compress("hello", "out/hello.zip", WithName("sub/hello.txt"))
func WithName(name string) CompressOption {
	return func(o *compressOptions) { o.name = name }
}

// WithCompressorPath 设置 7z 或 rar 可执行文件路径；为空时从 PATH 和常见安装目录查找。
//
// 示例：
//
//	err := Compress("D:/data/docs", "out/docs.7z", WithCompressorPath(`C:\Program Files\7-Zip\7z.exe`))
func WithCompressorPath(path string) CompressOption {
	return func(o *compressOptions) { o.compressorPath = path }
}

// 仅用于包内单元测试替换外部命令执行器。
func withCommandRunner(runner compressCommandRunner) CompressOption {
	return func(o *compressOptions) { o.commandRunner = runner }
}

// Compress 将字符串、文件或文件夹压缩到 dst。
//
// src 支持以下类型：
//   - string：若为已存在的文件或文件夹路径则压缩该路径，否则作为普通字符串内容压缩；
//   - []byte：作为原始二进制内容压缩；
//   - CompressInput，或 StringInput/FileInput/FolderInput 构造的值；
//   - *os.File：按其文件名对应的路径作为文件输入。
//
// 未通过 WithFormat 指定格式时，根据 dst 扩展名选择 zip、rar、7z 或 tar。
// 扩展名为 .gz（例如 backup.tar.gz、backup.zip.gz）时会自动启用 gzip；
// 也可使用 WithGzip 显式控制。目标文件已存在时会被覆盖。
//
// zip/tar 默认使用 Go 标准库实现。7z、rar 以及加密 zip 需要本机提供 7z/rar 可执行文件，
// 可通过 WithCompressorPath 指定路径。
//
// 示例：
//
//	// 字符串压缩为 zip，放入归档内的子目录
//	err := Compress("hello world", "out/hello.zip", WithName("sub/hello.txt"))
//
//	// 单个文件压缩为 tar.gz
//	err = Compress(
//		FileInput("D:/data/report.pdf", "reports/report.pdf"),
//		"out/report.tar.gz",
//	)
//
//	// 文件夹递归压缩为加密 7z，保留所有子目录
//	err = Compress(
//		FolderInput("D:/data/docs", "docs"),
//		"out/docs.7z",
//		WithPassword("secret"),
//	)
//
//	// 文件夹压缩为加密 RAR，需要本机安装 rar/WinRAR
//	err = Compress(
//		"D:/data/docs",
//		"out/docs.rar",
//		WithPassword("secret"),
//	)
//
//	// 对最终归档再应用 gzip
//	err = Compress(
//		StringInput("a.txt", "hello"),
//		"out/data.zip.gz",
//		WithGzip(true),
//	)
//
//	// 指定 7z 可执行文件路径
//	err = Compress(
//		"D:/data/docs",
//		"out/docs.7z",
//		WithCompressorPath(`C:\Program Files\7-Zip\7z.exe`),
//	)
func Compress(src any, dst string, opts ...CompressOption) error {
	if strings.TrimSpace(dst) == "" {
		return errors.New("convert: destination path is empty")
	}

	cfg := compressOptions{}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	format, useGzip, err := resolveCompressFormat(dst, &cfg)
	if err != nil {
		return err
	}
	if format == CompressTAR && cfg.password != "" {
		return fmt.Errorf("%w: %s", ErrCompressPasswordUnsupported, format)
	}

	source, err := normalizeCompressSource(src, cfg.name)
	if err != nil {
		return err
	}

	dstAbs, err := filepath.Abs(dst)
	if err != nil {
		return fmt.Errorf("resolve destination path: %w", err)
	}
	dstAbs = filepath.Clean(dstAbs)

	if source.path != "" && !source.isDir && samePath(source.path, dstAbs) {
		return ErrCompressDestinationIsSource
	}
	if info, statErr := os.Stat(dstAbs); statErr == nil {
		if info.IsDir() {
			return fmt.Errorf("destination %q is a directory", dst)
		}
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return fmt.Errorf("stat destination %q: %w", dst, statErr)
	}

	workDir, err := os.MkdirTemp("", "aphrodite-compress-*")
	if err != nil {
		return fmt.Errorf("create compress work directory: %w", err)
	}
	defer func() { _ = os.RemoveAll(workDir) }()

	archivePath := filepath.Join(workDir, "archive."+string(format))
	if isStandardLibraryFormat(format, cfg.password) {
		entries, err := collectCompressEntries(source, dstAbs)
		if err != nil {
			return err
		}
		switch format {
		case CompressZIP:
			err = writeZIPArchive(archivePath, entries)
		case CompressTAR:
			err = writeTARArchive(archivePath, entries)
		}
		if err != nil {
			return err
		}
	} else {
		if err := compressWithExternalTool(format, source, archivePath, workDir, dstAbs, cfg); err != nil {
			return err
		}
	}

	return writeCompressedOutput(archivePath, dstAbs, useGzip)
}

func resolveCompressFormat(dst string, cfg *compressOptions) (CompressFormat, bool, error) {
	base := strings.ToLower(filepath.Base(dst))
	gzipByExt := strings.HasSuffix(base, ".gz")
	formatBase := strings.TrimSuffix(base, ".gz")

	format := normalizeCompressFormat(cfg.format)
	if format == "" {
		switch filepath.Ext(formatBase) {
		case ".zip":
			format = CompressZIP
		case ".rar":
			format = CompressRAR
		case ".7z":
			format = Compress7Z
		case ".tar":
			format = CompressTAR
		default:
			return "", false, fmt.Errorf("%w: cannot infer format from %q", ErrCompressUnsupportedFormat, dst)
		}
	}
	if !isSupportedCompressFormat(format) {
		return "", false, fmt.Errorf("%w: %q", ErrCompressUnsupportedFormat, format)
	}

	useGzip := gzipByExt
	if cfg.gzipSet {
		useGzip = cfg.gzip
	}
	return format, useGzip, nil
}

func normalizeCompressFormat(format CompressFormat) CompressFormat {
	return CompressFormat(strings.TrimPrefix(strings.ToLower(strings.TrimSpace(string(format))), "."))
}

func isSupportedCompressFormat(format CompressFormat) bool {
	switch format {
	case CompressZIP, CompressRAR, Compress7Z, CompressTAR:
		return true
	default:
		return false
	}
}

func isStandardLibraryFormat(format CompressFormat, password string) bool {
	return format == CompressTAR || (format == CompressZIP && password == "")
}

type compressSource struct {
	path   string
	name   string
	isDir  bool
	isData bool
	data   []byte
}

func normalizeCompressSource(src any, overrideName string) (compressSource, error) {
	switch value := src.(type) {
	case CompressInput:
		return normalizeCompressInput(value, overrideName)
	case *CompressInput:
		if value == nil {
			return compressSource{}, fmt.Errorf("%w: nil *CompressInput", ErrCompressUnsupportedInput)
		}
		return normalizeCompressInput(*value, overrideName)
	case string:
		return normalizeStringCompressSource(value, overrideName)
	case []byte:
		return newContentCompressSource(value, chooseSourceName("", "content.bin", overrideName))
	case *os.File:
		if value == nil {
			return compressSource{}, fmt.Errorf("%w: nil *os.File", ErrCompressUnsupportedInput)
		}
		info, err := value.Stat()
		if err != nil {
			return compressSource{}, fmt.Errorf("stat input file: %w", err)
		}
		return normalizePathCompressSource(value.Name(), info, "", overrideName)
	default:
		return compressSource{}, fmt.Errorf("%w: %T", ErrCompressUnsupportedInput, src)
	}
}

func normalizeCompressInput(input CompressInput, overrideName string) (compressSource, error) {
	if input.Path != "" && input.Data != nil {
		return compressSource{}, errors.New("convert: compress input cannot set both Path and Data")
	}
	if input.Path != "" {
		info, err := os.Stat(input.Path)
		if err != nil {
			return compressSource{}, fmt.Errorf("stat compress input %q: %w", input.Path, err)
		}
		return normalizePathCompressSource(input.Path, info, input.Name, overrideName)
	}
	return newContentCompressSource(input.Data, chooseSourceName(input.Name, "content.txt", overrideName))
}

func normalizeStringCompressSource(value, overrideName string) (compressSource, error) {
	if value != "" {
		info, err := os.Stat(value)
		switch {
		case err == nil:
			return normalizePathCompressSource(value, info, "", overrideName)
		case !errors.Is(err, os.ErrNotExist):
			return compressSource{}, fmt.Errorf("stat compress source %q: %w", value, err)
		}
	}
	return newContentCompressSource([]byte(value), chooseSourceName("", "content.txt", overrideName))
}

func normalizePathCompressSource(inputPath string, info fs.FileInfo, name, overrideName string) (compressSource, error) {
	absPath, err := filepath.Abs(inputPath)
	if err != nil {
		return compressSource{}, fmt.Errorf("resolve input path %q: %w", inputPath, err)
	}
	absPath = filepath.Clean(absPath)

	archiveName, err := cleanArchiveName(chooseSourceName(name, filepath.Base(absPath), overrideName))
	if err != nil {
		return compressSource{}, err
	}
	if !info.IsDir() && !info.Mode().IsRegular() {
		return compressSource{}, fmt.Errorf("%w: %s", ErrCompressUnsupportedInput, info.Mode().String())
	}
	return compressSource{
		path:  absPath,
		name:  archiveName,
		isDir: info.IsDir(),
	}, nil
}

func newContentCompressSource(data []byte, name string) (compressSource, error) {
	archiveName, err := cleanArchiveName(name)
	if err != nil {
		return compressSource{}, err
	}
	return compressSource{
		name:   archiveName,
		isData: true,
		data:   append([]byte(nil), data...),
	}, nil
}

func chooseSourceName(name, fallback, overrideName string) string {
	if overrideName != "" {
		return overrideName
	}
	if name != "" {
		return name
	}
	return fallback
}

func cleanArchiveName(name string) (string, error) {
	name = strings.ReplaceAll(name, "\\", "/")
	if name == "" || strings.ContainsRune(name, '\x00') || strings.HasPrefix(name, "/") || path.IsAbs(name) || filepath.IsAbs(name) || filepath.VolumeName(name) != "" || (len(name) >= 2 && name[1] == ':') {
		return "", fmt.Errorf("%w: %q", ErrCompressInvalidName, name)
	}
	cleaned := path.Clean(name)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", fmt.Errorf("%w: %q", ErrCompressInvalidName, name)
	}
	return cleaned, nil
}

type archiveEntry struct {
	name       string
	path       string
	info       fs.FileInfo
	data       []byte
	hasContent bool
	isDir      bool
	isSymlink  bool
	linkTarget string
	mode       fs.FileMode
	modTime    time.Time
	size       int64
}

func collectCompressEntries(source compressSource, excludeAbs string) ([]archiveEntry, error) {
	if source.isData {
		return []archiveEntry{{
			name:       source.name,
			data:       source.data,
			hasContent: true,
			mode:       0644,
			modTime:    time.Now(),
			size:       int64(len(source.data)),
		}}, nil
	}

	if !source.isDir {
		info, err := os.Stat(source.path)
		if err != nil {
			return nil, fmt.Errorf("stat compress source %q: %w", source.path, err)
		}
		return []archiveEntry{newArchiveEntry(source.name, source.path, info, "")}, nil
	}

	walkRoot := source.path
	if linfo, err := os.Lstat(walkRoot); err == nil && linfo.Mode()&os.ModeSymlink != 0 {
		resolved, resolveErr := filepath.EvalSymlinks(walkRoot)
		if resolveErr != nil {
			return nil, fmt.Errorf("resolve source symlink %q: %w", walkRoot, resolveErr)
		}
		walkRoot = resolved
	}

	entries := make([]archiveEntry, 0)
	err := filepath.WalkDir(walkRoot, func(current string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if excludeAbs != "" && samePath(current, excludeAbs) {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}

		info, err := entry.Info()
		if err != nil {
			return fmt.Errorf("stat compress entry %q: %w", current, err)
		}
		rel, err := filepath.Rel(walkRoot, current)
		if err != nil {
			return fmt.Errorf("resolve archive entry path %q: %w", current, err)
		}

		name := source.name
		if rel != "." {
			name = path.Join(source.name, filepath.ToSlash(rel))
		}

		var linkTarget string
		if info.Mode()&os.ModeSymlink != 0 {
			linkTarget, err = os.Readlink(current)
			if err != nil {
				return fmt.Errorf("read symlink %q: %w", current, err)
			}
		} else if !info.IsDir() && !info.Mode().IsRegular() {
			return fmt.Errorf("%w: unsupported file type at %q", ErrCompressUnsupportedInput, current)
		}

		entries = append(entries, newArchiveEntry(name, current, info, linkTarget))
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("collect compress entries: %w", err)
	}
	return entries, nil
}

func newArchiveEntry(name, sourcePath string, info fs.FileInfo, linkTarget string) archiveEntry {
	return archiveEntry{
		name:       name,
		path:       sourcePath,
		info:       info,
		isDir:      info.IsDir(),
		isSymlink:  info.Mode()&os.ModeSymlink != 0,
		linkTarget: linkTarget,
		mode:       info.Mode(),
		modTime:    info.ModTime(),
		size:       info.Size(),
	}
}

func writeCompressedOutput(archivePath, dstAbs string, useGzip bool) (retErr error) {
	dstDir := filepath.Dir(dstAbs)
	if err := os.MkdirAll(dstDir, 0755); err != nil {
		return fmt.Errorf("create destination directory: %w", err)
	}

	tempOut, err := os.CreateTemp(dstDir, ".aphrodite-compress-*.tmp")
	if err != nil {
		return fmt.Errorf("create destination temp file: %w", err)
	}
	tempPath := tempOut.Name()
	success := false
	defer func() {
		if !success {
			_ = os.Remove(tempPath)
		}
	}()

	if err := tempOut.Chmod(0644); err != nil {
		_ = tempOut.Close()
		return fmt.Errorf("set destination permissions: %w", err)
	}

	sourceFile, err := os.Open(archivePath)
	if err != nil {
		_ = tempOut.Close()
		return fmt.Errorf("open temporary archive: %w", err)
	}

	var writeErr error
	if useGzip {
		gzWriter := gzip.NewWriter(tempOut)
		_, copyErr := io.Copy(gzWriter, sourceFile)
		closeGzipErr := gzWriter.Close()
		closeSourceErr := sourceFile.Close()
		writeErr = errors.Join(copyErr, closeGzipErr, closeSourceErr)
	} else {
		_, copyErr := io.Copy(tempOut, sourceFile)
		closeSourceErr := sourceFile.Close()
		writeErr = errors.Join(copyErr, closeSourceErr)
	}
	if writeErr != nil {
		_ = tempOut.Close()
		return fmt.Errorf("write destination file: %w", writeErr)
	}
	if err := tempOut.Close(); err != nil {
		return fmt.Errorf("close destination temp file: %w", err)
	}
	if err := replaceFile(tempPath, dstAbs); err != nil {
		return err
	}
	success = true
	return nil
}

func replaceFile(tempPath, dstPath string) error {
	renameErr := os.Rename(tempPath, dstPath)
	if renameErr == nil {
		return nil
	}
	if _, statErr := os.Stat(dstPath); statErr != nil {
		return fmt.Errorf("move archive to destination: %w", renameErr)
	}
	if removeErr := os.Remove(dstPath); removeErr != nil {
		return fmt.Errorf("replace existing destination: %w", removeErr)
	}
	if retryErr := os.Rename(tempPath, dstPath); retryErr != nil {
		return fmt.Errorf("move archive to destination: %w", retryErr)
	}
	return nil
}

func samePath(a, b string) bool {
	a = filepath.Clean(a)
	b = filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}
