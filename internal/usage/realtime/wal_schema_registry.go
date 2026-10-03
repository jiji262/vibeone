package realtime

import (
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"strings"
)

// knownWALSchemas 列出本进程会写的全部 WAL schema。兄弟判定依赖它:
// 未登记的 schema 会被当成未知版本整文件隔离,所以新增 spool 必须登记。
func knownWALSchemas() []string {
	return []string{captureSchema, fanoutSchema}
}

// siblingSchemaSet 返回「不是本 spool、但属于本进程其他 spool」的 schema 集合(含 state 变体)。
// 命中它说明根目录放错了,应当继续 fail-closed,而不是把对方的数据挪走。
func siblingSchemaSet(expected string) map[string]struct{} {
	base := strings.TrimSuffix(expected, walStateSchema)
	siblings := map[string]struct{}{}
	for _, schema := range knownWALSchemas() {
		if schema == base {
			continue
		}
		siblings[schema] = struct{}{}
		siblings[schema+walStateSchema] = struct{}{}
	}
	return siblings
}

// firstFrameSchema 只解析 offset 0 的首帧并返回它声明的 schema。
// 长度、CRC、JSON 任一不合法时返回 false:那属于坏尾恢复的范畴,不是 schema 问题。
func firstFrameSchema(data []byte) (string, bool) {
	if len(data) < 8 {
		return "", false
	}
	length := int(binary.BigEndian.Uint32(data[:4]))
	if length > maxFramePayload || 4+length+4 > len(data) {
		return "", false
	}
	payload := data[4 : 4+length]
	if crc32.ChecksumIEEE(payload) != binary.BigEndian.Uint32(data[4+length:4+length+4]) {
		return "", false
	}
	var envelope walEnvelope
	if err := json.Unmarshal(payload, &envelope); err != nil {
		return "", false
	}
	return envelope.Schema, envelope.Schema != ""
}
