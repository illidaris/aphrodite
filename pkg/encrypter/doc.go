// Package encrypter 提供基于 io.Reader/io.Writer 的流式加解密能力。
//
// # 基本用法
//
// EncryptStream 从 io.Reader 读取明文并写入 io.Writer，DecryptStream 执行反向操作。
// 加密和解密必须使用相同的算法、模式、密钥和附加认证数据。
//
//	secret := []byte("0123456789abcdef")
//	opts := []encrypter.Option{
//		encrypter.WithAESMode(encrypter.CipherModeGCM),
//	}
//	if err := encrypter.EncryptStream(in, out, secret, opts...); err != nil {
//		return err
//	}
//	if err := encrypter.DecryptStream(in, out, secret, opts...); err != nil {
//		return err
//	}
//
// # AES 模式示例
//
// GCM 是认证加密，推荐用于新数据。附加认证数据在解密时必须保持一致：
//
//	opts := []encrypter.Option{
//		encrypter.WithAESMode(encrypter.CipherModeGCM),
//		encrypter.WithChunkSize(64 * 1024),
//		encrypter.WithAdditionalData([]byte("biz-context")),
//	}
//
// CTR：
//
//	opts := []encrypter.Option{
//		encrypter.WithAESMode(encrypter.CipherModeCTR),
//	}
//
// CBC 会自动执行 PKCS#7 填充和去填充：
//
//	opts := []encrypter.Option{
//		encrypter.WithAESMode(encrypter.CipherModeCBC),
//	}
//
// CFB：
//
//	opts := []encrypter.Option{
//		encrypter.WithAESMode(encrypter.CipherModeCFB),
//	}
//
// ECB 会自动执行 PKCS#7 填充和去填充，但仅建议用于兼容历史数据：
//
//	opts := []encrypter.Option{
//		encrypter.WithAESMode(encrypter.CipherModeECB),
//	}
//
// # SM4 模式示例
//
// SM4 密钥长度必须为 16 字节。SM4-GCM：
//
//	opts := []encrypter.Option{
//		encrypter.WithSM4Mode(encrypter.CipherModeGCM),
//		encrypter.WithChunkSize(64 * 1024),
//		encrypter.WithAdditionalData([]byte("biz-context")),
//	}
//
// SM4-CTR：
//
//	opts := []encrypter.Option{
//		encrypter.WithSM4Mode(encrypter.CipherModeCTR),
//	}
//
// SM4-CBC：
//
//	opts := []encrypter.Option{
//		encrypter.WithSM4Mode(encrypter.CipherModeCBC),
//	}
//
// SM4-CFB：
//
//	opts := []encrypter.Option{
//		encrypter.WithSM4Mode(encrypter.CipherModeCFB),
//	}
//
// SM4-ECB：
//
//	opts := []encrypter.Option{
//		encrypter.WithSM4Mode(encrypter.CipherModeECB),
//	}
//
// 也可以使用等价快捷选项：
//
//	encrypter.WithSM4GCM()
//	encrypter.WithSM4CTR()
//	encrypter.WithSM4CBC()
//	encrypter.WithSM4CFB()
//	encrypter.WithSM4ECB()
//
// # 模式选择
//
//   - GCM：认证加密，推荐用于新数据。GCM 会检测错误密钥、密文篡改和截断。
//   - CTR：流式加密，不提供完整性校验。
//   - CFB：流式加密，不提供完整性校验。
//   - CBC：使用 PKCS#7 填充，不提供完整性校验。
//   - ECB：使用 PKCS#7 填充；不会隐藏明文分组特征，仅建议用于兼容场景。
//
// # 参数说明
//
// AES 密钥长度必须为 16、24 或 32 字节；SM4 密钥长度必须为 16 字节。
// 模式常量统一使用 CipherModeGCM、CipherModeCTR 等；AESModeGCM 等旧名称作为兼容别名保留。
// WithChunkSize 仅影响 AEAD/GCM 分块大小，默认 64 KiB。
// CBC 和 ECB 会自动执行 PKCS#7 填充与去填充。
// CTR、CFB、CBC 和 ECB 不提供认证能力，需要完整性保护时应选择 GCM。
package encrypter
