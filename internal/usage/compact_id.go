package usage

import (
	"crypto/sha256"
	"encoding/binary"
	"strconv"
	"strings"
)

// 只由这些字符组成的文本可能被 SQLite 当成数字字面量。
const numberLikeCharacters = "0123456789+-.eE \t\n\v\f\r"

// CompactID 把 sha256 编号折成 63 位十进制指纹:账本每行存 8 字节整数,而不是 71 字节文本。
// 其余编号原样返回,除非它会被整数列改写(前导零、指数、超出 int64 等),那种也换成指纹。
// 对已经折过的编号再折一次不变。百万级编号下两个不同编号撞到一起的概率约千万分之一。
func CompactID(id string) string {
	if isArtifactID(id) {
		prefix, _ := strconv.ParseUint(strings.TrimPrefix(id, "sha256:")[:16], 16, 64)
		return fingerprintText(prefix)
	}
	// SQLite 把文本转成数字时遇到 NUL 就停,后面的内容会丢,所以只看它之前像不像数字。
	head, _, _ := strings.Cut(id, "\x00")
	if head == "" || strings.Trim(head, numberLikeCharacters) != "" || isCanonicalInteger(id) {
		return id
	}
	sum := sha256.Sum256([]byte(id))
	return fingerprintText(binary.BigEndian.Uint64(sum[:]))
}

// IsDerivedID 报告编号是否由原生编号算出来(sha256)。这种请求不必另存原生编号。
func IsDerivedID(id string) bool { return isArtifactID(id) }

// fingerprintText 去掉最低位,保证结果落在 SQLite 的有符号 64 位整数里。
func fingerprintText(prefix uint64) string {
	return strconv.FormatUint(prefix>>1, 10)
}

func isCanonicalInteger(id string) bool {
	value, err := strconv.ParseInt(id, 10, 64)
	return err == nil && strconv.FormatInt(value, 10) == id
}
