package encrypter

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/tjfoc/gmsm/sm4"
)

const (
	defaultGCMChunkSize = 64 * 1024
	gcmMagic            = "AGCM"
	gcmVersion          = byte(1)
	gcmFinalFlag        = uint32(1 << 31)
	gcmMaxChunkSize     = int(gcmFinalFlag - 1)
	blockBufferSize     = 32 * 1024
)

// CipherMode 表示 EncryptStream 和 DecryptStream 支持的分组密码模式。
type CipherMode string

// AESMode 是 CipherMode 的兼容别名。
type AESMode = CipherMode

// SM4Mode 是 CipherMode 的兼容别名。
type SM4Mode = CipherMode

const (
	CipherModeGCM CipherMode = "GCM"
	CipherModeCTR CipherMode = "CTR"
	CipherModeCBC CipherMode = "CBC"
	CipherModeCFB CipherMode = "CFB"
	CipherModeECB CipherMode = "ECB"
)

// 以下常量保留原有命名，和 CipherMode* 常量完全等价。
const (
	AESModeGCM = CipherModeGCM
	AESModeCTR = CipherModeCTR
	AESModeCBC = CipherModeCBC
	AESModeCFB = CipherModeCFB
	AESModeECB = CipherModeECB
)

// AEADFunc 根据分组密码创建 AEAD。
// cipher.NewGCM 可直接用于该函数类型。
type AEADFunc func(cipher.Block) (cipher.AEAD, error)

// BlockModeFunc 根据分组密码和 IV 创建分组模式。
// cipher.NewCBCEncrypter 和 cipher.NewCBCDecrypter 可直接用于该函数类型。
type BlockModeFunc func(cipher.Block, []byte) cipher.BlockMode

func newOptions(opts ...Option) *options {
	o := &options{
		BlockSize: aes.BlockSize,
		Cipher:    aes.NewCipher,
		Encrypter: cipher.NewCFBEncrypter,
		Decrypter: cipher.NewCFBDecrypter,
		ChunkSize: defaultGCMChunkSize,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(o)
		}
	}
	return o
}

type options struct {
	BlockSize      int                                      // 流式模式和分组模式使用的 IV 长度
	Cipher         func([]byte) (cipher.Block, error)       // 分组密码构造函数
	Encrypter      func(cipher.Block, []byte) cipher.Stream // 流式加密器构造函数
	Decrypter      func(cipher.Block, []byte) cipher.Stream // 流式解密器构造函数
	BlockEncrypter BlockModeFunc                            // 分组模式加密器构造函数
	BlockDecrypter BlockModeFunc                            // 分组模式解密器构造函数
	AEAD           AEADFunc                                 // 非空时启用带认证的分块模式
	ChunkSize      int                                      // AEAD 分块明文大小
	AdditionalData []byte                                   // AEAD 附加认证数据
	err            error
}

// Option 用于配置 EncryptStream 和 DecryptStream。
type Option func(*options)

// WithBlockSize 设置流式模式和 CBC 模式使用的 IV 长度。
func WithBlockSize(v int) Option {
	return func(o *options) {
		if v <= 0 {
			o.err = fmt.Errorf("encrypter: invalid block size %d", v)
			return
		}
		o.BlockSize = v
	}
}

// WithCipher 设置分组密码构造函数。
func WithCipher(cipher func([]byte) (cipher.Block, error)) Option {
	return func(o *options) {
		if cipher == nil {
			o.err = errors.New("encrypter: cipher is nil")
			return
		}
		o.Cipher = cipher
	}
}

// WithEncrypter 设置流式或分组模式加密器，也支持传入 AEAD
// 构造函数，例如 cipher.NewGCM。
func WithEncrypter(encrypter any) Option {
	return func(o *options) {
		switch fn := encrypter.(type) {
		case func(cipher.Block) (cipher.AEAD, error):
			if fn == nil {
				o.err = errors.New("encrypter: encrypter is nil")
				return
			}
			o.AEAD = fn
		case AEADFunc:
			if fn == nil {
				o.err = errors.New("encrypter: encrypter is nil")
				return
			}
			o.AEAD = fn
		case func(cipher.Block, []byte) cipher.Stream:
			if fn == nil {
				o.err = errors.New("encrypter: encrypter is nil")
				return
			}
			o.AEAD = nil
			o.Encrypter = fn
		case func(cipher.Block, []byte) cipher.BlockMode:
			if fn == nil {
				o.err = errors.New("encrypter: encrypter is nil")
				return
			}
			o.AEAD = nil
			o.BlockEncrypter = fn
		default:
			o.err = fmt.Errorf("encrypter: unsupported encrypter type %T", encrypter)
		}
	}
}

// WithDecrypter 设置流式或分组模式解密器，也支持传入 AEAD
// 构造函数，例如 cipher.NewGCM。
func WithDecrypter(decrypter any) Option {
	return func(o *options) {
		switch fn := decrypter.(type) {
		case func(cipher.Block) (cipher.AEAD, error):
			if fn == nil {
				o.err = errors.New("encrypter: decrypter is nil")
				return
			}
			o.AEAD = fn
		case AEADFunc:
			if fn == nil {
				o.err = errors.New("encrypter: decrypter is nil")
				return
			}
			o.AEAD = fn
		case func(cipher.Block, []byte) cipher.Stream:
			if fn == nil {
				o.err = errors.New("encrypter: decrypter is nil")
				return
			}
			o.AEAD = nil
			o.Decrypter = fn
		case func(cipher.Block, []byte) cipher.BlockMode:
			if fn == nil {
				o.err = errors.New("encrypter: decrypter is nil")
				return
			}
			o.AEAD = nil
			o.BlockDecrypter = fn
		default:
			o.err = fmt.Errorf("encrypter: unsupported decrypter type %T", decrypter)
		}
	}
}

// WithBlockEncrypter 设置分组模式加密器。分组模式统一使用 PKCS#7 填充。
func WithBlockEncrypter(v BlockModeFunc) Option {
	return func(o *options) {
		if v == nil {
			o.err = errors.New("encrypter: block encrypter is nil")
			return
		}
		o.AEAD = nil
		o.BlockEncrypter = v
	}
}

// WithBlockDecrypter 设置分组模式解密器。分组模式统一使用 PKCS#7 填充。
func WithBlockDecrypter(v BlockModeFunc) Option {
	return func(o *options) {
		if v == nil {
			o.err = errors.New("encrypter: block decrypter is nil")
			return
		}
		o.AEAD = nil
		o.BlockDecrypter = v
	}
}

// WithAEAD 使用指定构造函数启用带认证的分块加密模式。
func WithAEAD(aead AEADFunc) Option {
	return func(o *options) {
		if aead == nil {
			o.err = errors.New("encrypter: AEAD function is nil")
			return
		}
		o.AEAD = aead
	}
}

// WithGCM 启用 GCM 模式；不传参数时使用 AES-GCM。
func WithGCM(aead ...AEADFunc) Option {
	return func(o *options) {
		resetModes(o)
		o.Cipher = aes.NewCipher
		if len(aead) == 0 || aead[0] == nil {
			o.AEAD = cipher.NewGCM
			return
		}
		o.AEAD = aead[0]
	}
}

// WithAESGCM 启用 AES-GCM 模式。
func WithAESGCM(aead ...AEADFunc) Option {
	return WithGCM(aead...)
}

// WithCTR 启用 AES-CTR 模式。
func WithCTR() Option {
	return func(o *options) {
		resetModes(o)
		o.BlockSize = aes.BlockSize
		o.Cipher = aes.NewCipher
		o.Encrypter = cipher.NewCTR
		o.Decrypter = cipher.NewCTR
	}
}

// WithCFB 启用 AES-CFB 模式。
func WithCFB() Option {
	return func(o *options) {
		resetModes(o)
		o.BlockSize = aes.BlockSize
		o.Cipher = aes.NewCipher
		o.Encrypter = cipher.NewCFBEncrypter
		o.Decrypter = cipher.NewCFBDecrypter
	}
}

// WithCBC 启用带 PKCS#7 填充的 AES-CBC 模式。
func WithCBC() Option {
	return func(o *options) {
		resetModes(o)
		o.BlockSize = aes.BlockSize
		o.Cipher = aes.NewCipher
		o.BlockEncrypter = cipher.NewCBCEncrypter
		o.BlockDecrypter = cipher.NewCBCDecrypter
	}
}

// WithECB 启用带 PKCS#7 填充的 AES-ECB 模式。
// ECB 不会隐藏明文分组特征，仅建议用于兼容历史数据。
func WithECB() Option {
	return func(o *options) {
		resetModes(o)
		o.BlockSize = 0
		o.Cipher = aes.NewCipher
		o.BlockEncrypter = newECBEncrypter
		o.BlockDecrypter = newECBDecrypter
	}
}

// WithAESMode 启用指定的 AES 模式。
func WithAESMode(mode CipherMode) Option {
	return cipherModeOption(aes.NewCipher, aes.BlockSize, mode, "AES")
}

// WithSM4Mode 启用指定的 SM4 模式。
func WithSM4Mode(mode CipherMode) Option {
	return cipherModeOption(sm4.NewCipher, sm4.BlockSize, mode, "SM4")
}

// WithSM4GCM 启用 SM4-GCM 模式。
func WithSM4GCM() Option {
	return WithSM4Mode(CipherModeGCM)
}

// WithSM4CTR 启用 SM4-CTR 模式。
func WithSM4CTR() Option {
	return WithSM4Mode(CipherModeCTR)
}

// WithSM4CBC 启用带 PKCS#7 填充的 SM4-CBC 模式。
func WithSM4CBC() Option {
	return WithSM4Mode(CipherModeCBC)
}

// WithSM4CFB 启用 SM4-CFB 模式。
func WithSM4CFB() Option {
	return WithSM4Mode(CipherModeCFB)
}

// WithSM4ECB 启用带 PKCS#7 填充的 SM4-ECB 模式。
// ECB 不会隐藏明文分组特征，仅建议用于兼容历史数据。
func WithSM4ECB() Option {
	return WithSM4Mode(CipherModeECB)
}

func cipherModeOption(cipherCtor func([]byte) (cipher.Block, error), blockSize int, mode CipherMode, cipherName string) Option {
	return func(o *options) {
		normalized := normalizeCipherMode(mode)
		switch normalized {
		case string(CipherModeGCM):
			resetModes(o)
			o.Cipher = cipherCtor
			o.BlockSize = blockSize
			o.AEAD = cipher.NewGCM
		case string(CipherModeCTR):
			resetModes(o)
			o.Cipher = cipherCtor
			o.BlockSize = blockSize
			o.Encrypter = cipher.NewCTR
			o.Decrypter = cipher.NewCTR
		case string(CipherModeCBC):
			resetModes(o)
			o.Cipher = cipherCtor
			o.BlockSize = blockSize
			o.BlockEncrypter = cipher.NewCBCEncrypter
			o.BlockDecrypter = cipher.NewCBCDecrypter
		case string(CipherModeCFB):
			resetModes(o)
			o.Cipher = cipherCtor
			o.BlockSize = blockSize
			o.Encrypter = cipher.NewCFBEncrypter
			o.Decrypter = cipher.NewCFBDecrypter
		case string(CipherModeECB):
			resetModes(o)
			o.Cipher = cipherCtor
			o.BlockSize = 0
			o.BlockEncrypter = newECBEncrypter
			o.BlockDecrypter = newECBDecrypter
		default:
			o.err = fmt.Errorf("encrypter: unsupported %s mode %q", cipherName, mode)
		}
	}
}

func normalizeCipherMode(mode CipherMode) string {
	normalized := strings.ToUpper(strings.TrimSpace(string(mode)))
	normalized = strings.TrimPrefix(normalized, "AES")
	normalized = strings.TrimPrefix(normalized, "SM4")
	return strings.NewReplacer("-", "", "_", "").Replace(normalized)
}

// WithMode 是 WithAESMode 的别名。
func WithMode(mode CipherMode) Option {
	return WithAESMode(mode)
}

// WithChunkSize 设置 AEAD 每个分块的明文大小。
func WithChunkSize(v int) Option {
	return func(o *options) {
		if v <= 0 || v > gcmMaxChunkSize {
			o.err = fmt.Errorf("encrypter: invalid AEAD chunk size %d", v)
			return
		}
		o.ChunkSize = v
	}
}

// WithAdditionalData 设置 AEAD 附加认证数据。
// 加密和解密必须使用相同的附加认证数据。
func WithAdditionalData(v []byte) Option {
	return func(o *options) {
		o.AdditionalData = append([]byte(nil), v...)
	}
}

// EncryptStream 从 in 读取数据，加密后写入 out。
func EncryptStream(in io.Reader, out io.Writer, secret []byte, opts ...Option) error {
	if in == nil {
		return errors.New("encrypter: input is nil")
	}
	if out == nil {
		return errors.New("encrypter: output is nil")
	}

	o := newOptions(opts...)
	if o.err != nil {
		return o.err
	}
	block, err := o.Cipher(secret)
	if err != nil {
		return err
	}
	if o.AEAD != nil {
		aead, err := o.AEAD(block)
		if err != nil {
			return err
		}
		if aead == nil {
			return errors.New("encrypter: AEAD is nil")
		}
		return encryptAEADStream(in, out, aead, o)
	}
	if o.BlockEncrypter != nil {
		return encryptBlockModeStream(in, out, block, o)
	}

	iv := make([]byte, o.BlockSize)
	if _, err := io.ReadFull(rand.Reader, iv); err != nil {
		return err
	}
	if err := writeAll(out, iv); err != nil {
		return err
	}
	if o.Encrypter == nil {
		return errors.New("encrypter: encryption stream is nil")
	}
	stream := o.Encrypter(block, iv)
	if stream == nil {
		return errors.New("encrypter: encryption stream is nil")
	}
	_, err = io.Copy(cipher.StreamWriter{S: stream, W: out}, in)
	return err
}

// DecryptStream 从 in 读取密文，解密后写入 out。
func DecryptStream(in io.Reader, out io.Writer, secret []byte, opts ...Option) error {
	if in == nil {
		return errors.New("encrypter: input is nil")
	}
	if out == nil {
		return errors.New("encrypter: output is nil")
	}

	o := newOptions(opts...)
	if o.err != nil {
		return o.err
	}
	block, err := o.Cipher(secret)
	if err != nil {
		return err
	}
	if o.AEAD != nil {
		aead, err := o.AEAD(block)
		if err != nil {
			return err
		}
		if aead == nil {
			return errors.New("encrypter: AEAD is nil")
		}
		return decryptAEADStream(in, out, aead, o)
	}
	if o.BlockDecrypter != nil {
		return decryptBlockModeStream(in, out, block, o)
	}

	iv := make([]byte, o.BlockSize)
	if _, err := io.ReadFull(in, iv); err != nil {
		return err
	}
	if o.Decrypter == nil {
		return errors.New("encrypter: decryption stream is nil")
	}
	stream := o.Decrypter(block, iv)
	if stream == nil {
		return errors.New("encrypter: decryption stream is nil")
	}
	_, err = io.Copy(out, cipher.StreamReader{S: stream, R: in})
	return err
}

func resetModes(o *options) {
	o.Encrypter = nil
	o.Decrypter = nil
	o.BlockEncrypter = nil
	o.BlockDecrypter = nil
	o.AEAD = nil
}

func encryptBlockModeStream(in io.Reader, out io.Writer, block cipher.Block, o *options) error {
	blockSize := block.BlockSize()
	if blockSize <= 0 || blockSize > 255 {
		return fmt.Errorf("encrypter: invalid cipher block size %d", blockSize)
	}
	if o.BlockSize != 0 && o.BlockSize != blockSize {
		return fmt.Errorf("encrypter: IV size %d does not match block size %d", o.BlockSize, blockSize)
	}

	var iv []byte
	if o.BlockSize > 0 {
		iv = make([]byte, o.BlockSize)
		if _, err := io.ReadFull(rand.Reader, iv); err != nil {
			return err
		}
		if err := writeAll(out, iv); err != nil {
			return err
		}
	}

	mode := o.BlockEncrypter(block, iv)
	if mode == nil {
		return errors.New("encrypter: encryption block mode is nil")
	}
	if mode.BlockSize() != blockSize {
		return fmt.Errorf("encrypter: incompatible block mode size %d", mode.BlockSize())
	}

	buffer := make([]byte, blockBufferSize)
	pending := make([]byte, 0, blockSize)
	for {
		n, err := in.Read(buffer)
		if n > 0 {
			pending = append(pending, buffer[:n]...)
			full := len(pending) / blockSize * blockSize
			if full > 0 {
				encrypted := make([]byte, full)
				mode.CryptBlocks(encrypted, pending[:full])
				if writeErr := writeAll(out, encrypted); writeErr != nil {
					return writeErr
				}
				pending = pending[full:]
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
	}

	padded := pkcs7Pad(pending, blockSize)
	encrypted := make([]byte, len(padded))
	mode.CryptBlocks(encrypted, padded)
	return writeAll(out, encrypted)
}

func decryptBlockModeStream(in io.Reader, out io.Writer, block cipher.Block, o *options) error {
	blockSize := block.BlockSize()
	if blockSize <= 0 || blockSize > 255 {
		return fmt.Errorf("encrypter: invalid cipher block size %d", blockSize)
	}
	if o.BlockSize != 0 && o.BlockSize != blockSize {
		return fmt.Errorf("encrypter: IV size %d does not match block size %d", o.BlockSize, blockSize)
	}

	var iv []byte
	if o.BlockSize > 0 {
		iv = make([]byte, o.BlockSize)
		if _, err := io.ReadFull(in, iv); err != nil {
			return err
		}
	}

	mode := o.BlockDecrypter(block, iv)
	if mode == nil {
		return errors.New("encrypter: decryption block mode is nil")
	}
	if mode.BlockSize() != blockSize {
		return fmt.Errorf("encrypter: incompatible block mode size %d", mode.BlockSize())
	}

	buffer := make([]byte, blockBufferSize)
	pending := make([]byte, 0, blockSize)
	for {
		n, err := in.Read(buffer)
		if n > 0 {
			pending = append(pending, buffer[:n]...)
			fullBlocks := len(pending) / blockSize
			if fullBlocks > 1 {
				processLen := (fullBlocks - 1) * blockSize
				plain := make([]byte, processLen)
				mode.CryptBlocks(plain, pending[:processLen])
				if writeErr := writeAll(out, plain); writeErr != nil {
					return writeErr
				}
				pending = pending[processLen:]
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
	}

	if len(pending) == 0 || len(pending)%blockSize != 0 {
		return errors.New("encrypter: invalid block ciphertext length")
	}
	plain := make([]byte, len(pending))
	mode.CryptBlocks(plain, pending)
	plain, err := pkcs7Unpad(plain, blockSize)
	if err != nil {
		return err
	}
	return writeAll(out, plain)
}

func pkcs7Pad(data []byte, blockSize int) []byte {
	padding := blockSize - len(data)%blockSize
	padded := make([]byte, len(data)+padding)
	copy(padded, data)
	for i := len(data); i < len(padded); i++ {
		padded[i] = byte(padding)
	}
	return padded
}

func pkcs7Unpad(data []byte, blockSize int) ([]byte, error) {
	if len(data) == 0 || len(data)%blockSize != 0 {
		return nil, errors.New("encrypter: invalid PKCS#7 input length")
	}
	padding := int(data[len(data)-1])
	if padding == 0 || padding > blockSize || padding > len(data) {
		return nil, errors.New("encrypter: invalid PKCS#7 padding")
	}
	for _, v := range data[len(data)-padding:] {
		if int(v) != padding {
			return nil, errors.New("encrypter: invalid PKCS#7 padding")
		}
	}
	return data[:len(data)-padding], nil
}

type ecbBlockMode struct {
	block   cipher.Block
	decrypt bool
}

func newECBEncrypter(block cipher.Block, _ []byte) cipher.BlockMode {
	return &ecbBlockMode{block: block}
}

func newECBDecrypter(block cipher.Block, _ []byte) cipher.BlockMode {
	return &ecbBlockMode{block: block, decrypt: true}
}

func (m *ecbBlockMode) BlockSize() int {
	return m.block.BlockSize()
}

func (m *ecbBlockMode) CryptBlocks(dst, src []byte) {
	blockSize := m.block.BlockSize()
	if len(src)%blockSize != 0 {
		panic("encrypter: input not full blocks")
	}
	if len(dst) < len(src) {
		panic("encrypter: output smaller than input")
	}
	if len(src) == 0 {
		return
	}

	input := src
	if &dst[0] != &src[0] {
		input = append([]byte(nil), src...)
	}
	for i := 0; i < len(input); i += blockSize {
		if m.decrypt {
			m.block.Decrypt(dst[i:i+blockSize], input[i:i+blockSize])
		} else {
			m.block.Encrypt(dst[i:i+blockSize], input[i:i+blockSize])
		}
	}
}

func encryptAEADStream(in io.Reader, out io.Writer, aead cipher.AEAD, o *options) error {
	if aead.NonceSize() < 8 {
		return fmt.Errorf("encrypter: AEAD nonce size %d is less than 8", aead.NonceSize())
	}

	baseNonce := make([]byte, aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, baseNonce); err != nil {
		return err
	}
	header := make([]byte, 0, len(gcmMagic)+1+len(baseNonce))
	header = append(header, gcmMagic...)
	header = append(header, gcmVersion)
	header = append(header, baseNonce...)
	if err := writeAll(out, header); err != nil {
		return err
	}

	chunk := make([]byte, o.ChunkSize)
	var counter uint64
	for {
		n, err := io.ReadFull(in, chunk)
		if n > 0 {
			if err := writeAEADFrame(out, aead, baseNonce, counter, chunk[:n], false, o.AdditionalData); err != nil {
				return err
			}
			if err := nextAEADCounter(&counter); err != nil {
				return err
			}
		}

		switch err {
		case nil:
			continue
		case io.EOF, io.ErrUnexpectedEOF:
			// 带认证的空结束帧用于让解密端识别密文是否被截断。
			return writeAEADFrame(out, aead, baseNonce, counter, nil, true, o.AdditionalData)
		default:
			return err
		}
	}
}

func decryptAEADStream(in io.Reader, out io.Writer, aead cipher.AEAD, o *options) error {
	if aead.NonceSize() < 8 {
		return fmt.Errorf("encrypter: AEAD nonce size %d is less than 8", aead.NonceSize())
	}

	header := make([]byte, len(gcmMagic)+1+aead.NonceSize())
	if _, err := io.ReadFull(in, header); err != nil {
		return err
	}
	if string(header[:len(gcmMagic)]) != gcmMagic {
		return errors.New("encrypter: invalid AEAD stream header")
	}
	if header[len(gcmMagic)] != gcmVersion {
		return fmt.Errorf("encrypter: unsupported AEAD stream version %d", header[len(gcmMagic)])
	}
	baseNonce := header[len(gcmMagic)+1:]

	var counter uint64
	for {
		var frameHeader [4]byte
		if _, err := io.ReadFull(in, frameHeader[:]); err != nil {
			if err == io.EOF {
				return io.ErrUnexpectedEOF
			}
			return err
		}
		encodedLength := binary.BigEndian.Uint32(frameHeader[:])
		final := encodedLength&gcmFinalFlag != 0
		length := encodedLength &^ gcmFinalFlag
		if uint64(length) > uint64(o.ChunkSize) {
			return fmt.Errorf("encrypter: AEAD frame size %d exceeds limit %d", length, o.ChunkSize)
		}

		sealed := make([]byte, int(length)+aead.Overhead())
		if _, err := io.ReadFull(in, sealed); err != nil {
			return err
		}
		nonce := aeadNonce(baseNonce, counter)
		plaintext, err := aead.Open(nil, nonce, sealed, aeadAdditionalData(o.AdditionalData, frameHeader[:], counter))
		if err != nil {
			return fmt.Errorf("encrypter: AEAD authentication failed: %w", err)
		}
		if err := writeAll(out, plaintext); err != nil {
			return err
		}
		if final {
			return nil
		}
		if err := nextAEADCounter(&counter); err != nil {
			return err
		}
	}
}

func writeAEADFrame(out io.Writer, aead cipher.AEAD, baseNonce []byte, counter uint64, plaintext []byte, final bool, additionalData []byte) error {
	length := uint32(len(plaintext))
	if length > uint32(gcmMaxChunkSize) {
		return fmt.Errorf("encrypter: AEAD frame size %d exceeds limit %d", length, gcmMaxChunkSize)
	}
	if final {
		length |= gcmFinalFlag
	}

	var frameHeader [4]byte
	binary.BigEndian.PutUint32(frameHeader[:], length)
	nonce := aeadNonce(baseNonce, counter)
	sealed := aead.Seal(nil, nonce, plaintext, aeadAdditionalData(additionalData, frameHeader[:], counter))
	if err := writeAll(out, frameHeader[:]); err != nil {
		return err
	}
	return writeAll(out, sealed)
}

func aeadNonce(baseNonce []byte, counter uint64) []byte {
	nonce := append([]byte(nil), baseNonce...)
	for i := 0; i < 8; i++ {
		nonce[len(nonce)-1-i] ^= byte(counter >> (8 * i))
	}
	return nonce
}

func aeadAdditionalData(additionalData, frameHeader []byte, counter uint64) []byte {
	var counterBytes [8]byte
	binary.BigEndian.PutUint64(counterBytes[:], counter)

	aad := make([]byte, 0, len(gcmMagic)+1+len(frameHeader)+len(counterBytes)+len(additionalData))
	aad = append(aad, gcmMagic...)
	aad = append(aad, gcmVersion)
	aad = append(aad, frameHeader...)
	aad = append(aad, counterBytes[:]...)
	aad = append(aad, additionalData...)
	return aad
}

func nextAEADCounter(counter *uint64) error {
	if *counter == ^uint64(0) {
		return errors.New("encrypter: AEAD chunk counter exhausted")
	}
	(*counter)++
	return nil
}

func writeAll(w io.Writer, p []byte) error {
	for len(p) > 0 {
		n, err := w.Write(p)
		if err != nil {
			return err
		}
		if n <= 0 {
			return io.ErrShortWrite
		}
		p = p[n:]
	}
	return nil
}
