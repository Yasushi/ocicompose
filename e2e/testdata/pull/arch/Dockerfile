# --pull のプラットフォームの不一致の確認に使うイメージ。
# ホストと異なるアーキテクチャでもエミュレーションなしで作れるように、RUN を使わない。
# レイヤーを 1 枚持たせるために、この Dockerfile 自身をコピーする。起動はしない。
FROM scratch
COPY Dockerfile /Dockerfile
CMD ["/Dockerfile"]
