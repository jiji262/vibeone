package app

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/collector"
	"cursor/internal/usage/collector/claude"
	"cursor/internal/usage/store"
)

// Manual probe: 用真实 ~/.claude 会话文件的小样本量「二遍扫描」——增量路径
// (discovery index + checkpoint)是否生效。健康状态下第二遍应为毫秒级,
// 所有候选被指纹/游标跳过、imported=0。
//
//	CURSORHUB_PROBE_INCREMENTAL=1 go test ./internal/app/ -run ProbeIncrementalSecondPass -v -timeout 20m
func TestProbeIncrementalSecondPass(t *testing.T) {
	if os.Getenv("CURSORHUB_PROBE_INCREMENTAL") == "" {
		t.Skip("set CURSORHUB_PROBE_INCREMENTAL=1 to measure the incremental path on real files")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	sampleHome := t.TempDir()
	copied := copyClaudeSample(t, filepath.Join(home, ".claude", "projects"),
		filepath.Join(sampleHome, ".claude", "projects"), 20)
	t.Logf("sample: %d files", copied)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	database, err := store.Open(ctx, filepath.Join(t.TempDir(), "usage.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	database.AwaitStartupMaintenance()

	indexedIngest, _, err := buildUsageIndexAdapters(database)
	if err != nil {
		t.Fatal(err)
	}
	_, pricedIngest, _, err := buildUsagePricingAdapters(database, indexedIngest)
	if err != nil {
		t.Fatal(err)
	}
	discovery := store.NewDiscoveryIndexRepository(database)
	source := claude.New(claude.Options{HomeDir: sampleHome,
		DiscoveryIndex: discovery, DiscoveryRecords: discovery,
		RawAppendPlanner: func(planCtx context.Context, request usage.ArtifactAppendRequest) (usage.ArtifactAppendSeed, error) {
			return database.PrepareLineArtifactAppend(planCtx, request)
		}})
	settings := usage.DefaultSettings()
	settings.Sources.Codex.Enabled = false

	run := func(label string) {
		started := time.Now()
		reports, runErr := collector.NewCoordinator(pricedIngest, source).Run(ctx, settings)
		elapsed := time.Since(started)
		var completed, imported, skipped int
		for _, report := range reports {
			completed += report.CompletedCandidates
			imported += int(report.Imported)
			skipped += int(report.Skipped)
		}
		t.Logf("%s elapsed=%s completed=%d imported=%d skipped=%d err=%v",
			label, elapsed, completed, imported, skipped, runErr)
	}
	run("FIRST-PASS ")
	run("SECOND-PASS")
	run("THIRD-PASS ")
}

func copyClaudeSample(t *testing.T, sourceRoot, targetRoot string, limit int) int {
	t.Helper()
	copied := 0
	_ = filepath.WalkDir(sourceRoot, func(path string, entry os.DirEntry, err error) error {
		if err != nil || copied >= limit || entry.IsDir() || filepath.Ext(path) != ".jsonl" {
			return err
		}
		info, statErr := entry.Info()
		// 20KB-2MB 的中等文件:太小没代表性,太大拖慢首扫。
		if statErr != nil || info.Size() < 20<<10 || info.Size() > 2<<20 {
			return nil
		}
		relative, relErr := filepath.Rel(sourceRoot, path)
		if relErr != nil {
			return nil
		}
		target := filepath.Join(targetRoot, relative)
		if mkErr := os.MkdirAll(filepath.Dir(target), 0o755); mkErr != nil {
			return nil
		}
		source, openErr := os.Open(path)
		if openErr != nil {
			return nil
		}
		defer source.Close()
		destination, createErr := os.Create(target)
		if createErr != nil {
			return nil
		}
		defer destination.Close()
		if _, copyErr := io.Copy(destination, source); copyErr == nil {
			copied++
		}
		return nil
	})
	return copied
}
