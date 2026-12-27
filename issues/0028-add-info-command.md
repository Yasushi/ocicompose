# 不具合の報告に要る情報を集めて表示するサブコマンドを加える

- Priority: Low
- Created: 2026-12-27
- Completed: {YYYY-MM-DD}
- Model: Claude
- Branch: feature/add-info-command
- Polished: {YYYY-MM-DD}

## 関連 issue

- `0021`（open）: OSS の付帯ファイル。この issue は 0021 の派生である。0021 が作る不具合報告のテンプレート（`.github/ISSUE_TEMPLATE/bug_report.yml`）で必須にする欄のうち、ocicompose が機械的に集められるものを、このサブコマンドで集める。テンプレートの欄の説明でこのサブコマンドを案内するかは、両方の issue のうち後に実装するほうが決める。
- `0018`（open）: `--pull`。docker CLI とデーモンの扱い（見つからない場合、接続できない場合）を定めている。このサブコマンドも docker CLI を呼ぶので、同じ場合の扱いをそろえる。
- `0022`（open）: 利用者向けの文書。不具合を報告するときの手順として、このサブコマンドの使い方を書く対象になる。

## 目的

不具合の報告に要る情報のうち、ocicompose が機械的に集められるものを、1 回のコマンドで表示できるようにする。
報告者が情報を手で集める手間を減らし、報告に必要な情報の抜けと誤りを減らすためである（2026-12-27 のユーザーの依頼）。

## 優先度根拠

不具合の報告を受け付けるのは、0021 でリポジトリを公開してからである。
それまでは報告者が手で情報を書けば足り、ほかの機能の前提にもならないので、Low とする。

## 現状

不具合報告のテンプレート（0021 の設計方針。まだファイルはない）：

- `bug_report.yml` で必須にする欄は、ocicompose のバージョン（`ocicompose version` の出力）、ホスト OS とアーキテクチャ、コンテナランタイム（Docker Engine、Docker Desktop、colima、その他）、`docker version` の出力、実行した `ocicompose build` のコマンド、compose.yml、起きたこと、期待した動作である。任意の欄は、統合イメージの起動のコマンドとログである。
- このうち、機械的に集められるのは、ocicompose のバージョン、ホスト OS とアーキテクチャ、コンテナランタイム、`docker version` の出力である。実行したコマンド、compose.yml、起きたこと、期待した動作は、報告者が書く。

ホスト用 CLI（`cmd/ocicompose/main.go`）：

- サブコマンドは `build` と `version` である。`version` は `internal/version` の `version.String()` を 1 行で表示する。
- docker CLI は、`internal/image/fetch.go` の `docker save` と、`cmd/ocicompose/build.go` の `docker load` で、`exec.CommandContext(ctx, "docker", ...)` として呼んでいる。

イメージ内用バイナリ（`cmd/ocicompose-init/main.go`）と統合イメージ：

- イメージ内用バイナリは、`init`、`run`、`wait`、`exec`、`version` のサブコマンドを持つ。統合イメージには `/.ocicompose/ocicompose`（`spec.BinPath`）として置かれる。
- 統合イメージには、ラベル `io.ocicompose.version`（`image.LabelVersion`）と `io.ocicompose.services`（`image.LabelServices`）が付く（`internal/image/assemble.go`）。

## 設計方針

詳細は polish で決める。起票の時点で決めていることは次のとおりである。

- ホスト用 CLI にサブコマンドを加え、次の情報を、テンプレートの欄にそのまま貼れる形で標準出力に書く。
  - ocicompose のバージョン（`version.String()` と同じ値）。
  - ホスト OS とアーキテクチャ。
  - コンテナランタイムの種類を判別するための情報。
  - `docker version` の出力。
- 集められない項目（docker CLI が見つからない、デーモンに接続できないなど）があっても、ほかの項目は表示して、終了コードを 0 にする。集められなかった項目には、その理由を書く。報告の材料を集めるコマンドが、報告したい不具合の状況で失敗しないようにするためである。
- 報告に貼ることを前提にするので、パスワード、トークン、ホスト名、ユーザー名、プロキシの設定など、利用者を特定しうる値や秘密の値を出さない。`docker info` の出力をそのまま出すことはしない。

polish で決めること：

- サブコマンドの名前（例：`ocicompose info`、`ocicompose bug-report`）と、出力の形式（テンプレートの欄の見出しに合わせた Markdown など）。
- ホスト OS の名前と版の取り方（macOS、Linux のディストリビューション、WSL）。
- コンテナランタイムの判別の方法（`docker context` の名前、`docker version` のサーバーの情報など）と、判別できない場合の扱い。
- 統合イメージの中のイメージ内用バイナリにも同じ種類のサブコマンドを加えるか（カーネルの版、ケーパビリティ、AppArmor の状態、統合イメージのラベルなど、起動時の不具合の調査に要る情報）。
- 0021 のテンプレートの欄の説明で、このサブコマンドの出力を貼るよう案内するか。

## テスト方針

polish で決める。
docker CLI を呼ぶ部分は、モックやスタブを使わない規約に従い、docker CLI がない場合（`PATH` を空のディレクトリにする）とデーモンに接続できない場合（`DOCKER_HOST` を存在しないソケットにする）を、実際の docker CLI と環境で確かめる。

## 完了条件

- 設計方針（polish で詰めたもの）のとおりに実装され、`make check` が通る。
- 出力に秘密の値と利用者を特定しうる値が含まれないことを、`## 解決方法` に確かめた方法とともに書いている。
- `make check` を実行した環境（ホストの OS とアーキテクチャ）を `## 解決方法` に書いている。
- CHANGELOG.md の `## develop` に `ADD` としてこのサブコマンドを記載している。

## 解決方法
