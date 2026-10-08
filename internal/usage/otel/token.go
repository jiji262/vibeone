package otel

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"

	"cursor/internal/appdata"
)

const (
	localTokenEncodedBytes = 43
	localTokenRelativePath = "otel.token"
)

// LoadOrCreateLocalToken returns the stable owner-only token for the local OTLP receiver.
func LoadOrCreateLocalToken() (string, error) {
	token, err := readLocalToken()
	if err == nil {
		return token, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	return createLocalToken()
}

// ReadLocalToken 只读已有的本机 OTLP 主令牌;不存在时返回 fs.ErrNotExist,绝不创建(诊断信息脱敏用)。
func ReadLocalToken() (string, error) {
	return readLocalToken()
}

func readLocalToken() (string, error) {
	file, err := appdata.SecureOpenFile(localTokenRelativePath, os.O_RDONLY, appdata.UsageFileMode())
	if err != nil {
		return "", err
	}
	defer file.Close()
	return readExactLocalToken(file)
}

func createLocalToken() (string, error) {
	token, err := GenerateLocalToken()
	if err != nil {
		return "", err
	}
	file, temporary, err := appdata.SecureCreateTemp(".", "otel-token")
	if err != nil {
		return "", err
	}
	defer removeLocalTokenTemp(file, temporary)
	if _, err := file.WriteString(token); err != nil {
		return "", fmt.Errorf("write local OTLP token: %w", err)
	}
	if err := file.Sync(); err != nil {
		return "", fmt.Errorf("sync local OTLP token: %w", err)
	}
	if err := file.Close(); err != nil {
		return "", err
	}
	if err := appdata.PublishUsageAtomicNoReplace(temporary, localTokenRelativePath); err == nil {
		return token, nil
	} else if !errors.Is(err, fs.ErrExist) {
		return "", err
	}
	return readLocalToken()
}

func removeLocalTokenTemp(file *os.File, temporary string) {
	_ = file.Close()
	_ = appdata.SecureRemove(temporary)
}

func readExactLocalToken(reader io.Reader) (string, error) {
	data := make([]byte, localTokenEncodedBytes)
	if _, err := io.ReadFull(reader, data); err != nil {
		return "", fmt.Errorf("read local OTLP token: %w", err)
	}
	var extra [1]byte
	count, err := reader.Read(extra[:])
	if count != 0 || !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("local OTLP token must end after %d bytes", localTokenEncodedBytes)
	}
	return validateLocalToken(string(data))
}

func validateLocalToken(value string) (string, error) {
	if len(value) != localTokenEncodedBytes {
		return "", errors.New("local OTLP token is invalid")
	}
	decoded, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil || len(decoded) != localTokenBytes || base64.RawURLEncoding.EncodeToString(decoded) != value {
		return "", errors.New("local OTLP token is invalid")
	}
	return value, nil
}
