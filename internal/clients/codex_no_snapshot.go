package clients

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strings"

	serverconfig "cursor/internal/backend/server/config"
	"cursor/internal/logger"
)

// restoreCodexWithoutSnapshot 处理 Codex「有接管残留、没有快照条目」(清单丢了、接管中删过数据目录):
// 没有基线可换回,只剥无歧义的我方值——auth.json 里等于占位 key 的 OPENAI_API_KEY(其余字段原样),
// 有模板证据的 config.toml 里我方写入的根键与 [model_providers.custom](name = "VibeOne")。
// 接管时被改写或暂时移走的用户原值无从找回,只能从备份里取。两个文件先都算好再写:读不了或解析
// 不了时一个字节都不写(不像捕获清洗那样清空),错误给出手工出路;写前各备份一份,config 写失败
// 把 auth 回滚,两个文件要么都变、要么都不变。没有要剥的值即 no-op,不写备份。
func restoreCodexWithoutSnapshot() error {
	auth, err := planCodexResidueStrip(codexAuthPath, "codex-auth", stripCodexAuthPlaceholder)
	if err != nil {
		return err
	}
	config, err := planCodexResidueStrip(codexConfigPath, "codex-config", stripCodexConfigResidue)
	if err != nil {
		return err
	}
	if !auth.changed && !config.changed {
		return nil
	}
	backups := strings.Join([]string{backupFile(auth.path, auth.tag), backupFile(config.path, config.tag)}, ",")
	if err := auth.write(); err != nil {
		return err
	}
	if err := config.write(); err != nil {
		return rollbackCodexResidueAuth(auth, err)
	}
	logger.Infof("Codex 没有接管前快照,只移除了 VibeOne 写入的值 auth=%t config=%t backups=%s", auth.changed, config.changed, backups)
	return nil
}

// codexResidueFile 是无快照剥值时的一个受管文件:本次调用开始时的字节与剥值结果。
type codexResidueFile struct {
	path    string
	tag     string
	current []byte
	next    []byte
	changed bool
}

// planCodexResidueStrip 读文件(不存在按空内容)并算出剥值结果;失败时带上手工出路。
func planCodexResidueStrip(path func() (string, error), tag string, strip func([]byte) ([]byte, bool, error)) (codexResidueFile, error) {
	resolved, err := path()
	if err != nil {
		return codexResidueFile{}, err
	}
	file := codexResidueFile{path: resolved, tag: tag}
	file.current, err = readFileNoFollow(resolved)
	if errors.Is(err, os.ErrNotExist) {
		file.current, err = nil, nil
	}
	if err == nil {
		file.next, file.changed, err = strip(file.current)
	}
	if err != nil {
		return codexResidueFile{}, codexResidueManualError(resolved, err)
	}
	return file, nil
}

func (file codexResidueFile) write() error {
	if !file.changed {
		return nil
	}
	return atomicWrite(file.path, file.next)
}

// rollbackCodexResidueAuth 在 config.toml 写失败时把本次改过的 auth.json 回滚到本次调用开始时的字节。
func rollbackCodexResidueAuth(auth codexResidueFile, cause error) error {
	if !auth.changed {
		return cause
	}
	if err := atomicWrite(auth.path, auth.current); err != nil {
		return fmt.Errorf("写入 config.toml 失败,auth.json 回滚亦失败,请从 %s 手工恢复: %w; 回滚错误: %v", backupsDirPath(), cause, err)
	}
	return fmt.Errorf("写入 config.toml 失败,auth.json 已回滚: %w", cause)
}

// stripCodexAuthPlaceholder 只剥等于占位 key 的 OPENAI_API_KEY(与捕获清洗同一判据),tokens 等字段原样;
// 没有占位 key 时逐字节不动——接管期间重新登录写入的凭据属于用户。
func stripCodexAuthPlaceholder(data []byte) ([]byte, bool, error) {
	auth, ok := parseJSONObjectAllowEmpty(data)
	if !ok {
		return nil, false, errors.New("不是合法的 JSON 对象")
	}
	if !isPlaceholderString(auth["OPENAI_API_KEY"]) {
		return data, false, nil
	}
	delete(auth, "OPENAI_API_KEY")
	encoded, err := encodeJSONFile(auth)
	return encoded, err == nil, err
}

// stripCodexConfigResidue 只在有模板证据时剥(单独的 model_provider = "custom"、用户自己的回环地址不算),
// 且必须能严格解析;剥完只剩空白时为空 config,即 Codex 官方默认。
func stripCodexConfigResidue(data []byte) ([]byte, bool, error) {
	if !codexConfigHasTemplateEvidence(string(data)) {
		return data, false, nil
	}
	if _, err := parseCodexDoc(data); err != nil {
		return nil, false, err
	}
	stripped := stripOwnedCodexConfig(data)
	return stripped, !bytes.Equal(stripped, data), nil
}

func codexResidueManualError(path string, cause error) error {
	return fmt.Errorf("%s 读不了或无法解析,且没有接管前的快照可恢复,已中止以防覆盖;请手工删掉 config.toml 里 name = %q 的 "+
		"[model_providers.custom] 表与根部接管写入的 model_provider、model、model_reasoning_effort、disable_response_storage,"+
		"以及 auth.json 里值为 %s 的 OPENAI_API_KEY;接管前的版本若还在,在备份目录 %s: %w",
		path, codexProviderName, serverconfig.RelayPlaceholderKey, backupsDirPath(), cause)
}
