package runtime

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"

	"cursor/internal/usage/overlay"
	"cursor/internal/usage/realtime"
)

const originalTLSMaterialLimit = 1 << 20

type originalTLSFiles struct {
	ca, cert, key string
}

func loadOriginalTLS(ctx context.Context, files originalTLSFiles) (realtime.TLSSnapshot, error) {
	if (files.cert == "") != (files.key == "") {
		return realtime.TLSSnapshot{}, errors.New("original exporter client certificate and key must both be present")
	}
	ca, err := readOriginalTLSFile(ctx, files.ca, false)
	if err != nil {
		return realtime.TLSSnapshot{}, err
	}
	cert, err := readOriginalTLSFile(ctx, files.cert, false)
	if err != nil {
		return realtime.TLSSnapshot{}, err
	}
	key, err := readOriginalTLSFile(ctx, files.key, true)
	if err != nil {
		return realtime.TLSSnapshot{}, err
	}
	return realtime.TLSSnapshot{CABundle: ca, ClientCert: cert, ClientKey: key}, nil
}

func readOriginalTLSFile(ctx context.Context, path string, ownerOnly bool) ([]byte, error) {
	if path == "" {
		return nil, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !filepath.IsAbs(path) {
		return nil, errors.New("original exporter TLS path must be absolute")
	}
	file, err := openOriginalTLSFile(path)
	if err != nil {
		return nil, errors.New("open original exporter TLS material")
	}
	defer file.Close()
	if err := validateOriginalTLSPermissions(file, ownerOnly); err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > originalTLSMaterialLimit {
		return nil, errors.New("original exporter TLS material is invalid")
	}
	data, err := io.ReadAll(io.LimitReader(file, originalTLSMaterialLimit+1))
	if err != nil || len(data) > originalTLSMaterialLimit {
		return nil, errors.New("read original exporter TLS material")
	}
	return data, nil
}

func validateOriginalTLSPermissions(file *os.File, ownerOnly bool) error {
	if ownerOnly {
		if overlay.ValidateOriginalExporterFileOwnerOnly(file) != nil {
			return errors.New("original exporter TLS material is not owner-only")
		}
		return nil
	}
	if overlay.ValidateOriginalExporterFilePublic(file) != nil {
		return errors.New("original exporter TLS material is publicly writable")
	}
	return nil
}
