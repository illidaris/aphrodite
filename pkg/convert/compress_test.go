package convert

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type testArchiveEntry struct {
	data   []byte
	isDir  bool
	isLink bool
	link   string
	mode   fs.FileMode
}

func writeCompressTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatalf("MkdirAll(%q): %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatalf("WriteFile(%q): %v", path, err)
	}
}

func readZIPTestArchive(t *testing.T, data []byte) map[string]testArchiveEntry {
	t.Helper()
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("zip.NewReader(): %v", err)
	}
	entries := make(map[string]testArchiveEntry, len(reader.File))
	for _, file := range reader.File {
		entry := testArchiveEntry{
			isDir:  file.FileInfo().IsDir(),
			mode:   file.Mode(),
			isLink: file.Mode()&os.ModeSymlink != 0,
		}
		if !entry.isDir {
			rc, err := file.Open()
			if err != nil {
				t.Fatalf("open zip entry %q: %v", file.Name, err)
			}
			content, readErr := io.ReadAll(rc)
			closeErr := rc.Close()
			if readErr != nil || closeErr != nil {
				t.Fatalf("read zip entry %q: read=%v close=%v", file.Name, readErr, closeErr)
			}
			if entry.isLink {
				entry.link = string(content)
			} else {
				entry.data = content
			}
		}
		entries[file.Name] = entry
	}
	return entries
}

func readTARTestArchive(t *testing.T, data []byte) map[string]testArchiveEntry {
	t.Helper()
	reader := tar.NewReader(bytes.NewReader(data))
	entries := make(map[string]testArchiveEntry)
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("tar.Next(): %v", err)
		}
		entry := testArchiveEntry{
			isDir:  header.Typeflag == tar.TypeDir,
			isLink: header.Typeflag == tar.TypeSymlink,
			link:   header.Linkname,
			mode:   fs.FileMode(header.Mode),
		}
		if entry.isLink {
			entries[header.Name] = entry
			continue
		}
		if !entry.isDir {
			content, err := io.ReadAll(reader)
			if err != nil {
				t.Fatalf("read tar entry %q: %v", header.Name, err)
			}
			entry.data = content
		}
		entries[header.Name] = entry
	}
	return entries
}

func gunzipTestData(t *testing.T, data []byte) []byte {
	t.Helper()
	reader, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("gzip.NewReader(): %v", err)
	}
	content, readErr := io.ReadAll(reader)
	closeErr := reader.Close()
	if readErr != nil || closeErr != nil {
		t.Fatalf("read gzip: read=%v close=%v", readErr, closeErr)
	}
	return content
}

func isGzipData(data []byte) bool {
	return len(data) >= 2 && data[0] == 0x1F && data[1] == 0x8B
}

func TestCompressStringInputs(t *testing.T) {
	outDir := t.TempDir()

	zipPath := filepath.Join(outDir, "raw.zip")
	if err := Compress("plain string content", zipPath, WithName("hello.txt")); err != nil {
		t.Fatalf("Compress raw string to zip: %v", err)
	}
	zipData, err := os.ReadFile(zipPath)
	if err != nil {
		t.Fatalf("ReadFile(%q): %v", zipPath, err)
	}
	zipEntries := readZIPTestArchive(t, zipData)
	if got := string(zipEntries["hello.txt"].data); got != "plain string content" {
		t.Fatalf("zip content = %q, want %q", got, "plain string content")
	}

	tarPath := filepath.Join(outDir, "bytes.tar")
	input := &CompressInput{Name: "data.bin", Data: []byte{0x00, 0x01, 0x02, 0x03}}
	if err := Compress(input, tarPath); err != nil {
		t.Fatalf("Compress pointer input to tar: %v", err)
	}
	tarData, err := os.ReadFile(tarPath)
	if err != nil {
		t.Fatalf("ReadFile(%q): %v", tarPath, err)
	}
	tarEntries := readTARTestArchive(t, tarData)
	if got := tarEntries["data.bin"].data; !bytes.Equal(got, input.Data) {
		t.Fatalf("tar content = %v, want %v", got, input.Data)
	}
}

func TestCompressFileInputs(t *testing.T) {
	base := t.TempDir()
	sourcePath := filepath.Join(base, "report.txt")
	writeCompressTestFile(t, sourcePath, "report body")
	outDir := t.TempDir()

	zipPath := filepath.Join(outDir, "file.zip")
	if err := Compress(sourcePath, zipPath); err != nil {
		t.Fatalf("Compress file path string: %v", err)
	}
	zipData, err := os.ReadFile(zipPath)
	if err != nil {
		t.Fatalf("ReadFile(%q): %v", zipPath, err)
	}
	if got := string(readZIPTestArchive(t, zipData)["report.txt"].data); got != "report body" {
		t.Fatalf("zip content = %q, want %q", got, "report body")
	}

	tarPath := filepath.Join(outDir, "renamed.tar")
	file, err := os.Open(sourcePath)
	if err != nil {
		t.Fatalf("Open(%q): %v", sourcePath, err)
	}
	defer func() { _ = file.Close() }()
	if err := Compress(file, tarPath, WithName("docs/report-copy.txt")); err != nil {
		t.Fatalf("Compress *os.File with override name: %v", err)
	}
	tarData, err := os.ReadFile(tarPath)
	if err != nil {
		t.Fatalf("ReadFile(%q): %v", tarPath, err)
	}
	tarEntries := readTARTestArchive(t, tarData)
	if got := string(tarEntries["docs/report-copy.txt"].data); got != "report body" {
		t.Fatalf("tar content = %q, want %q", got, "report body")
	}
}

func TestCompressFolderInput(t *testing.T) {
	base := t.TempDir()
	folder := filepath.Join(base, "project")
	writeCompressTestFile(t, filepath.Join(folder, "README.md"), "readme")
	writeCompressTestFile(t, filepath.Join(folder, "nested", "data.txt"), "nested data")
	if err := os.MkdirAll(filepath.Join(folder, "empty"), 0755); err != nil {
		t.Fatalf("MkdirAll(empty): %v", err)
	}

	// 目标文件位于待压缩目录内时，不应把旧目标文件本身打进归档。
	zipPath := filepath.Join(folder, "archive.zip")
	writeCompressTestFile(t, zipPath, "old archive")
	if err := Compress(FolderInput(folder, "backup"), zipPath); err != nil {
		t.Fatalf("Compress folder to zip: %v", err)
	}
	zipData, err := os.ReadFile(zipPath)
	if err != nil {
		t.Fatalf("ReadFile(%q): %v", zipPath, err)
	}
	zipEntries := readZIPTestArchive(t, zipData)
	for _, name := range []string{"backup/", "backup/README.md", "backup/nested/", "backup/nested/data.txt", "backup/empty/"} {
		if _, ok := zipEntries[name]; !ok {
			t.Fatalf("zip is missing entry %q; entries=%v", name, mapKeys(zipEntries))
		}
	}
	if _, ok := zipEntries["backup/archive.zip"]; ok {
		t.Fatal("zip contains destination archive itself")
	}
	if got := string(zipEntries["backup/nested/data.txt"].data); got != "nested data" {
		t.Fatalf("nested content = %q, want %q", got, "nested data")
	}

	tarPath := filepath.Join(t.TempDir(), "folder.tar.gz")
	if err := Compress(folder, tarPath); err != nil {
		t.Fatalf("Compress folder path string to tar.gz: %v", err)
	}
	compressed, err := os.ReadFile(tarPath)
	if err != nil {
		t.Fatalf("ReadFile(%q): %v", tarPath, err)
	}
	if !isGzipData(compressed) {
		t.Fatal("tar.gz output does not start with gzip header")
	}
	tarEntries := readTARTestArchive(t, gunzipTestData(t, compressed))
	for _, name := range []string{"project/", "project/README.md", "project/nested/data.txt", "project/empty/"} {
		if _, ok := tarEntries[name]; !ok {
			t.Fatalf("tar is missing entry %q; entries=%v", name, mapKeys(tarEntries))
		}
	}

}

func TestCompressFormatGzipAndOverride(t *testing.T) {
	outDir := t.TempDir()

	// .zip.gz 自动识别 zip 并额外执行 gzip。
	zipGzPath := filepath.Join(outDir, "data.zip.gz")
	if err := Compress(StringInput("id.txt", "zip then gzip"), zipGzPath); err != nil {
		t.Fatalf("Compress zip.gz: %v", err)
	}
	zipGzBytes, err := os.ReadFile(zipGzPath)
	if err != nil {
		t.Fatalf("ReadFile(%q): %v", zipGzPath, err)
	}
	if !isGzipData(zipGzBytes) {
		t.Fatal("zip.gz output does not start with gzip header")
	}
	zipEntries := readZIPTestArchive(t, gunzipTestData(t, zipGzBytes))
	if got := string(zipEntries["id.txt"].data); got != "zip then gzip" {
		t.Fatalf("zip.gz content = %q, want %q", got, "zip then gzip")
	}

	// WithGzip(false) 显式覆盖 .gz 扩展名，按普通 tar 写入。
	plainGzName := filepath.Join(outDir, "plain.tar.gz")
	if err := Compress(StringInput("id.txt", "plain tar"), plainGzName, WithFormat(CompressTAR), WithGzip(false)); err != nil {
		t.Fatalf("Compress explicit no-gzip: %v", err)
	}
	plainBytes, err := os.ReadFile(plainGzName)
	if err != nil {
		t.Fatalf("ReadFile(%q): %v", plainGzName, err)
	}
	if isGzipData(plainBytes) {
		t.Fatal("explicit WithGzip(false) still produced gzip data")
	}
	if got := string(readTARTestArchive(t, plainBytes)["id.txt"].data); got != "plain tar" {
		t.Fatalf("plain tar content = %q, want %q", got, "plain tar")
	}

	// WithGzip(true) 可覆盖扩展名判断，并对显式格式生效。
	gzTarPath := filepath.Join(outDir, "forced.tar")
	if err := Compress(StringInput("id.txt", "forced gzip"), gzTarPath, WithGzip(true)); err != nil {
		t.Fatalf("Compress forced gzip: %v", err)
	}
	forcedBytes, err := os.ReadFile(gzTarPath)
	if err != nil {
		t.Fatalf("ReadFile(%q): %v", gzTarPath, err)
	}
	if !isGzipData(forcedBytes) {
		t.Fatal("WithGzip(true) output does not start with gzip header")
	}
	if got := string(readTARTestArchive(t, gunzipTestData(t, forcedBytes))["id.txt"].data); got != "forced gzip" {
		t.Fatalf("forced gzip tar content = %q, want %q", got, "forced gzip")
	}

	// WithFormat 优先于扩展名。
	overridePath := filepath.Join(outDir, "archive.bin")
	if err := Compress(StringInput("id.txt", "format override"), overridePath, WithFormat(CompressTAR)); err != nil {
		t.Fatalf("Compress format override: %v", err)
	}
	overrideBytes, err := os.ReadFile(overridePath)
	if err != nil {
		t.Fatalf("ReadFile(%q): %v", overridePath, err)
	}
	if got := string(readTARTestArchive(t, overrideBytes)["id.txt"].data); got != "format override" {
		t.Fatalf("override tar content = %q, want %q", got, "format override")
	}
}

func TestCompressExternalCommands(t *testing.T) {
	t.Run("rar folder with password", func(t *testing.T) {
		base := t.TempDir()
		folder := filepath.Join(base, "docs")
		writeCompressTestFile(t, filepath.Join(folder, "a.txt"), "rar payload")
		out := filepath.Join(t.TempDir(), "backup.rar")

		var gotBinary, gotDir string
		var gotArgs []string
		runner := func(binary, dir string, args []string) error {
			gotBinary, gotDir, gotArgs = binary, dir, append([]string(nil), args...)
			return os.WriteFile(args[len(args)-2], []byte("fake rar archive"), 0600)
		}
		err := Compress(
			FolderInput(folder, ""),
			out,
			WithPassword("p@ss word"),
			WithCompressorPath(os.Args[0]),
			withCommandRunner(runner),
		)
		if err != nil {
			t.Fatalf("Compress rar: %v", err)
		}
		if gotDir != base || gotArgs[len(gotArgs)-1] != "docs" {
			t.Fatalf("rar input = dir:%q arg:%q, want dir:%q arg:%q", gotDir, gotArgs[len(gotArgs)-1], base, "docs")
		}
		for _, want := range []string{"a", "-r", "-y", "-hpp@ss word"} {
			if !containsString(gotArgs, want) {
				t.Fatalf("rar args %v missing %q", gotArgs, want)
			}
		}
		if gotBinary == "" {
			t.Fatal("rar binary path is empty")
		}
		content, err := os.ReadFile(out)
		if err != nil {
			t.Fatalf("ReadFile(%q): %v", out, err)
		}
		if string(content) != "fake rar archive" {
			t.Fatalf("rar output = %q, want fake archive", content)
		}
	})

	t.Run("7z string staging and password", func(t *testing.T) {
		out := filepath.Join(t.TempDir(), "data.7z")
		var storedContent string
		var gotArgs []string
		runner := func(binary, dir string, args []string) error {
			gotArgs = append([]string(nil), args...)
			input := args[len(args)-1]
			content, err := os.ReadFile(filepath.Join(dir, input))
			if err != nil {
				return err
			}
			storedContent = string(content)
			return os.WriteFile(args[len(args)-2], []byte("fake 7z archive"), 0600)
		}
		err := Compress(
			StringInput("secret.txt", "7z payload"),
			out,
			WithPassword("secret"),
			WithCompressorPath(os.Args[0]),
			withCommandRunner(runner),
		)
		if err != nil {
			t.Fatalf("Compress 7z: %v", err)
		}
		if storedContent != "7z payload" {
			t.Fatalf("staged 7z content = %q, want %q", storedContent, "7z payload")
		}
		for _, want := range []string{"a", "-t7z", "-psecret", "-mhe=on"} {
			if !containsString(gotArgs, want) {
				t.Fatalf("7z args %v missing %q", gotArgs, want)
			}
		}
		if gotArgs[len(gotArgs)-1] != "secret.txt" {
			t.Fatalf("7z input arg = %q, want secret.txt", gotArgs[len(gotArgs)-1])
		}
	})

	t.Run("encrypted zip uses AES256 with 7z", func(t *testing.T) {
		out := filepath.Join(t.TempDir(), "data.zip")
		var gotArgs []string
		runner := func(binary, dir string, args []string) error {
			gotArgs = append([]string(nil), args...)
			return os.WriteFile(args[len(args)-2], []byte("fake encrypted zip"), 0600)
		}
		err := Compress(
			StringInput("secret.txt", "zip payload"),
			out,
			WithPassword("secret"),
			WithCompressorPath(os.Args[0]),
			withCommandRunner(runner),
		)
		if err != nil {
			t.Fatalf("Compress encrypted zip: %v", err)
		}
		for _, want := range []string{"a", "-tzip", "-psecret", "-mem=AES256"} {
			if !containsString(gotArgs, want) {
				t.Fatalf("zip args %v missing %q", gotArgs, want)
			}
		}
	})
}

func TestCompress7ZIntegration(t *testing.T) {
	binary, err := findCompressor("7z", "")
	if err != nil {
		t.Skipf("7z executable not available: %v", err)
	}

	out := filepath.Join(t.TempDir(), "secret.7z")
	if err := Compress(StringInput("secret.txt", "top secret"), out, WithPassword("p@ss")); err != nil {
		t.Fatalf("Compress 7z: %v", err)
	}
	run7zTestCommand(t, binary, "t", "-pp@ss", out)
	if err := exec.Command(binary, "t", "-pwrong", out).Run(); err == nil {
		t.Fatal("7z archive opened with wrong password")
	}

	extractDir := t.TempDir()
	run7zTestCommand(t, binary, "x", "-p"+"p@ss", "-o"+extractDir, "-y", out)
	content, err := os.ReadFile(filepath.Join(extractDir, "secret.txt"))
	if err != nil {
		t.Fatalf("read extracted 7z content: %v", err)
	}
	if string(content) != "top secret" {
		t.Fatalf("extracted 7z content = %q, want %q", content, "top secret")
	}
}

func TestCompressEncryptedZIPIntegration(t *testing.T) {
	binary, err := findCompressor("7z", "")
	if err != nil {
		t.Skipf("7z executable not available: %v", err)
	}

	out := filepath.Join(t.TempDir(), "secret.zip")
	if err := Compress(StringInput("secret.txt", "zip secret"), out, WithPassword("zip-pass")); err != nil {
		t.Fatalf("Compress encrypted zip: %v", err)
	}
	run7zTestCommand(t, binary, "t", "-pzip-pass", out)
	if err := exec.Command(binary, "t", "-pwrong", out).Run(); err == nil {
		t.Fatal("encrypted zip opened with wrong password")
	}
}

func TestCompressErrors(t *testing.T) {
	base := t.TempDir()
	sourceFile := filepath.Join(base, "source.txt")
	writeCompressTestFile(t, sourceFile, "data")
	outputDir := t.TempDir()
	missingTool := filepath.Join(base, "missing-tool.exe")

	tests := []struct {
		name     string
		run      func() error
		wantErr  error
		contains string
	}{
		{
			name:     "empty destination",
			run:      func() error { return Compress("data", "  ") },
			contains: "destination path is empty",
		},
		{
			name:    "unsupported input",
			run:     func() error { return Compress(123, filepath.Join(outputDir, "a.zip")) },
			wantErr: ErrCompressUnsupportedInput,
		},
		{
			name:    "nil file input",
			run:     func() error { return Compress((*os.File)(nil), filepath.Join(outputDir, "a.zip")) },
			wantErr: ErrCompressUnsupportedInput,
		},
		{
			name:    "unsupported extension",
			run:     func() error { return Compress("data", filepath.Join(outputDir, "a.unknown")) },
			wantErr: ErrCompressUnsupportedFormat,
		},
		{
			name:    "unsupported format option",
			run:     func() error { return Compress("data", filepath.Join(outputDir, "a.zip"), WithFormat("gzip")) },
			wantErr: ErrCompressUnsupportedFormat,
		},
		{
			name:    "tar password unsupported",
			run:     func() error { return Compress("data", filepath.Join(outputDir, "a.tar"), WithPassword("secret")) },
			wantErr: ErrCompressPasswordUnsupported,
		},
		{
			name: "unsafe archive name",
			run: func() error {
				return Compress(StringInput("../escape.txt", "data"), filepath.Join(outputDir, "a.zip"))
			},
			wantErr: ErrCompressInvalidName,
		},
		{
			name: "path and data conflict",
			run: func() error {
				input := CompressInput{Path: sourceFile, Data: []byte("data")}
				return Compress(input, filepath.Join(outputDir, "a.zip"))
			},
			contains: "cannot set both Path and Data",
		},
		{
			name: "missing source file",
			run: func() error {
				return Compress(FileInput(filepath.Join(base, "missing.txt"), ""), filepath.Join(outputDir, "a.zip"))
			},
			wantErr: os.ErrNotExist,
		},
		{
			name: "destination is source file",
			run: func() error {
				return Compress(FileInput(sourceFile, ""), sourceFile, WithFormat(CompressZIP))
			},
			wantErr: ErrCompressDestinationIsSource,
		},
		{
			name: "destination is directory",
			run: func() error {
				return Compress("data", outputDir, WithFormat(CompressTAR))
			},
			contains: "is a directory",
		},
		{
			name: "rar compressor missing",
			run: func() error {
				return Compress(
					"data",
					filepath.Join(outputDir, "missing.rar"),
					WithCompressorPath(missingTool),
				)
			},
			wantErr: ErrCompressToolNotFound,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.run()
			if err == nil {
				t.Fatal("Compress() error = nil, want non-nil")
			}
			if tt.wantErr != nil && !errors.Is(err, tt.wantErr) {
				t.Fatalf("Compress() error = %v, want errors.Is(%v)", err, tt.wantErr)
			}
			if tt.contains != "" && !strings.Contains(err.Error(), tt.contains) {
				t.Fatalf("Compress() error = %q, want contains %q", err, tt.contains)
			}
		})
	}
}

func TestCleanArchiveName(t *testing.T) {
	valid := map[string]string{
		"a.txt":      "a.txt",
		"dir/a.txt":  "dir/a.txt",
		"dir\\a.txt": "dir/a.txt",
		"./a.txt":    "a.txt",
		"dir/":       "dir",
	}
	for input, want := range valid {
		got, err := cleanArchiveName(input)
		if err != nil || got != want {
			t.Fatalf("cleanArchiveName(%q) = (%q, %v), want (%q, nil)", input, got, err, want)
		}
	}

	for _, input := range []string{"", "../a.txt", "dir/../../a.txt", "/abs.txt", "C:/abs.txt"} {
		if got, err := cleanArchiveName(input); !errors.Is(err, ErrCompressInvalidName) {
			t.Fatalf("cleanArchiveName(%q) = (%q, %v), want ErrCompressInvalidName", input, got, err)
		}
	}
}

func mapKeys[V any](values map[string]V) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	return keys
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func run7zTestCommand(t *testing.T, binary string, args ...string) {
	t.Helper()
	cmd := exec.Command(binary, args...)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("7z %v failed: %v: %s", args, err, strings.TrimSpace(string(output)))
	}
}
