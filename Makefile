# ocicompose のビルドタスク。
#
# ツール（go、golangci-lint、arbitre、shellcheck、goreleaser、govulncheck）は mise.toml で版を固定している。
# mise を有効にしたシェル（mise activate）か、`mise exec -- make <target>` で実行する。
#
# ビルドの順序は docs/design.md の「リリース成果物」に従う。
#  1. イメージ内用バイナリを linux/amd64 と linux/arm64 向けにビルドし、internal/embedded/bin/ に置く。
#  2. 1 を go:embed で埋め込んで、ホスト用 CLI をビルドする。

# 出力先のディレクトリ。
BIN_DIR := bin
# GoReleaser の出力先のディレクトリ。.goreleaser.yaml の dist の既定値である。
DIST_DIR := dist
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

# Go のソースか依存（go.mod、go.sum）が変わったら再ビルドする。
GO_SOURCES := go.mod go.sum $(shell find . -name '*.go')

INIT_BINARIES := $(addprefix $(EMBED_DIR)/ocicompose-init-linux-,$(INIT_ARCHS))

.PHONY: all build init test e2e lint fmt vet vuln check snapshot clean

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

# vuln: govulncheck で、依存ライブラリの既知の脆弱性にコードが到達するかを検査する
# OS ごとにビルドするファイルが違い、解析の対象が変わるので、リリースの成果物の OS（.goreleaser.yaml の goos）ごとに GOOS を変えて解析する。
# 脆弱なシンボルに到達する呼び出しがあると 0 以外で終わる。報告を除外する仕組みは設けない（理由は CODEBASE.md の「脆弱性の検査」）。
# 脆弱性のデータベース（vuln.go.dev）に接続するので、ネットワークのない環境でも動く check には含めない。
vuln:
	GOOS=linux govulncheck ./...
	GOOS=darwin govulncheck ./...

# check: vet、lint、テストをまとめて行う
check: vet lint test

# snapshot: 公開せずにリリースの成果物を dist/ に作り、tools/checkdist で検査する
# goreleaser は、--clean で dist/ を消したあとに .goreleaser.yaml の before.hooks（make clean と make init）を実行し、
# そのあとで dist/ を作り直して成果物を書き出す。そのため、make clean が dist/ を消しても成果物は失われない。
snapshot:
	goreleaser release --snapshot --clean
	go run -buildvcs=false ./tools/checkdist $(DIST_DIR)

# clean: ビルドの成果物を消す
clean:
	rm -rf $(BIN_DIR) $(DIST_DIR) $(INIT_BINARIES)
