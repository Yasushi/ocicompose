# ocicompose のビルドタスク。
#
# ツール（go、golangci-lint、arbitre、shellcheck）は mise.toml で版を固定している。
# mise を有効にしたシェル（mise activate）か、`mise exec -- make <target>` で実行する。
#
# ビルドの順序は docs/design.md の「リリース成果物」に従う。
#  1. イメージ内用バイナリを linux/amd64 と linux/arm64 向けにビルドし、internal/embedded/bin/ に置く。
#  2. 1 を go:embed で埋め込んで、ホスト用 CLI をビルドする。

# 出力先のディレクトリ。
BIN_DIR := bin
EMBED_DIR := internal/embedded/bin

# イメージ内用バイナリを埋め込む対象のアーキテクチャ。internal/embedded.SupportedArchs と揃える。
INIT_ARCHS := amd64 arm64

# バージョン文字列。タグがなければコミットの短縮ハッシュを使う。
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X github.com/Yasushi/ocicompose/internal/version.Version=$(VERSION)

# ビルドの再現性のため、パスの埋め込みを避け、cgo を使わない静的リンクにする。
# VCS スタンプは無効にする。リポジトリの外側にある別の VCS を go build が検出してビルドが失敗する環境があり、
# バージョン文字列は上の LDFLAGS で埋め込むので、VCS スタンプに頼る必要がないためである。
GO_BUILD := CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags '$(LDFLAGS)'

# Go のソースか、依存（go.mod、go.sum）が変わったら再ビルドする。
GO_SOURCES := go.mod go.sum $(shell find . -name '*.go')

INIT_BINARIES := $(addprefix $(EMBED_DIR)/ocicompose-init-linux-,$(INIT_ARCHS))

.PHONY: all build init test e2e lint fmt vet check clean

# all: vet、lint、テスト、ビルドをすべて行う
all: check build

# build: イメージ内用バイナリを埋め込んだホスト用 CLI をビルドする
build: $(BIN_DIR)/ocicompose

# init: イメージ内用バイナリをビルドして埋め込み用のディレクトリに置く
init: $(INIT_BINARIES)

$(BIN_DIR)/ocicompose: $(INIT_BINARIES) $(GO_SOURCES)
	$(GO_BUILD) -o $@ ./cmd/ocicompose

$(EMBED_DIR)/ocicompose-init-linux-%: $(GO_SOURCES)
	GOOS=linux GOARCH=$* $(GO_BUILD) -o $@ ./cmd/ocicompose-init

# test: 単体テストを実行する
test:
	go test -race ./...

# e2e: 手元の Docker で E2E テストを実行する
# Docker とネットワークを必要とし、時間がかかるので、check には含めない。
e2e: build
	OCICOMPOSE_BIN=$(CURDIR)/$(BIN_DIR)/ocicompose go test -tags e2e -count=1 -timeout 30m ./e2e/...

# lint: golangci-lint で Go のコードを、arbitre で GitHub Actions のワークフローと dependabot.yml を静的解析する
lint:
	golangci-lint run
	arbitre

# fmt: コードを整形する
fmt:
	golangci-lint fmt

# vet: go vet を実行する
vet:
	go vet ./...

# check: vet、lint、テストをまとめて行う
check: vet lint test

# clean: ビルドの成果物を消す
clean:
	rm -rf $(BIN_DIR) $(INIT_BINARIES)
