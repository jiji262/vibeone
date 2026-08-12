package legacy

import (
	"context"
	"io"
	"os"

	"cursor/internal/usage"
	collectorpkg "cursor/internal/usage/collector"
)

func inspectSource(ctx context.Context, path string) (collectorpkg.FileFingerprint, sourceSnapshot, error) {
	file, err := openVerified(path)
	if err != nil {
		return collectorpkg.FileFingerprint{}, sourceSnapshot{}, err
	}
	defer file.Close()
	return inspectOpened(ctx, file, path)
}

func inspectOpened(ctx context.Context, file *os.File, path string) (collectorpkg.FileFingerprint, sourceSnapshot, error) {
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return collectorpkg.FileFingerprint{}, sourceSnapshot{}, errUnsafeFile
	}
	fileID, err := openedFileIdentity(file)
	if err != nil {
		return collectorpkg.FileFingerprint{}, sourceSnapshot{}, err
	}
	head, tail, err := fingerprintContent(ctx, file, info.Size())
	if err != nil || !matchesInfoAfter(file, info) {
		return collectorpkg.FileFingerprint{}, sourceSnapshot{}, errSourceChanged
	}
	fingerprint := collectorpkg.FileFingerprint{Path: path, Size: info.Size(), ModifiedAt: info.ModTime().UTC(), HeadSHA256: head, TailSHA256: tail, ParserVersion: parserVersion}
	if info.Size() > maxLegacyUsageBytes {
		return fingerprint, sourceSnapshot{fileID: fileID}, nil
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return collectorpkg.FileFingerprint{}, sourceSnapshot{}, err
	}
	body, err := readBounded(ctx, file, info.Size())
	if err != nil || !matchesInfoAfter(file, info) || int64(len(body)) != info.Size() {
		return collectorpkg.FileFingerprint{}, sourceSnapshot{}, errSourceChanged
	}
	return fingerprint, sourceSnapshot{hash: usage.ComputeArtifactID(body), fileID: fileID}, nil
}

func fingerprintContent(ctx context.Context, file *os.File, size int64) (string, string, error) {
	if err := ctx.Err(); err != nil {
		return "", "", err
	}
	window := size
	if window > 64*1024 {
		window = 64 * 1024
	}
	head := make([]byte, window)
	if err := readAtExact(file, head, 0); err != nil {
		return "", "", err
	}
	tail := make([]byte, window)
	if err := readAtExact(file, tail, size-window); err != nil {
		return "", "", err
	}
	return sha256Hex(head), sha256Hex(tail), nil
}

func readAtExact(file *os.File, body []byte, offset int64) error {
	count, err := file.ReadAt(body, offset)
	if err != nil && err != io.EOF {
		return err
	}
	if count != len(body) {
		return io.ErrUnexpectedEOF
	}
	return nil
}

func readCandidate(ctx context.Context, candidate collectorpkg.Candidate) ([]byte, os.FileInfo, string, error) {
	if candidate.Size > maxLegacyUsageBytes {
		return nil, nil, "", errSourceTooLarge
	}
	file, err := openVerified(candidate.Path)
	if err != nil {
		return nil, nil, "", err
	}
	defer file.Close()
	fileID, err := openedFileIdentity(file)
	if err != nil {
		return nil, nil, "", err
	}
	info, err := file.Stat()
	if err != nil || !matchesCandidate(info, candidate) {
		return nil, nil, "", errSourceChanged
	}
	body, err := readBounded(ctx, file, candidate.Size)
	if err != nil {
		return nil, nil, "", err
	}
	if int64(len(body)) != candidate.Size || !matchesCandidateAfter(file, candidate) || !matchesFingerprint(body, candidate.Fingerprint) {
		return nil, nil, "", errSourceChanged
	}
	return body, info, fileID, nil
}

func readBounded(ctx context.Context, file *os.File, size int64) ([]byte, error) {
	reader := &io.LimitedReader{R: file, N: size + 1}
	body := make([]byte, 0, size)
	buffer := make([]byte, 32*1024)
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		count, err := reader.Read(buffer)
		body = append(body, buffer[:count]...)
		if int64(len(body)) > size {
			return nil, errSourceChanged
		}
		if err == io.EOF {
			return body, nil
		}
		if err != nil {
			return nil, err
		}
	}
}

func matchesCandidate(info os.FileInfo, candidate collectorpkg.Candidate) bool {
	return info.Mode().IsRegular() && info.Size() == candidate.Size && info.ModTime().UTC().Equal(candidate.ModifiedAt.UTC())
}

func matchesCandidateAfter(file *os.File, candidate collectorpkg.Candidate) bool {
	info, err := file.Stat()
	return err == nil && matchesCandidate(info, candidate)
}

func matchesInfoAfter(file *os.File, before os.FileInfo) bool {
	after, err := file.Stat()
	return err == nil && after.Size() == before.Size() && after.ModTime().UTC().Equal(before.ModTime().UTC())
}

func matchesFingerprint(body []byte, fingerprint collectorpkg.FileFingerprint) bool {
	size := len(body)
	window := size
	if window > 64*1024 {
		window = 64 * 1024
	}
	return sha256Hex(body[:window]) == fingerprint.HeadSHA256 && sha256Hex(body[size-window:]) == fingerprint.TailSHA256
}
