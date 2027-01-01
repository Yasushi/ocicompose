// Command checkdist は GoReleaser が dist/ に書き出したリリースの成果物を検査する。
//
// make snapshot と、release.yml の snapshot のジョブが、goreleaser release --snapshot のあとに実行する。
// 検査の内容は issues の 0023 の「テスト方針」に従い、次の 4 つである。
//
//  1. dist/ に 4 種類のアーカイブ（darwin と linux の amd64、arm64）と checksums.txt があり、
//     checksums.txt がちょうどその 4 つのアーカイブを挙げ、チェックサムが一致する。
//  2. 各アーカイブのホスト用 CLI に、Go のビルド情報の見出しが 3 つある。
//     ホスト用 CLI の分と、埋め込んだ 2 つのイメージ内用バイナリの分である。
//     イメージ内用バイナリを埋め込み損ねたホスト用 CLI も、embedded.ErrNotEmbedded を返すだけでビルドは通るので、この数で確かめる。
//  3. 各アーカイブのホスト用 CLI に、dist/metadata.json の version の文字列が 3 つある。
//     ホスト用 CLI と 2 つのイメージ内用バイナリのバージョン文字列が揃っていることを確かめるためである。
//  4. 検査を実行しているマシンと同じ OS とアーキテクチャのホスト用 CLI は、version サブコマンドの出力が version と一致する。
//
// 使い方は `go run -buildvcs=false ./tools/checkdist [dist のディレクトリ]` である。引数を省略すると dist を検査する。
// 検査をすべて通れば終了コード 0、1 つでも失敗すれば 1、引数の誤りでは 2 で終わる。
package main

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
)

// projectName はアーカイブの名前の先頭と、アーカイブの中のバイナリの名前である。
// .goreleaser.yaml の project_name と builds の binary に揃える。
const projectName = "ocicompose"

// checksumsName は GoReleaser が書き出すチェックサムのファイルの名前である。
// .goreleaser.yaml の checksum.name_template に揃える。
const checksumsName = "checksums.txt"

// buildInfoMagic は Go のリンカーがバイナリに書き込むビルド情報の見出しである。
// 標準ライブラリの debug/buildinfo が探すのと同じバイト列であり、Go のバイナリ 1 つにつき 1 つある。
var buildInfoMagic = []byte("\xff Go buildinf:")

// wantBinaries はホスト用 CLI 1 つに含まれる Go のバイナリの数である。
// ホスト用 CLI 自身と、埋め込んだ linux/amd64 と linux/arm64 のイメージ内用バイナリの 3 つである。
// Makefile の INIT_ARCHS と internal/embedded.SupportedArchs を増減したら、この値も変える。
const wantBinaries = 3

// platform は配布するホスト用 CLI の OS とアーキテクチャの組である。
type platform struct {
	goos   string
	goarch string
}

// platforms は配布するホスト用 CLI の OS とアーキテクチャの一覧である。
// .goreleaser.yaml の builds の goos と goarch に揃える。
var platforms = []platform{
	{goos: "darwin", goarch: "amd64"},
	{goos: "darwin", goarch: "arm64"},
	{goos: "linux", goarch: "amd64"},
	{goos: "linux", goarch: "arm64"},
}

// versionTimeout は version サブコマンドの実行を打ち切るまでの時間である。
// 表示するだけのサブコマンドなので、これを超えるのは異常である。
const versionTimeout = 30 * time.Second

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run は引数の dist のディレクトリを検査し、終了コードを返す。
// 失敗した検査は、ほかの検査を続けたうえで、すべてを stderr に出す。
func run(args []string, stdout, stderr io.Writer) int {
	dist := "dist"
	switch len(args) {
	case 0:
	case 1:
		dist = args[0]
	default:
		fmt.Fprintf(stderr, "usage: checkdist [dist directory]\nunexpected arguments: %q\n", args[1:])
		return 2
	}

	failures := check(dist, stdout)
	if len(failures) > 0 {
		for _, err := range failures {
			fmt.Fprintf(stderr, "FAIL: %v\n", err)
		}
		fmt.Fprintf(stderr, "checkdist: %d check(s) failed in %s\n", len(failures), dist)
		return 1
	}
	fmt.Fprintf(stdout, "checkdist: all checks passed in %s\n", dist)
	return 0
}

// check は dist のディレクトリを検査し、失敗した検査のエラーを返す。
// 成功した検査は stdout に 1 行ずつ出す。
func check(dist string, stdout io.Writer) []error {
	ver, err := readVersion(filepath.Join(dist, "metadata.json"))
	if err != nil {
		// バージョン文字列がなければ、アーカイブの名前も中身の検査も決まらないので、ここで止める。
		return []error{err}
	}
	fmt.Fprintf(stdout, "ok: version from metadata.json: %s\n", ver)

	archives := make([]string, 0, len(platforms))
	for _, p := range platforms {
		archives = append(archives, archiveName(ver, p))
	}

	var failures []error
	if err := checkChecksums(dist, archives); err != nil {
		failures = append(failures, err)
	} else {
		fmt.Fprintf(stdout, "ok: %s lists %d archives with matching checksums\n", checksumsName, len(archives))
	}

	for i, p := range platforms {
		name := archives[i]
		bin, err := readBinary(filepath.Join(dist, name))
		if err != nil {
			failures = append(failures, err)
			continue
		}
		if err := checkBinary(bin, ver); err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", name, err))
		} else {
			fmt.Fprintf(stdout, "ok: %s: %d Go binaries with version %s\n", name, wantBinaries, ver)
		}
		if p.goos == runtime.GOOS && p.goarch == runtime.GOARCH {
			if err := checkVersionCommand(bin, ver); err != nil {
				failures = append(failures, fmt.Errorf("%s: %w", name, err))
			} else {
				fmt.Fprintf(stdout, "ok: %s: version subcommand prints %s\n", name, ver)
			}
		}
	}
	return failures
}

// archiveName は配布するアーカイブの名前を返す。
// .goreleaser.yaml の archives の name_template（ocicompose_{{ .Version }}_{{ .Os }}_{{ .Arch }}）と tar.gz の形式に揃える。
func archiveName(ver string, p platform) string {
	return fmt.Sprintf("%s_%s_%s_%s.tar.gz", projectName, ver, p.goos, p.goarch)
}

// readVersion は GoReleaser が書き出す metadata.json から version を読む。
func readVersion(path string) (string, error) {
	data, err := os.ReadFile(path) //nolint:gosec // 検査の対象として引数で受け取った dist の中のファイルを読む。
	if err != nil {
		return "", fmt.Errorf("read metadata: %w", err)
	}
	var meta struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(data, &meta); err != nil {
		return "", fmt.Errorf("parse %s: %w", path, err)
	}
	if meta.Version == "" {
		return "", fmt.Errorf("%s has no version", path)
	}
	return meta.Version, nil
}

// checkChecksums は checksums.txt がちょうど archives を挙げ、それぞれのチェックサムがファイルと一致するかを確かめる。
func checkChecksums(dist string, archives []string) error {
	path := filepath.Join(dist, checksumsName)
	sums, err := readChecksums(path)
	if err != nil {
		return err
	}

	var problems []string
	for _, name := range archives {
		want, ok := sums[name]
		if !ok {
			problems = append(problems, fmt.Sprintf("%s is not listed", name))
			continue
		}
		got, err := sha256File(filepath.Join(dist, name))
		if err != nil {
			problems = append(problems, err.Error())
			continue
		}
		if got != want {
			problems = append(problems, fmt.Sprintf("%s: sha256 is %s, but %s lists %s", name, got, checksumsName, want))
		}
	}
	// 配布しないはずのファイルがチェックサムに載っていれば、.goreleaser.yaml の設定が想定と異なる。
	for name := range sums {
		if !slices.Contains(archives, name) {
			problems = append(problems, fmt.Sprintf("unexpected entry %s", name))
		}
	}
	if len(problems) > 0 {
		slices.Sort(problems)
		return fmt.Errorf("%s: %s", path, strings.Join(problems, "; "))
	}
	return nil
}

// readChecksums は sha256sum の出力と同じ書式（`<16 進のハッシュ>  <ファイル名>`）のファイルを読み、ファイル名からハッシュへの対応を返す。
func readChecksums(path string) (map[string]string, error) {
	f, err := os.Open(path) //nolint:gosec // 検査の対象として引数で受け取った dist の中のファイルを読む。
	if err != nil {
		return nil, fmt.Errorf("read checksums: %w", err)
	}
	defer f.Close()

	sums := make(map[string]string)
	sc := bufio.NewScanner(f)
	for line := 1; sc.Scan(); line++ {
		text := sc.Text()
		if text == "" {
			continue
		}
		sum, name, ok := strings.Cut(text, "  ")
		if !ok || len(sum) != sha256.Size*2 || name == "" {
			return nil, fmt.Errorf("%s:%d: malformed line %q", path, line, text)
		}
		if _, dup := sums[name]; dup {
			return nil, fmt.Errorf("%s:%d: duplicate entry %s", path, line, name)
		}
		sums[name] = sum
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	return sums, nil
}

// sha256File はファイルの SHA-256 を 16 進の小文字で返す。
func sha256File(path string) (string, error) {
	f, err := os.Open(path) //nolint:gosec // 検査の対象として引数で受け取った dist の中のファイルを読む。
	if err != nil {
		return "", fmt.Errorf("read archive: %w", err)
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", fmt.Errorf("read %s: %w", path, err)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// readBinary は tar.gz のアーカイブの最上位にあるホスト用 CLI（ocicompose）を読み出す。
func readBinary(path string) ([]byte, error) {
	f, err := os.Open(path) //nolint:gosec // 検査の対象として引数で受け取った dist の中のファイルを読む。
	if err != nil {
		return nil, fmt.Errorf("read archive: %w", err)
	}
	defer f.Close()

	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("%s: %s is not in the archive", path, projectName)
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		if hdr.Typeflag != tar.TypeReg || hdr.Name != projectName {
			continue
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			return nil, fmt.Errorf("%s: read %s: %w", path, hdr.Name, err)
		}
		return data, nil
	}
}

// checkBinary はホスト用 CLI に、Go のビルド情報の見出しと、バージョン文字列が wantBinaries 個ずつあるかを確かめる。
func checkBinary(bin []byte, ver string) error {
	var problems []string
	if n := bytes.Count(bin, buildInfoMagic); n != wantBinaries {
		problems = append(problems, fmt.Sprintf("found %d Go build info headers, want %d (host CLI and embedded init binaries)", n, wantBinaries))
	}
	if n := bytes.Count(bin, []byte(ver)); n != wantBinaries {
		problems = append(problems, fmt.Sprintf("found %d occurrences of version %q, want %d", n, ver, wantBinaries))
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "; "))
	}
	return nil
}

// checkVersionCommand はホスト用 CLI を一時ディレクトリに書き出して version サブコマンドを実行し、出力が ver と一致するかを確かめる。
func checkVersionCommand(bin []byte, ver string) error {
	dir, err := os.MkdirTemp("", "checkdist-")
	if err != nil {
		return fmt.Errorf("create temp dir: %w", err)
	}
	defer os.RemoveAll(dir)

	path := filepath.Join(dir, projectName)
	if err := os.WriteFile(path, bin, 0o700); err != nil { //nolint:gosec // 実行するために書き出すので、所有者の実行権限が要る。
		return fmt.Errorf("write binary: %w", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), versionTimeout)
	defer cancel()
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, path, "version") //nolint:gosec // 検査の対象のアーカイブから取り出したホスト用 CLI を実行する。
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("run %s version: %w (stderr: %q)", projectName, err, stderr.String())
	}
	if got := strings.TrimSpace(stdout.String()); got != ver {
		return fmt.Errorf("%s version printed %q, want %q", projectName, got, ver)
	}
	return nil
}
