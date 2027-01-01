# TestComposeBuild のサービス app のイメージである。docker compose build が作る。
# RUN を使わないので、ホストと同じプラットフォームのイメージをエミュレーションなしで作れる。
FROM busybox
COPY marker /marker
CMD ["sleep", "3600"]
