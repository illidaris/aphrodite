package encrypter

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"testing"

	"github.com/tjfoc/gmsm/sm4"
)

// TestEncryptStream 测试 EncryptStream 函数
func TestEncryptStream(t *testing.T) {
	secret := []byte("0123456789abcdef")
	raw := "test data"

	println("Raw: " + raw)

	enin := bytes.NewBufferString(raw)
	enout := &bytes.Buffer{}
	enerr := EncryptStream(enin, enout, secret)
	if enerr != nil {
		t.Errorf("EncryptStream failed: %v", enerr)
	}
	println("RawEn: " + enout.String())

	dein := bytes.NewBufferString(enout.String())
	deout := &bytes.Buffer{}
	deerr := DecryptStream(dein, deout, secret)
	if deerr != nil {
		t.Errorf("EncryptStream failed: %v", deerr)
	}
	println("RawDe: " + deout.String())

	if deout.String() != raw {
		t.Error("解密失败")
	}
}

// TestEncryptStream 测试 EncryptStream 函数
func TestEncryptStreamSM4(t *testing.T) {
	opts := []Option{
		WithBlockSize(sm4.BlockSize),
		WithCipher(sm4.NewCipher),
		WithEncrypter(cipher.NewCTR),
		WithDecrypter(cipher.NewCTR)}
	secret := []byte("0123456789abcdef")
	raw := "test !@#^&*())_*)_!@#!dataadsdasdasd"
	println("Raw: " + raw)

	enin := bytes.NewBufferString(raw)
	enout := &bytes.Buffer{}
	enerr := EncryptStream(enin, enout, secret, opts...)
	if enerr != nil {
		t.Errorf("EncryptStream failed: %v", enerr)
	}
	println("RawEn: " + base64.StdEncoding.EncodeToString(enout.Bytes()))

	enStr := "if93fMnJBOQENhtyVojPysd8SvuqzmWUDXXSylDL7tOcCwZAKQ+PdBSIQFir4bLJ/rrvRw=="
	bs, _ := base64.StdEncoding.DecodeString(enStr)
	dein := bytes.NewBuffer(bs)
	deout := &bytes.Buffer{}
	deerr := DecryptStream(dein, deout, secret, opts...)
	if deerr != nil {
		t.Errorf("EncryptStream failed: %v", deerr)
	}
	println("RawDe: " + deout.String())

	if deout.String() != raw {
		t.Error("解密失败")
	}
}

// TestEncryptStream 测试 EncryptStream 函数
func TestEncryptStreamVal(t *testing.T) {
	opts := []Option{
		WithCipher(aes.NewCipher),
		WithEncrypter(cipher.NewCTR),
		WithDecrypter(cipher.NewCTR)}
	secret := []byte("0123456789abcdef")
	raw := "test !@#^&*())_*)_!@#!dataadsdasdasd"
	println("Raw: " + raw)

	enin := bytes.NewBufferString(raw)
	enout := &bytes.Buffer{}
	enerr := EncryptStream(enin, enout, secret, opts...)
	if enerr != nil {
		t.Errorf("EncryptStream failed: %v", enerr)
	}
	println("RawEn: " + base64.StdEncoding.EncodeToString(enout.Bytes()))

	enStr := "uEFtesnTRAuywj7FOrAsjH+UNwkJllePLDdkKyVMh7b3MGdzN3hR+SXI9fV7zHntUaI1Pg=="
	bs, _ := base64.StdEncoding.DecodeString(enStr)
	dein := bytes.NewBuffer(bs)
	deout := &bytes.Buffer{}
	deerr := DecryptStream(dein, deout, secret, opts...)
	if deerr != nil {
		t.Errorf("EncryptStream failed: %v", deerr)
	}
	println("RawDe: " + deout.String())

	if deout.String() != raw {
		t.Error("解密失败")
	}
}

func TestEncrypt(t *testing.T) {
	opts := []Option{
		WithCipher(sm4.NewCipher),
		WithEncrypter(cipher.NewCTR),
		WithDecrypter(cipher.NewCTR)}
	secret, _ := base64.StdEncoding.DecodeString("5Ye0OiRelFz7FsZx7SWuBw==")

	raw := "test !@#^&*())_*)_!@#!dataadsdasdasd"
	println("Raw: " + raw)

	enin := bytes.NewBufferString(raw)
	enout := &bytes.Buffer{}

	enerr := EncryptStream(enin, enout, secret, opts...)
	if enerr != nil {
		t.Errorf("EncryptStream failed: %v", enerr)
	}

	res := base64.StdEncoding.EncodeToString(enout.Bytes())
	println("RawEn: " + res)
}

func TestDecrypt(t *testing.T) {
	opts := []Option{
		WithCipher(sm4.NewCipher),
		WithEncrypter(cipher.NewCTR),
		WithDecrypter(cipher.NewCTR)}
	secret, _ := base64.StdEncoding.DecodeString("5Ye0OiRelFz7FsZx7SWuBw==")

	enStr := "hKFoLK1RNdE/t2TUrpS+OmFusRlfDdYFIA0dmEWcbYvMaP0U67joXDkzDAQb9HzZ4buzAw=="
	bs, _ := base64.StdEncoding.DecodeString(enStr)
	dein := bytes.NewBuffer(bs)
	deout := &bytes.Buffer{}
	deerr := DecryptStream(dein, deout, secret, opts...)
	if deerr != nil {
		t.Errorf("EncryptStream failed: %v", deerr)
	}
	println("RawDe: " + deout.String())

	if deout.String() != "test !@#^&*())_*)_!@#!dataadsdasdasd" {
		t.Error("解密失败")
	}
}

func TestEncryptStreamAESGCM(t *testing.T) {
	secret := []byte("0123456789abcdef")
	opts := []Option{
		WithAESGCM(),
		WithChunkSize(64 * 1024),
		WithAdditionalData([]byte("stream-context")),
	}

	tests := []struct {
		name string
		raw  []byte
	}{
		{name: "empty", raw: nil},
		{name: "single chunk", raw: []byte("test data")},
		{name: "multiple chunks", raw: bytes.Repeat([]byte("0123456789abcdef"), 20)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			encrypted := &bytes.Buffer{}
			if err := EncryptStream(bytes.NewReader(tt.raw), encrypted, secret, opts...); err != nil {
				t.Fatalf("EncryptStream() error = %v", err)
			}

			decrypted := &bytes.Buffer{}
			if err := DecryptStream(bytes.NewReader(encrypted.Bytes()), decrypted, secret, opts...); err != nil {
				t.Fatalf("DecryptStream() error = %v", err)
			}
			if !bytes.Equal(decrypted.Bytes(), tt.raw) {
				t.Fatalf("DecryptStream() = %q, want %q", decrypted.Bytes(), tt.raw)
			}
		})
	}
}

func TestEncryptStreamAESGCMRejectsInvalidCiphertext(t *testing.T) {
	secret := []byte("0123456789abcdef")
	raw := []byte("authenticated stream data")
	opts := []Option{WithGCM(), WithChunkSize(8)}

	encrypted := &bytes.Buffer{}
	if err := EncryptStream(bytes.NewReader(raw), encrypted, secret, opts...); err != nil {
		t.Fatalf("EncryptStream() error = %v", err)
	}
	ciphertext := append([]byte(nil), encrypted.Bytes()...)

	t.Run("wrong key", func(t *testing.T) {
		out := &bytes.Buffer{}
		if err := DecryptStream(bytes.NewReader(ciphertext), out, []byte("abcdef0123456789"), opts...); err == nil {
			t.Fatal("DecryptStream() succeeded with the wrong key")
		}
	})

	t.Run("tampered ciphertext", func(t *testing.T) {
		tampered := append([]byte(nil), ciphertext...)
		tampered[len(tampered)-1] ^= 1
		out := &bytes.Buffer{}
		if err := DecryptStream(bytes.NewReader(tampered), out, secret, opts...); err == nil {
			t.Fatal("DecryptStream() succeeded with tampered ciphertext")
		}
	})

	t.Run("truncated stream", func(t *testing.T) {
		truncated := ciphertext[:len(ciphertext)-1]
		out := &bytes.Buffer{}
		if err := DecryptStream(bytes.NewReader(truncated), out, secret, opts...); err == nil {
			t.Fatal("DecryptStream() succeeded with a truncated stream")
		}
	})

	t.Run("wrong additional data", func(t *testing.T) {
		out := &bytes.Buffer{}
		wrongOpts := []Option{WithGCM(), WithChunkSize(8), WithAdditionalData([]byte("wrong"))}
		if err := DecryptStream(bytes.NewReader(ciphertext), out, secret, wrongOpts...); err == nil {
			t.Fatal("DecryptStream() succeeded with mismatched additional data")
		}
	})
}

func TestEncryptStreamGCMViaEncrypterOption(t *testing.T) {
	secret := []byte("0123456789abcdef0123456789abcdef")
	raw := []byte("cipher.NewGCM as an Option")
	opts := []Option{
		WithEncrypter(cipher.NewGCM),
		WithDecrypter(cipher.NewGCM),
	}

	encrypted := &bytes.Buffer{}
	if err := EncryptStream(bytes.NewReader(raw), encrypted, secret, opts...); err != nil {
		t.Fatalf("EncryptStream() error = %v", err)
	}
	decrypted := &bytes.Buffer{}
	if err := DecryptStream(bytes.NewReader(encrypted.Bytes()), decrypted, secret, opts...); err != nil {
		t.Fatalf("DecryptStream() error = %v", err)
	}
	if !bytes.Equal(decrypted.Bytes(), raw) {
		t.Fatalf("DecryptStream() = %q, want %q", decrypted.Bytes(), raw)
	}
}

func TestEncryptStreamAESModes(t *testing.T) {
	secret := []byte("0123456789abcdef")
	modes := []struct {
		name string
		opts []Option
	}{
		{name: "GCM", opts: []Option{WithAESMode(AESModeGCM), WithChunkSize(16)}},
		{name: "CTR", opts: []Option{WithAESMode(AESModeCTR)}},
		{name: "CBC", opts: []Option{WithAESMode(AESModeCBC)}},
		{name: "CFB", opts: []Option{WithAESMode(AESModeCFB)}},
		{name: "ECB", opts: []Option{WithAESMode(AESModeECB)}},
	}

	plaintexts := []struct {
		name string
		raw  []byte
	}{
		{name: "empty", raw: nil},
		{name: "short", raw: []byte("a")},
		{name: "block aligned", raw: []byte("0123456789abcdef")},
		{name: "non block aligned", raw: []byte("stream encryption across block boundaries")},
		{name: "large", raw: bytes.Repeat([]byte("0123456789abcdef"), 200)},
	}

	for _, mode := range modes {
		for _, plaintext := range plaintexts {
			t.Run(mode.name+"/"+plaintext.name, func(t *testing.T) {
				encrypted := &bytes.Buffer{}
				if err := EncryptStream(bytes.NewReader(plaintext.raw), encrypted, secret, mode.opts...); err != nil {
					t.Fatalf("EncryptStream() error = %v", err)
				}
				if len(plaintext.raw) > 0 && bytes.Equal(encrypted.Bytes(), plaintext.raw) {
					t.Fatal("EncryptStream() returned plaintext")
				}

				switch mode.name {
				case "CTR", "CFB":
					wantLen := aes.BlockSize + len(plaintext.raw)
					if encrypted.Len() != wantLen {
						t.Fatalf("ciphertext length = %d, want %d", encrypted.Len(), wantLen)
					}
				case "CBC", "ECB":
					if encrypted.Len()%aes.BlockSize != 0 {
						t.Fatalf("ciphertext length = %d, want a multiple of %d", encrypted.Len(), aes.BlockSize)
					}
				}

				decrypted := &bytes.Buffer{}
				if err := DecryptStream(bytes.NewReader(encrypted.Bytes()), decrypted, secret, mode.opts...); err != nil {
					t.Fatalf("DecryptStream() error = %v", err)
				}
				if !bytes.Equal(decrypted.Bytes(), plaintext.raw) {
					t.Fatalf("DecryptStream() = %q, want %q", decrypted.Bytes(), plaintext.raw)
				}
			})
		}
	}
}

func TestEncryptStreamAESBlockModesRejectInvalidCiphertext(t *testing.T) {
	secret := []byte("0123456789abcdef")
	raw := []byte("block mode ciphertext")
	modes := []struct {
		name string
		opts []Option
	}{
		{name: "CBC", opts: []Option{WithCBC()}},
		{name: "ECB", opts: []Option{WithECB()}},
	}

	for _, mode := range modes {
		t.Run(mode.name, func(t *testing.T) {
			encrypted := &bytes.Buffer{}
			if err := EncryptStream(bytes.NewReader(raw), encrypted, secret, mode.opts...); err != nil {
				t.Fatalf("EncryptStream() error = %v", err)
			}
			ciphertext := encrypted.Bytes()

			for _, tt := range []struct {
				name string
				data []byte
			}{
				{name: "empty", data: nil},
				{name: "truncated", data: ciphertext[:len(ciphertext)-1]},
			} {
				t.Run(tt.name, func(t *testing.T) {
					out := &bytes.Buffer{}
					if err := DecryptStream(bytes.NewReader(tt.data), out, secret, mode.opts...); err == nil {
						t.Fatal("DecryptStream() succeeded with invalid ciphertext")
					}
				})
			}
		})
	}
}

func TestEncryptStreamCBCViaBlockModeOption(t *testing.T) {
	secret := []byte("0123456789abcdef")
	raw := []byte("cipher.NewCBCEncrypter as an Option")
	opts := []Option{
		WithEncrypter(cipher.NewCBCEncrypter),
		WithDecrypter(cipher.NewCBCDecrypter),
	}

	encrypted := &bytes.Buffer{}
	if err := EncryptStream(bytes.NewReader(raw), encrypted, secret, opts...); err != nil {
		t.Fatalf("EncryptStream() error = %v", err)
	}
	decrypted := &bytes.Buffer{}
	if err := DecryptStream(bytes.NewReader(encrypted.Bytes()), decrypted, secret, opts...); err != nil {
		t.Fatalf("DecryptStream() error = %v", err)
	}
	if !bytes.Equal(decrypted.Bytes(), raw) {
		t.Fatalf("DecryptStream() = %q, want %q", decrypted.Bytes(), raw)
	}
}

func TestEncryptStreamSM4Modes(t *testing.T) {
	secret := []byte("0123456789abcdef")
	modes := []struct {
		name string
		opts []Option
	}{
		{name: "GCM", opts: []Option{WithSM4GCM(), WithChunkSize(16)}},
		{name: "CTR", opts: []Option{WithSM4CTR()}},
		{name: "CBC", opts: []Option{WithSM4CBC()}},
		{name: "CFB", opts: []Option{WithSM4CFB()}},
		{name: "ECB", opts: []Option{WithSM4ECB()}},
	}

	plaintexts := []struct {
		name string
		raw  []byte
	}{
		{name: "empty", raw: nil},
		{name: "short", raw: []byte("b")},
		{name: "block aligned", raw: []byte("0123456789abcdef")},
		{name: "non block aligned", raw: []byte("sm4 stream encryption across block boundaries")},
		{name: "large", raw: bytes.Repeat([]byte("0123456789abcdef"), 200)},
	}

	for _, mode := range modes {
		for _, plaintext := range plaintexts {
			t.Run(mode.name+"/"+plaintext.name, func(t *testing.T) {
				encrypted := &bytes.Buffer{}
				if err := EncryptStream(bytes.NewReader(plaintext.raw), encrypted, secret, mode.opts...); err != nil {
					t.Fatalf("EncryptStream() error = %v", err)
				}

				switch mode.name {
				case "CTR", "CFB":
					wantLen := sm4.BlockSize + len(plaintext.raw)
					if encrypted.Len() != wantLen {
						t.Fatalf("ciphertext length = %d, want %d", encrypted.Len(), wantLen)
					}
				case "CBC", "ECB":
					if encrypted.Len()%sm4.BlockSize != 0 {
						t.Fatalf("ciphertext length = %d, want a multiple of %d", encrypted.Len(), sm4.BlockSize)
					}
				}

				decrypted := &bytes.Buffer{}
				if err := DecryptStream(bytes.NewReader(encrypted.Bytes()), decrypted, secret, mode.opts...); err != nil {
					t.Fatalf("DecryptStream() error = %v", err)
				}
				if !bytes.Equal(decrypted.Bytes(), plaintext.raw) {
					t.Fatalf("DecryptStream() = %q, want %q", decrypted.Bytes(), plaintext.raw)
				}
			})
		}
	}
}

func TestEncryptStreamSM4GCMRejectsInvalidCiphertext(t *testing.T) {
	secret := []byte("0123456789abcdef")
	raw := []byte("SM4 authenticated stream data")
	opts := []Option{WithSM4GCM(), WithChunkSize(8)}

	encrypted := &bytes.Buffer{}
	if err := EncryptStream(bytes.NewReader(raw), encrypted, secret, opts...); err != nil {
		t.Fatalf("EncryptStream() error = %v", err)
	}
	ciphertext := append([]byte(nil), encrypted.Bytes()...)

	t.Run("wrong key", func(t *testing.T) {
		out := &bytes.Buffer{}
		if err := DecryptStream(bytes.NewReader(ciphertext), out, []byte("abcdef0123456789"), opts...); err == nil {
			t.Fatal("DecryptStream() succeeded with the wrong key")
		}
	})

	t.Run("tampered ciphertext", func(t *testing.T) {
		tampered := append([]byte(nil), ciphertext...)
		tampered[len(tampered)-1] ^= 1
		out := &bytes.Buffer{}
		if err := DecryptStream(bytes.NewReader(tampered), out, secret, opts...); err == nil {
			t.Fatal("DecryptStream() succeeded with tampered ciphertext")
		}
	})
}
