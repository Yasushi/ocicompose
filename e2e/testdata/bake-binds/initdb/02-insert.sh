#!/bin/sh
# 公式の mysql の初期化スクリプトとして、実行ビットのあるシェルスクリプトから 2 行目を入れる。
# 初期化の間のサーバーはソケットだけで待ち受けるので、ホストを指定せずに接続する。
set -eu
mysql -uroot -p"$MYSQL_ROOT_PASSWORD" app -e "INSERT INTO bake_items (id, name) VALUES (2, 'script')"
