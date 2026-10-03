package updater

const linuxInstallerScript = `#!/bin/sh
set -eu

PID_TO_WAIT="$1"
ARCHIVE_PATH="$2"
TARGET_EXECUTABLE="$3"
USAGE_AGENT_ENABLED="$4"
UPDATE_LOG="${5:-}"
RESULT_PATH="${6:-}"
FROM_VERSION="${7:-}"
TO_VERSION="${8:-}"
TARGET_DIR=""
TMP_DIR=""
REPLACEMENT_PATH="${TARGET_EXECUTABLE}.new"
BACKUP_PATH="${TARGET_EXECUTABLE}.usage-backup.$$"
UPDATE_COMMITTED=0
BACKUP_READY=0

# 与 darwin 同理：脚本输出没有接收方，不落盘就查不出更新为什么没生效。
if [ -n "$UPDATE_LOG" ] && : >>"$UPDATE_LOG" 2>/dev/null; then
  exec >>"$UPDATE_LOG" 2>&1
fi
echo "[vibeone-update] start pid=$$ from=${FROM_VERSION} to=${TO_VERSION} target=${TARGET_EXECUTABLE}"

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
  "$TARGET_EXECUTABLE" --usage-agent-install &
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
  if [ "$BACKUP_READY" -eq 1 ] && [ -f "$BACKUP_PATH" ]; then
    if mv -f "$BACKUP_PATH" "$TARGET_EXECUTABLE"; then
      BACKUP_READY=0
    else
      return
    fi
  fi
  if [ -x "$TARGET_EXECUTABLE" ]; then
    if [ "$USAGE_AGENT_ENABLED" -eq 1 ]; then
      run_usage_install || true
    fi
    cd "$TARGET_DIR" || true
    nohup "$TARGET_EXECUTABLE" >/dev/null 2>&1 &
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
  if [ "$STATUS" -eq 0 ]; then
    rm -f "$BACKUP_PATH"
  fi
  if [ -n "$TMP_DIR" ]; then
    rm -rf "$TMP_DIR"
  fi
  rm -f "$ARCHIVE_PATH"
  rm -f "$REPLACEMENT_PATH"
  rm -f "$0"
  exit "$STATUS"
}

trap cleanup EXIT

TARGET_DIR="$(dirname "$TARGET_EXECUTABLE")"
TMP_DIR="$(mktemp -d)"

while kill -0 "$PID_TO_WAIT" 2>/dev/null; do
  sleep 1
done

tar -xzf "$ARCHIVE_PATH" -C "$TMP_DIR"

EXTRACTED_EXECUTABLE="$(find "$TMP_DIR" -maxdepth 1 -type f | head -n 1)"
if [ -z "$EXTRACTED_EXECUTABLE" ]; then
  echo "No executable found in Linux update archive" >&2
  exit 1
fi

cp "$EXTRACTED_EXECUTABLE" "$REPLACEMENT_PATH"
chmod +x "$REPLACEMENT_PATH"
cp "$TARGET_EXECUTABLE" "$BACKUP_PATH"
BACKUP_READY=1
# VIBEONE_USAGE_REPLACE
mv -f "$REPLACEMENT_PATH" "$TARGET_EXECUTABLE"
chmod +x "$TARGET_EXECUTABLE"
if [ "$USAGE_AGENT_ENABLED" -eq 1 ]; then
  run_usage_install
fi
cd "$TARGET_DIR"
# VIBEONE_USAGE_START
nohup "$TARGET_EXECUTABLE" >/dev/null 2>&1 &
UPDATE_COMMITTED=1
`
