package method

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/illidaris/aphrodite/pkg/convert"
	"github.com/illidaris/aphrodite/pkg/encrypter"
	"github.com/illidaris/aphrodite/pkg/exception"
)

func encryptDownloadTestData(t *testing.T, plain []byte, secret string, opts ...encrypter.Option) []byte {
	t.Helper()
	var encrypted bytes.Buffer
	if err := encrypter.EncryptStream(bytes.NewReader(plain), &encrypted, []byte(secret), opts...); err != nil {
		t.Fatalf("EncryptStream(): %v", err)
	}
	return encrypted.Bytes()
}

func gunzipDownloadTestData(t *testing.T, data []byte) []byte {
	t.Helper()
	reader, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("gzip.NewReader(): %v", err)
	}
	plain, readErr := io.ReadAll(reader)
	closeErr := reader.Close()
	if readErr != nil || closeErr != nil {
		t.Fatalf("read gzip: read=%v close=%v", readErr, closeErr)
	}
	return plain
}

func readDownloadZIP(t *testing.T, data []byte) map[string][]byte {
	t.Helper()
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("zip.NewReader(): %v", err)
	}
	entries := make(map[string][]byte, len(reader.File))
	for _, file := range reader.File {
		if file.FileInfo().IsDir() {
			continue
		}
		rc, err := file.Open()
		if err != nil {
			t.Fatalf("open zip entry %q: %v", file.Name, err)
		}
		content, readErr := io.ReadAll(rc)
		closeErr := rc.Close()
		if readErr != nil || closeErr != nil {
			t.Fatalf("read zip entry %q: read=%v close=%v", file.Name, readErr, closeErr)
		}
		entries[file.Name] = content
	}
	return entries
}

func readDownloadTAR(t *testing.T, data []byte) map[string][]byte {
	t.Helper()
	reader := tar.NewReader(bytes.NewReader(data))
	entries := make(map[string][]byte)
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("tar.Next(): %v", err)
		}
		if header.Typeflag != tar.TypeReg && header.Typeflag != tar.TypeRegA {
			continue
		}
		content, err := io.ReadAll(reader)
		if err != nil {
			t.Fatalf("read tar entry %q: %v", header.Name, err)
		}
		entries[header.Name] = content
	}
	return entries
}

func TestDownloadURLDecryptAndCompress(t *testing.T) {
	secret := "0123456789abcdef"
	decryptOpts := []encrypter.Option{
		encrypter.WithAESGCM(),
		encrypter.WithChunkSize(64 * 1024),
		encrypter.WithAdditionalData([]byte("download-test")),
	}
	plaintext := []byte("id,name\n1,alice\n2,bob\n")
	encrypted := encryptDownloadTestData(t, plaintext, secret, decryptOpts...)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer token" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Disposition", `attachment; filename="report.csv"`)
		_, _ = w.Write(encrypted)
	}))
	defer server.Close()

	tmpRoot := t.TempDir()
	data, ex := Download(context.Background(), server.URL+"/download",
		WithDownloadHTTPClient(server.Client()),
		WithDownloadHeader("Authorization", "Bearer token"),
		WithDownloadTmpRoot(tmpRoot),
		WithDownloadDecrypt(secret, decryptOpts...),
		WithDownloadArchiveName("report.zip.gz"),
	)
	if ex != nil {
		t.Fatalf("Download() exception = %v", ex)
	}
	if len(data) == 0 {
		t.Fatal("Download() returned empty bytes")
	}
	if len(data) < 2 || data[0] != 0x1F || data[1] != 0x8B {
		t.Fatal("Download() did not return gzip-compressed zip bytes")
	}

	zipBytes := gunzipDownloadTestData(t, data)
	entries := readDownloadZIP(t, zipBytes)
	got, ok := entries["report.csv"]
	if !ok {
		t.Fatalf("archive entries = %v, want report.csv", mapKeysDownload(entries))
	}
	if !bytes.Equal(got, plaintext) {
		t.Fatalf("decrypted archive content = %q, want %q", got, plaintext)
	}

	leftovers, err := os.ReadDir(tmpRoot)
	if err != nil {
		t.Fatalf("ReadDir(tmpRoot): %v", err)
	}
	if len(leftovers) != 0 {
		t.Fatalf("temporary files were not cleaned: %v", leftovers)
	}
}

func TestDownloadReaderDecryptAndTar(t *testing.T) {
	secret := "0123456789abcdef"
	decryptOpts := []encrypter.Option{encrypter.WithAESGCM()}
	plaintext := []byte("order_id,amount\n1,99.50\n")
	encrypted := encryptDownloadTestData(t, plaintext, secret, decryptOpts...)

	encryptedPath := filepath.Join(t.TempDir(), "encrypted.dat")
	if err := os.WriteFile(encryptedPath, encrypted, 0o600); err != nil {
		t.Fatalf("WriteFile(): %v", err)
	}
	file, err := os.Open(encryptedPath)
	if err != nil {
		t.Fatalf("Open(): %v", err)
	}
	defer func() { _ = file.Close() }()

	data, ex := Download(context.Background(), file,
		WithDownloadName("orders.csv"),
		WithDownloadDecrypt(secret, decryptOpts...),
		WithDownloadArchiveName("orders.tar"),
		WithDownloadCompressOptions(convert.WithName("sales/orders.csv")),
	)
	if ex != nil {
		t.Fatalf("Download() exception = %v", ex)
	}
	entries := readDownloadTAR(t, data)
	got, ok := entries["sales/orders.csv"]
	if !ok {
		t.Fatalf("archive entries = %v, want sales/orders.csv", mapKeysDownload(entries))
	}
	if !bytes.Equal(got, plaintext) {
		t.Fatalf("decrypted archive content = %q, want %q", got, plaintext)
	}
}

func TestDownloadPlainReaderWithoutDecrypt(t *testing.T) {
	plaintext := []byte("plain stream content")
	data, ex := Download(context.Background(), bytes.NewBuffer(plaintext),
		WithDownloadName("plain.txt"),
	)
	if ex != nil {
		t.Fatalf("Download() exception = %v", ex)
	}
	entries := readDownloadZIP(t, data)
	if got := entries["plain.txt"]; !bytes.Equal(got, plaintext) {
		t.Fatalf("zip content = %q, want %q", got, plaintext)
	}
}

func TestDownloadCustomDecryptFuncAndDownloadSource(t *testing.T) {
	var gotSecret string
	decryptFunc := func(src io.Reader, dst io.Writer, secret string) exception.Exception {
		gotSecret = secret
		content, err := io.ReadAll(src)
		if err != nil {
			return exception.ERR_BUSI.Wrap(err)
		}
		_, err = dst.Write(bytes.ToUpper(content))
		if err != nil {
			return exception.ERR_BUSI.Wrap(err)
		}
		return nil
	}
	source := DownloadSource{Reader: bytes.NewReader([]byte("custom decrypt")), Name: "custom.txt"}
	data, ex := Download(context.Background(), source,
		WithDownloadDecryptFunc("secret", decryptFunc),
		WithDownloadArchiveName("custom.zip"),
	)
	if ex != nil {
		t.Fatalf("Download() exception = %v", ex)
	}
	if gotSecret != "secret" {
		t.Fatalf("decrypt secret = %q, want secret", gotSecret)
	}
	entries := readDownloadZIP(t, data)
	if got := string(entries["custom.txt"]); got != "CUSTOM DECRYPT" {
		t.Fatalf("decrypted content = %q, want CUSTOM DECRYPT", got)
	}
}

func TestDownloadMultipleSourcesDecryptAndPackage(t *testing.T) {
	secret := "0123456789abcdef"
	decryptOpts := []encrypter.Option{encrypter.WithAESGCM()}
	files := map[string]string{
		"a.csv": "a content",
		"b.csv": "b content",
		"dup":   "duplicated name content",
	}
	encrypted := make(map[string][]byte, len(files))
	for name, content := range files {
		encrypted[name] = encryptDownloadTestData(t, []byte(content), secret, decryptOpts...)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/a.csv":
			w.Header().Set("Content-Disposition", `attachment; filename="a.csv"`)
			_, _ = w.Write(encrypted["a.csv"])
		case "/b.csv":
			w.Header().Set("Content-Disposition", `attachment; filename="b.csv"`)
			_, _ = w.Write(encrypted["b.csv"])
		case "/duplicate.csv":
			w.Header().Set("Content-Disposition", `attachment; filename="a.csv"`)
			_, _ = w.Write(encrypted["dup"])
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	streamData := encryptDownloadTestData(t, []byte("c stream content"), secret, decryptOpts...)
	data, ex := Download(context.Background(), []DownloadSource{
		{URL: server.URL + "/a.csv"},
		{URL: server.URL + "/b.csv"},
		{URL: server.URL + "/duplicate.csv"},
		{Reader: bytes.NewReader(streamData), Name: "nested/c.csv"},
	},
		WithDownloadHTTPClient(server.Client()),
		WithDownloadDecrypt(secret, decryptOpts...),
		WithDownloadArchiveName("bundle.zip"),
		WithDownloadPackageDir("reports"),
	)
	if ex != nil {
		t.Fatalf("Download() exception = %v", ex)
	}
	entries := readDownloadZIP(t, data)
	want := map[string]string{
		"reports/a.csv":        "a content",
		"reports/a_2.csv":      "duplicated name content",
		"reports/b.csv":        "b content",
		"reports/nested/c.csv": "c stream content",
	}
	if len(entries) != len(want) {
		t.Fatalf("archive entries = %v, want %d entries", mapKeysDownload(entries), len(want))
	}
	for name, content := range want {
		got, ok := entries[name]
		if !ok {
			t.Fatalf("archive missing %q; entries=%v", name, mapKeysDownload(entries))
		}
		if string(got) != content {
			t.Fatalf("archive entry %q = %q, want %q", name, got, content)
		}
	}
}

func TestDownloadMultipleURLsToTarGz(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/one.txt":
			_, _ = w.Write([]byte("first file"))
		case "/two.txt":
			_, _ = w.Write([]byte("second file"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	data, ex := Download(context.Background(), []string{
		server.URL + "/one.txt",
		server.URL + "/two.txt",
	},
		WithDownloadHTTPClient(server.Client()),
		WithDownloadArchiveName("bundle.tar.gz"),
	)
	if ex != nil {
		t.Fatalf("Download() exception = %v", ex)
	}
	if len(data) < 2 || data[0] != 0x1F || data[1] != 0x8B {
		t.Fatal("Download() did not return gzip-compressed tar bytes")
	}
	entries := readDownloadTAR(t, gunzipDownloadTestData(t, data))
	want := map[string]string{
		"bundle/one.txt": "first file",
		"bundle/two.txt": "second file",
	}
	for name, content := range want {
		got, ok := entries[name]
		if !ok {
			t.Fatalf("archive missing %q; entries=%v", name, mapKeysDownload(entries))
		}
		if string(got) != content {
			t.Fatalf("archive entry %q = %q, want %q", name, got, content)
		}
	}
}

func TestDownloadFilesDefaultsAndDuplicateNames(t *testing.T) {
	data, ex := DownloadFiles(context.Background(), []DownloadSource{
		{Reader: bytes.NewReader([]byte("one")), Name: "same.txt"},
		{Reader: bytes.NewReader([]byte("two")), Name: "same.txt"},
	})
	if ex != nil {
		t.Fatalf("DownloadFiles() exception = %v", ex)
	}
	entries := readDownloadZIP(t, data)
	if got := string(entries["download_files/same.txt"]); got != "one" {
		t.Fatalf("first duplicate content = %q, want one", got)
	}
	if got := string(entries["download_files/same_2.txt"]); got != "two" {
		t.Fatalf("second duplicate content = %q, want two", got)
	}
}
func TestDownloadErrors(t *testing.T) {
	encryptedWithCorrectSecret := encryptDownloadTestData(t, []byte("secret payload"), "0123456789abcdef", encrypter.WithAESGCM())
	badRequestServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "server error", http.StatusInternalServerError)
	}))
	defer badRequestServer.Close()

	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()

	tests := []struct {
		name     string
		run      func() ([]byte, exception.Exception)
		wantCode int32
		contains string
	}{
		{
			name:     "nil context",
			run:      func() ([]byte, exception.Exception) { return Download(nil, "https://example.com/a") },
			wantCode: int32(exception.ERR_COMMON_BADPARAM),
		},
		{
			name:     "nil source",
			run:      func() ([]byte, exception.Exception) { return Download(context.Background(), nil) },
			wantCode: int32(exception.ERR_COMMON_BADPARAM),
		},
		{
			name: "typed nil reader",
			run: func() ([]byte, exception.Exception) {
				var reader *bytes.Buffer
				return Download(context.Background(), reader)
			},
			wantCode: int32(exception.ERR_COMMON_BADPARAM),
		}, {
			name: "unsupported source",
			run: func() ([]byte, exception.Exception) {
				return Download(context.Background(), 123)
			},
			wantCode: int32(exception.ERR_COMMON_BADPARAM),
		},
		{
			name: "invalid url scheme",
			run: func() ([]byte, exception.Exception) {
				return Download(context.Background(), "ftp://example.com/a")
			},
			wantCode: int32(exception.ERR_COMMON_BADPARAM),
		},
		{
			name: "source url and reader conflict",
			run: func() ([]byte, exception.Exception) {
				return Download(context.Background(), DownloadSource{
					URL:    "https://example.com/a",
					Reader: bytes.NewReader(nil),
				})
			},
			wantCode: int32(exception.ERR_COMMON_BADPARAM),
		},
		{
			name: "nil http client",
			run: func() ([]byte, exception.Exception) {
				return Download(context.Background(), bytes.NewReader(nil), WithDownloadHTTPClient(nil))
			},
			wantCode: int32(exception.ERR_COMMON_BADPARAM),
		},
		{
			name: "nil custom decrypt func",
			run: func() ([]byte, exception.Exception) {
				return Download(context.Background(), bytes.NewReader(nil), WithDownloadDecryptFunc("secret", nil))
			},
			wantCode: int32(exception.ERR_COMMON_BADPARAM),
		},
		{
			name: "empty decrypt secret",
			run: func() ([]byte, exception.Exception) {
				return Download(context.Background(), bytes.NewReader(nil), WithDownloadDecrypt(""))
			},
			wantCode: int32(exception.ERR_COMMON_BADPARAM),
		},
		{
			name: "http error",
			run: func() ([]byte, exception.Exception) {
				return Download(context.Background(), badRequestServer.URL+"/fail", WithDownloadHTTPClient(badRequestServer.Client()))
			},
			wantCode: int32(exception.ERR_UNRESPONSE),
		},
		{
			name: "canceled context",
			run: func() ([]byte, exception.Exception) {
				return Download(canceledCtx, badRequestServer.URL+"/cancel", WithDownloadHTTPClient(badRequestServer.Client()))
			},
			wantCode: int32(exception.ERR_COMMON_TIMEOUT),
		},
		{
			name: "wrong decrypt secret",
			run: func() ([]byte, exception.Exception) {
				opts := []encrypter.Option{encrypter.WithAESGCM()}
				return Download(context.Background(), bytes.NewReader(encryptedWithCorrectSecret),
					WithDownloadDecrypt("fedcba9876543210", opts...),
				)
			},
			wantCode: int32(exception.ERR_BUSI),
			contains: "解密下载文件失败",
		},
		{
			name: "decrypt panic recovered",
			run: func() ([]byte, exception.Exception) {
				return Download(context.Background(), bytes.NewReader(nil), WithDownloadDecryptFunc("secret", func(io.Reader, io.Writer, string) exception.Exception {
					panic("decrypt boom")
				}))
			},
			wantCode: int32(exception.ERR_BUSI),
			contains: "panic",
		},
		{
			name: "empty download files",
			run: func() ([]byte, exception.Exception) {
				return DownloadFiles(context.Background(), nil)
			},
			wantCode: int32(exception.ERR_COMMON_BADPARAM),
		},
		{
			name: "nil source pointer in slice",
			run: func() ([]byte, exception.Exception) {
				return Download(context.Background(), []*DownloadSource{nil})
			},
			wantCode: int32(exception.ERR_COMMON_BADPARAM),
		},
		{
			name: "empty source in files",
			run: func() ([]byte, exception.Exception) {
				return DownloadFiles(context.Background(), []DownloadSource{{}})
			},
			wantCode: int32(exception.ERR_COMMON_BADPARAM),
		},
		{
			name: "shared name option in multi download",
			run: func() ([]byte, exception.Exception) {
				return Download(context.Background(), []DownloadSource{
					{Reader: bytes.NewReader([]byte("a")), Name: "a.txt"},
					{Reader: bytes.NewReader([]byte("b")), Name: "b.txt"},
				}, WithDownloadName("bundle"))
			},
			wantCode: int32(exception.ERR_COMMON_BADPARAM),
			contains: "DownloadSource.Name",
		}, {
			name: "unsupported archive extension",
			run: func() ([]byte, exception.Exception) {
				return Download(context.Background(), bytes.NewReader([]byte("data")),
					WithDownloadName("a.txt"),
					WithDownloadArchiveName("a.unknown"),
				)
			},
			wantCode: int32(exception.ERR_BUSI),
			contains: "压缩下载文件失败",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data, ex := tt.run()
			if ex == nil {
				t.Fatalf("Download() = (%d bytes, nil), want exception", len(data))
			}
			if ex.Code() != tt.wantCode {
				t.Fatalf("Download() code = %d, want %d; err=%v", ex.Code(), tt.wantCode, ex)
			}
			if tt.contains != "" && !strings.Contains(ex.Error(), tt.contains) {
				t.Fatalf("Download() error = %q, want contains %q", ex.Error(), tt.contains)
			}
		})
	}
}

func TestSanitizeDownloadFileName(t *testing.T) {
	tests := map[string]string{
		`report.csv`:         "report.csv",
		`C:\temp\report.csv`: "report.csv",
		`folder/file.tar.gz`: "file.tar.gz",
		`bad:name?.txt`:      "bad_name_.txt",
		`..`:                 "",
		`.`:                  "",
		`   `:                "",
		"\x00bad":            "",
		`trailing name...`:   "trailing name",
		`中文 报表.csv`:          "中文 报表.csv",
	}
	for input, want := range tests {
		if got := sanitizeDownloadFileName(input); got != want {
			t.Fatalf("sanitizeDownloadFileName(%q) = %q, want %q", input, got, want)
		}
	}
}

func mapKeysDownload[V any](values map[string]V) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	return keys
}
