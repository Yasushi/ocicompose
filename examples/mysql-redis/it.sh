#!/bin/sh
# 統合イメージの中で、runner の rootfs から db（mysql）と cache（redis）に接続する結合テストである。
# 接続先は、サービス名と既定のポートである。
# すべての確認に成功したら IT OK を出して終了コード 0 で終わる。どれかに失敗したら 0 以外で終わる。
set -eu

# mysql: 表を作り、行を入れ、行の数を読む。
# runner-debian の mysql は MariaDB 11.8 のクライアントで、既定でサーバーの証明書を検証する。
# 公式の mysql イメージは自己署名の証明書を自動で作るので、検証を外して接続する。
# 通信は TLS で暗号化したままである。--skip-ssl-verify-server-cert は MariaDB のクライアントのオプションで、
# Oracle が配布する MySQL のクライアントでは代わりに --ssl-mode=REQUIRED を使う。
mysql_app() {
  mysql --skip-ssl-verify-server-cert -h db -P 3306 -u app -papp app "$@"
}
mysql_app -e 'DROP TABLE IF EXISTS it_items; CREATE TABLE it_items (id INT PRIMARY KEY, name VARCHAR(32) NOT NULL)'
mysql_app -e "INSERT INTO it_items (id, name) VALUES (1, 'alpha'), (2, 'beta')"
count=$(mysql_app -N -B -e 'SELECT COUNT(*) FROM it_items')
if [ "$count" != "2" ]; then
  echo "mysql: expected 2 rows, got $count" >&2
  exit 1
fi
echo "mysql: OK ($count rows)"

# redis: 値を書き、読み戻して一致を確かめる。
redis-cli -h cache -p 6379 SET it:key it-value >/dev/null
value=$(redis-cli -h cache -p 6379 GET it:key)
if [ "$value" != "it-value" ]; then
  echo "redis: expected it-value, got $value" >&2
  exit 1
fi
echo "redis: OK"

echo "IT OK"
