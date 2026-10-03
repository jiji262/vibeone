package updater

const darwinInstallerScript = `#!/bin/sh
set -eu

PID_TO_WAIT="$1"
ARCHIVE_PATH="$2"
TARGET_APP="$3"
TARGET_EXECUTABLE="$4"
USAGE_AGENT_ENABLED="$5"
UPDATE_LOG="${6:-}"
RESULT_PATH="${7:-}"
FROM_VERSION="${8:-}"
TO_VERSION="${9:-}"
TMP_DIR=""
BACKUP_APP="${TARGET_APP}.usage-backup.$$"
UPDATE_COMMITTED=0
BACKUP_READY=0

# 脚本跑在应用退出之后，stdout/stderr 没有任何接收方：不落盘就等于
# "更新失败了，但用户只看到旧版本又起来了"。日志本身失败不许影响更新。
if [ -n "$UPDATE_LOG" ] && : >>"$UPDATE_LOG" 2>/dev/null; then
  exec >>"$UPDATE_LOG" 2>&1
fi
echo "[vibeone-update] start pid=$$ from=${FROM_VERSION} to=${TO_VERSION} app=${TARGET_APP}"

record_update_result() {
  if [ -z "$RESULT_PATH" ]; then
    return 0
  fi
  RESULT_STATUS="$1"
  RESULT_ERROR="$(printf '%s' "${2:-}" | tr -d '\\"' | tr '\n' ' ')"
  RESULT_TMP="${RESULT_PATH}.tmp.$$"
  printf '{"from":"%s","to":"%s","status":"%s","error":"%s","at":"%s"}\n' \
    "$FROM_VERSION" "$TO_VERSION" "$RESULT_STATUS" "$RESULT_ERROR" \
    "$(date -u +%Y-%m-%dT%H:%M:%SZ)" >"$RESULT_TMP" 2>/dev/null &&
    mv -f "$RESULT_TMP" "$RESULT_PATH" 2>/dev/null || rm -f "$RESULT_TMP" 2>/dev/null
  return 0
}

run_usage_install() {
  "$1" --usage-agent-install &
  INSTALL_PID=$!
  REMAINING=100
  while kill -0 "$INSTALL_PID" 2>/dev/null; do
    if [ "$REMAINING" -eq 0 ]; then
      kill -9 "$INSTALL_PID" 2>/dev/null || true
      return 1
    fi
    REMAINING=$((REMAINING - 1))
    sleep 0.1
  done
  wait "$INSTALL_PID"
}

restore_usage_and_restart() {
  if [ "$BACKUP_READY" -eq 1 ] && [ -d "$BACKUP_APP" ]; then
    rm -rf "$TARGET_APP" || true
    if mv "$BACKUP_APP" "$TARGET_APP"; then
      BACKUP_READY=0
    else
      return
    fi
  fi
  if [ -x "$TARGET_EXECUTABLE" ]; then
    if [ "$USAGE_AGENT_ENABLED" -eq 1 ]; then
      run_usage_install "$TARGET_EXECUTABLE" || true
    fi
    open "$TARGET_APP" || true
  fi
}

cleanup() {
  STATUS="$?"
  trap - EXIT
  set +e
  echo "[vibeone-update] exit status=$STATUS committed=$UPDATE_COMMITTED"
  if [ "$STATUS" -eq 0 ]; then
    record_update_result "success" ""
  elif [ "$UPDATE_COMMITTED" -eq 1 ]; then
    record_update_result "committed-with-errors" "installer exited with status $STATUS after the new version was installed"
  else
    record_update_result "failed" "installer exited with status $STATUS before the new version was installed"
  fi
  if [ "$STATUS" -ne 0 ] && [ "$UPDATE_COMMITTED" -eq 0 ]; then
    restore_usage_and_restart
  fi
  if [ "$STATUS" -eq 0 ] || [ "$UPDATE_COMMITTED" -eq 1 ]; then
    # 提交之后备份永远不会再被还原，留着只会在 /Applications 里堆一份完整包。
    rm -rf "$BACKUP_APP"
  fi
  if [ -n "$TMP_DIR" ]; then
    rm -rf "$TMP_DIR"
  fi
  rm -f "$ARCHIVE_PATH"
  rm -f "$0"
  exit "$STATUS"
}

trap cleanup EXIT

TMP_DIR="$(mktemp -d)"

while kill -0 "$PID_TO_WAIT" 2>/dev/null; do
  sleep 1
done

tar -xzf "$ARCHIVE_PATH" -C "$TMP_DIR"

EXTRACTED_APP="$(find "$TMP_DIR" -maxdepth 1 -type d -name '*.app' | head -n 1)"
if [ -z "$EXTRACTED_APP" ]; then
  echo "No .app bundle found in archive" >&2
  exit 1
fi

mv "$TARGET_APP" "$BACKUP_APP"
BACKUP_READY=1
# VIBEONE_USAGE_REPLACE
mv "$EXTRACTED_APP" "$TARGET_APP"

# 提交点：新包已经落到目标路径，备份从此不再有还原价值（还原会把用户退回旧版本，
# 而磁盘上的新包已经生效）。所以提交紧跟 swap；之后的每一步都是"尽力而为"。
UPDATE_COMMITTED=1

# 调用方传进来的 TARGET_EXECUTABLE 是 swap 之前从 os.Executable() 解析的旧路径。
# 一旦包内可执行名变化，这条路径在新包里就不存在了。
# 所以从新 bundle 的 Info.plist 重新取 CFBundleExecutable；取不到才回退旧路径。
INSTALL_EXECUTABLE="$TARGET_EXECUTABLE"
BUNDLE_EXECUTABLE_NAME="$(/usr/libexec/PlistBuddy -c 'Print :CFBundleExecutable' "$TARGET_APP/Contents/Info.plist" 2>/dev/null || true)"
if [ -n "$BUNDLE_EXECUTABLE_NAME" ] && [ -x "$TARGET_APP/Contents/MacOS/$BUNDLE_EXECUTABLE_NAME" ]; then
  INSTALL_EXECUTABLE="$TARGET_APP/Contents/MacOS/$BUNDLE_EXECUTABLE_NAME"
fi

# 已过提交点，注册失败不再回滚也不能中断——否则用户的应用不会被重新拉起。
# agent 注册在应用启动时还会自愈一次（Cleanup 的 reconcile）。
if [ "$USAGE_AGENT_ENABLED" -eq 1 ]; then
  run_usage_install "$INSTALL_EXECUTABLE" || true
fi
# VIBEONE_USAGE_START
open "$TARGET_APP"
`
