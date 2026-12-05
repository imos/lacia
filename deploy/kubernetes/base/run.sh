#!/bin/sh
# Keep lacia serve running in the runtime container.
#
# On the first start, it fetches lacia from a release (the same files and
# check as install.sh) into $LACIA_HOME/bin, on the volume, so that
# lacia update and a new Pod keep the same binary. It waits until the
# records repository is in /records, then starts the server again whenever
# it stops. A binary that dies at once three times is replaced by the
# previous one, when there is one.
set -u
: "${LACIA_HOME:?LACIA_HOME を設定してください}"
CONFIG="${LACIA_CONFIG:-/etc/lacia/lacia.conf}"
RECORDS="${LACIA_RECORDS:-/records}"
RELEASE="${LACIA_RELEASE_URL:-https://github.com/imos/lacia-system/releases/latest/download}"
mkdir -p "$HOME" "$LACIA_HOME/bin" "$LACIA_HOME/state" "$LACIA_HOME/logs" "$LACIA_HOME/config"
# Commands run by hand (kubectl exec) find the same settings.
[ -e "$LACIA_HOME/config/lacia.conf" ] || ln -s "$CONFIG" "$LACIA_HOME/config/lacia.conf"
log="$LACIA_HOME/logs/serve.log"

fetch() {
  case "$(uname -m)" in
    x86_64 | amd64) asset=lacia-linux-amd64 ;;
    aarch64 | arm64) asset=lacia-linux-arm64 ;;
    *) echo "この CPU（$(uname -m)）向けのリリースはありません。" >&2; return 1 ;;
  esac
  dir=$(mktemp -d) || return 1
  if curl --proto '=https' --tlsv1.2 -fsSL -o "$dir/SHA256SUMS" "$RELEASE/SHA256SUMS" &&
    curl --proto '=https' --tlsv1.2 -fsSL -o "$dir/lacia" "$RELEASE/$asset" &&
    want=$(awk -v name="$asset" '$2 == name || $2 == "*" name { print $1 }' "$dir/SHA256SUMS") &&
    [ -n "$want" ] && [ "$want" = "$(sha256sum "$dir/lacia" | cut -d' ' -f1)" ]; then
    chmod +x "$dir/lacia" && mv "$dir/lacia" "$LACIA_HOME/bin/lacia"
    rm -rf "$dir"
    return 0
  fi
  rm -rf "$dir"
  echo "$RELEASE から $asset を取得できないか、チェックサムが合いませんでした。" >&2
  return 1
}

until [ -x "$LACIA_HOME/bin/lacia" ] || fetch; do sleep 60; done
said=""
until [ -d "$RECORDS/.git" ]; do
  [ -n "$said" ] || echo "$RECORDS に記録のリポジトリーがありません。docs/kubernetes.md の「記録を用意する」に沿って置いてください。置かれるまで待ちます。" >&2
  said=yes
  sleep 10
done

child=""
trap 'kill "$child" 2>/dev/null; exit 0' TERM INT
failures=0
while :; do
  started=$(date +%s)
  "$LACIA_HOME/bin/lacia" serve --config "$CONFIG" >> "$log" 2>&1 &
  child=$!
  wait "$child"
  code=$?
  if [ $(( $(date +%s) - started )) -lt 10 ]; then
    failures=$((failures + 1))
    if [ "$failures" -ge 3 ] && [ -x "$LACIA_HOME/bin/lacia.previous" ]; then
      echo "$(date '+%F %T') 起動に3回続けて失敗したので、1つ前の実行ファイルへ戻します" >> "$log"
      cp -f "$LACIA_HOME/bin/lacia.previous" "$LACIA_HOME/bin/lacia"
      failures=0
    fi
    sleep 2
  else
    failures=0
  fi
  echo "$(date '+%F %T') サーバーが終了しました（${code}）。起動し直します" >> "$log"
done
