#!/bin/sh
# 統合イメージの中で、権限を落としたテストコマンドから見える状態を出力する。
# 各項目を "<項目>: <値>" の 1 行で出し、照合は E2E テストの側で行う。
# 個々の操作の失敗は結果として出力するので、set -e は使わない。
set -u

# 権限の状態。/proc/self/status の値を、行頭の項目名とタブを除いて出す。
echo "uid: $(id -u)"
for key in CapEff CapBnd NoNewPrivs; do
  echo "$key: $(sed -n "s/^$key:[[:space:]]*//p" /proc/self/status)"
done

# mount の可否。CAP_SYS_ADMIN がなければ失敗する。
dir=$(mktemp -d)
if mount -t tmpfs tmpfs "$dir" 2>/dev/null; then
  echo "mount: ok"
  umount "$dir"
else
  echo "mount: denied"
fi
rmdir "$dir"

# ほかのサービスのファイルへの書き込みの可否。
# auto.cnf は mysqld の所有で、その他のユーザーに書き込みの権限がない。
# CAP_DAC_OVERRIDE がなければ、uid 0 でも追記に失敗する。
target=/svc/db/var/lib/mysql/auto.cnf
if [ ! -f "$target" ]; then
  echo "write: missing"
elif (: >>"$target") 2>/dev/null; then
  echo "write: ok"
else
  echo "write: denied"
fi

# ほかのサービスへのシグナルの可否。mysqld の pid を /proc/*/comm から探す。
# debian:13-slim には pgrep（procps）が入っていないためである。
pid=
for comm in /proc/[0-9]*/comm; do
  if [ "$(cat "$comm" 2>/dev/null)" = mysqld ]; then
    pid=${comm#/proc/}
    pid=${pid%/comm}
    break
  fi
done
if [ -z "$pid" ]; then
  echo "signal: missing"
elif kill -0 "$pid" 2>/dev/null; then
  echo "signal: ok"
else
  echo "signal: denied"
fi
