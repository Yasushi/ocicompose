FROM debian:13-slim
RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates default-mysql-client redis-tools \
 && rm -rf /var/lib/apt/lists/*
RUN useradd --create-home --uid 1000 --user-group runner
USER runner
WORKDIR /work
