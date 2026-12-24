"""核对发布归档与 update.json，生成可单独验证的 SHA256SUMS。"""
import hashlib
import json
from pathlib import Path
import plistlib
import re
import sys
import tarfile
import zipfile

MAC_APP = "VibeOne.app/Contents"
MAC_EXEC = f"{MAC_APP}/MacOS/VibeOne"
MAC_INFO = f"{MAC_APP}/Info.plist"
MAC_FILES = {MAC_EXEC, MAC_INFO, f"{MAC_APP}/Resources/icons.icns", f"{MAC_APP}/_CodeSignature/CodeResources"}
TARGETS = {"macos-arm64", "macos-amd64", "linux-amd64", "windows-amd64"}
MACH_HEADERS = {"macos-arm64": "cffaedfe0c000001", "macos-amd64": "cffaedfe07000001"}


def require(condition, reason):
    if not condition:
        raise ValueError(reason)


def check_zip(path):
    with zipfile.ZipFile(path) as bundle:
        require(bundle.namelist() == ["vibeone-windows-amd64.exe"], "Windows 归档内容不符")
        with bundle.open(bundle.namelist()[0]) as exe:
            head = exe.read(4096)
        offset = int.from_bytes(head[60:64], "little")
        require(head[:2] == b"MZ" and head[offset:offset+6] == b"PE\0\0d\x86", "Windows 架构不符")
        require(bundle.testzip() is None, "Windows 归档损坏")


def check_mac(bundle, names, platform, version):
    require(names <= MAC_FILES and {MAC_EXEC, MAC_INFO} <= names, "macOS 归档内容不符")
    info = plistlib.loads(bundle.extractfile(MAC_INFO).read())
    require(info["CFBundleIdentifier"] == "com.vibeone.app", "macOS 应用标识不符")
    require(info["CFBundleShortVersionString"] == info["CFBundleVersion"] == version, "macOS 版本不符")
    header = bundle.extractfile(MAC_EXEC).read(8)
    require(header.hex() == MACH_HEADERS[platform], "macOS 架构不符")


def check_tar(path, platform, version):
    with tarfile.open(path, "r:gz") as bundle:
        entries = [item for item in bundle if not item.isdir()]
        names = {item.name for item in entries}
        require(len(names) == len(entries) and all(f.isfile() for f in entries), "异常归档条目")
        exe = "VibeOne" if platform == "linux-amd64" else MAC_EXEC
        require(exe in names and bundle.getmember(exe).mode & 0o111, "缺少可执行文件")
        if platform in MACH_HEADERS:
            check_mac(bundle, names, platform, version)
            return
        require(names == {exe}, "Linux 归档内容不符")
        head = bundle.extractfile(exe).read(20)
        require(head[:6] == b"\x7fELF\x02\x01" and head[18:20] == b"\x3e\x00", "Linux 架构不符")


def sha256(path):
    with path.open("rb") as data:
        digest = hashlib.sha256()
        for block in iter(lambda: data.read(1024 * 1024), b""):
            digest.update(block)
        return digest.hexdigest()


def verify_asset(directory, platform, asset):
    version = directory.name
    suffix = ".zip" if platform.startswith("windows") else ".tar.gz"
    path = directory / f"vibeone-{version}-{platform}{suffix}"
    require(path.is_file() and not path.is_symlink(), "发布附件必须是普通文件")
    checksum = sha256(path)
    url = f"https://github.com/jiji262/vibeone/releases/download/v{version}/{path.name}"
    require(asset["url"] == url and asset["size"] == path.stat().st_size, "附件地址或大小不符")
    require(asset["checksum"] == f"sha256:{checksum}", "附件校验值不符")
    if suffix == ".zip":
        check_zip(path)
    else:
        check_tar(path, platform, version)
    return f"{checksum}  {path.name}"


def main(directory):
    path = directory / "update.json"
    manifest = json.loads(path.read_text(encoding="utf-8"))
    require(re.fullmatch(r"\d+\.\d+\.\d+", directory.name) and manifest["version"] == directory.name, "清单版本不符")
    require(set(manifest["platforms"]) == TARGETS, "平台清单不完整")
    require(manifest["mandatory"] is False and manifest["release_notes"].strip(), "更新方式或说明不符")
    lines = [verify_asset(directory, p, manifest["platforms"][p]) for p in sorted(TARGETS)]
    lines.append(f"{sha256(path)}  {path.name}")
    (directory / "SHA256SUMS").write_text("\n".join(lines) + "\n", encoding="utf-8")
    print(f"Verified VibeOne {directory.name} ({len(TARGETS)} platforms)")


if __name__ == "__main__":
    main(Path(sys.argv[1]))
