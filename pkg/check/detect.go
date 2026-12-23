package check

import (
	"bytes"
	"net/http"
)

var (
	sevenZSig = []byte{0x37, 0x7A, 0xBC, 0xAF, 0x27, 0x1C} // 7z 固定 6 字节签名
)

// FileTypeByDetectContentType detects the content type of the given byte slice.
func FileTypeByDetectContentType(buf []byte) string {
	if len(buf) >= 6 && bytes.Equal(buf[:6], sevenZSig) {
		return "application/x-7z-compressed"
	}
	return http.DetectContentType(buf)
}
