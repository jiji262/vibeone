package claude

import (
	"context"
	"fmt"
	"os"
	"time"
)

type prefixExpectation struct {
	path   string
	opened openedExpectation
	digest string
}

func verifyOpenedPrefix(ctx context.Context, file *os.File, expected prefixExpectation) error {
	before, err := readPrefixState(file)
	if err != nil {
		return err
	}
	if err := validatePrefixState(before, expected.opened); err != nil {
		return err
	}
	if prefixStateStable(before, expected.opened) {
		return verifyPrefixPath(ctx, expected)
	}
	digest, err := hashFilePrefix(ctx, file, expected.opened.size)
	if err != nil {
		return err
	}
	if digestID(digest) != expected.digest {
		return fmt.Errorf("Claude candidate content changed in frozen prefix")
	}
	after, err := readPrefixState(file)
	if err != nil {
		return err
	}
	if err := validatePrefixState(after, expected.opened); err != nil {
		return err
	}
	return verifyPrefixPath(ctx, expected)
}

type prefixFileState struct {
	identity   string
	size       int64
	modifiedAt time.Time
	stamp      string
}

func readPrefixState(file *os.File) (prefixFileState, error) {
	identity, err := openedFileIdentity(file)
	if err != nil {
		return prefixFileState{}, err
	}
	info, err := file.Stat()
	if err != nil {
		return prefixFileState{}, err
	}
	return prefixFileState{
		identity: identity, size: info.Size(), modifiedAt: info.ModTime(), stamp: openedFileStamp(file),
	}, nil
}

func validatePrefixState(state prefixFileState, expected openedExpectation) error {
	if state.identity != expected.identity || state.size < expected.size {
		return fmt.Errorf("Claude candidate changed while reading frozen prefix")
	}
	if state.size == expected.size && expected.fileStamp != "" &&
		state.stamp != "" && state.stamp != expected.fileStamp {
		return fmt.Errorf("Claude candidate changed while reading frozen prefix")
	}
	return nil
}

func prefixStateStable(state prefixFileState, expected openedExpectation) bool {
	if expected.fileStamp == "" {
		return false
	}
	return state.size == expected.size && state.modifiedAt.Equal(expected.modifiedAt) && state.stamp == expected.fileStamp
}

func samePrefixState(left, right prefixFileState) bool {
	return left.identity == right.identity && left.size == right.size &&
		left.modifiedAt.Equal(right.modifiedAt) && left.stamp == right.stamp
}

func verifyPrefixPath(ctx context.Context, expected prefixExpectation) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	file, err := openVerified(expected.path)
	if err != nil {
		return err
	}
	defer file.Close()
	before, err := readPrefixState(file)
	if err != nil {
		return err
	}
	if err := validatePrefixState(before, expected.opened); err != nil {
		return err
	}
	if prefixStateStable(before, expected.opened) {
		return nil
	}
	digest, err := hashFilePrefix(ctx, file, expected.opened.size)
	if err != nil {
		return err
	}
	if digestID(digest) != expected.digest {
		return fmt.Errorf("Claude candidate content changed in frozen prefix")
	}
	after, err := readPrefixState(file)
	if err != nil {
		return err
	}
	if err := validatePrefixState(after, expected.opened); err != nil {
		return err
	}
	if !samePrefixState(before, after) && after.size == before.size {
		return fmt.Errorf("Claude candidate changed while verifying frozen prefix")
	}
	return verifyPrefixPathIdentity(ctx, expected)
}

func verifyPrefixPathIdentity(ctx context.Context, expected prefixExpectation) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	file, err := openVerified(expected.path)
	if err != nil {
		return err
	}
	defer file.Close()
	state, err := readPrefixState(file)
	if err != nil {
		return err
	}
	return validatePrefixState(state, expected.opened)
}
