"""检查即将交付的源码归档。用 git archive 输出作输入，不读取用户的开发目录。"""
from pathlib import PurePosixPath
import re
import sys
import tarfile

EXCLUDED = (
    ".claude/", ".vibeone/", "cmd/ads-server/data/", "server-go/log/",
    ".playwright-mcp/", ".git/", "docs/research/", "docs/superpowers/",
    "design_handoff_vibeone_atrium/", "proto/extensions-", "proto/from_extensions/",
    "build/dmg-extras/", "internal/license/", "frontend/bindings/", "frontend/dist/", "build/frontend/bindings/",
)
REQUIRED = {
    "README.md", "README_EN.md", "SECURITY.md", "CONTRIBUTING.md", "THIRD_PARTY_LICENSES.txt",
    "Taskfile.yml", "go.mod", "go.sum", "frontend/package.json", "build/config.yml",
    ".github/workflows/ci.yml", ".github/workflows/release.yml", ".github/actions/setup-desktop/action.yml",
    "LICENSE", "THIRD_PARTY_NOTICES.md", "docs/spec/conventions.md", "frontend/yarn.lock", "release-notes.md", "scripts/check-release.py",
    "proto/agent_v1.proto", "proto/aiserver_v1.proto", "cursor-tab-server/config.example.yaml",
    "internal/usage/pricing/community/NOTICE", "frontend/src/style/fonts/OFL-SourceSans3.txt",
    "frontend/src/style/fonts/OFL-IBMPlexMono.txt",
}
PRIVATE_NAMES = {"license.json", "config.yaml", "auth.json", "app.log", "Activation.vue", "CLAUDE.md", ".DS_Store"}
PRIVATE_SUFFIXES = {".key", ".pem", ".p12", ".pfx", ".db", ".sqlite", ".sqlite3", ".exe", ".har", ".log"}
PRIVATE_KEY = re.compile(rb"-----BEGIN (?:[A-Z0-9 ]+ )?PRIVATE KEY-----")


def problems(item, content):
    path = PurePosixPath(item.name)
    if not item.isfile() or path.is_absolute() or ".." in path.parts:
        yield "unexpected archive entry"
    if item.name.startswith(EXCLUDED) or "node_modules" in path.parts:
        yield "excluded path"
    if path.name in PRIVATE_NAMES or path.name.startswith(".env") or path.suffix in PRIVATE_SUFFIXES:
        yield "private configuration or build artifact"
    if re.search(r"\.(?:db|sqlite3?)-(?:wal|shm|journal)$", path.name):
        yield "local database journal"
    if path.suffix == ".jsonl" and "testdata" not in path.parts:
        yield "session data outside test fixtures"
    if PRIVATE_KEY.search(content):
        yield "private key marker"
    if item.name == "cursor-tab-server/config.example.yaml" and content.strip() != b'token: ""':
        yield "configuration example must not contain a token"


def main():
    found = set()
    failures = []
    with tarfile.open(mode="r|*", fileobj=sys.stdin.buffer) as archive:
        for item in archive:
            if item.isdir():
                continue
            data = archive.extractfile(item).read() if item.isfile() else b""
            found.add(item.name)
            failures.extend(f"{item.name}: {reason}" for reason in problems(item, data))
    failures.extend(f"{name}: required file missing" for name in sorted(REQUIRED - found))
    if failures:
        sys.exit("\n".join(failures))
    print(f"Source archive checked ({len(found)} files)")


if __name__ == "__main__":
    main()
