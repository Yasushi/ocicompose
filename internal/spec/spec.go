// Package spec は統合イメージの起動設定 /.ocicompose/services.json の型と、その読み書きを提供する。
//
// services.json は、ホスト用 CLI（cmd/ocicompose）が build のときに統合イメージへ書き込み、
// イメージ内用バイナリ（cmd/ocicompose-init）が init、run、exec のときに読む。
// 書く側と読む側が別のバイナリなので、両者が同じ型と同じパスを使うように、このパッケージを共有する。
package spec

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"time"
)

// SchemaVersion は、このパッケージが読み書きする services.json の版である。
// フィールドの意味や形を変えたときに上げる。
const SchemaVersion = 1

// 統合イメージの中のパスである。
// 書き込む側（ホスト用 CLI）と読む側（イメージ内用バイナリ）で一致させるため、ここで定義する。
const (
	// Dir は ocicompose が統合イメージに置くファイルのディレクトリである。
	Dir = "/.ocicompose"
	// BinPath はイメージ内用バイナリのパスである。
	BinPath = Dir + "/ocicompose"
	// SpecPath は起動設定 services.json のパスである。
	SpecPath = Dir + "/services.json"
	// RunDir は init が実行時に作るファイルのディレクトリである。
	RunDir = "/run/ocicompose"
	// ReadyPath は全サービスの準備完了を示すファイルのパスである。
	ReadyPath = RunDir + "/ready"
)

// ErrUnsupportedSchemaVersion は、services.json の schemaVersion がないか、SchemaVersion と一致しないことを示す。
var ErrUnsupportedSchemaVersion = errors.New("unsupported schemaVersion")

// Spec は services.json の全体である。
type Spec struct {
	// SchemaVersion は services.json の版である。SchemaVersion 定数と一致しなければならない。
	SchemaVersion int `json:"schemaVersion"`
	// Services はサービスの一覧である。順序は書き出す側が決める。
	Services []Service `json:"services"`
	// Runner はテストコマンドの実行方法である。
	Runner Runner `json:"runner"`
}

// Runner はテストコマンドの実行方法である。
type Runner struct {
	// User はテストコマンドを動かすユーザーである。空なら root で、ケーパビリティは落とす。
	User string `json:"user,omitempty"`
	// Privileged が true なら、テストコマンドのケーパビリティを落とさない（x-ocicompose.privileged）。
	Privileged bool `json:"privileged,omitempty"`
}

// Service は 1 つのサービスの起動設定である。
type Service struct {
	// Name はサービス名である。
	Name string `json:"name"`
	// Root はサービスの rootfs の位置である（例：/svc/db）。
	Root string `json:"root"`
	// Argv は起動するコマンドの引数である。
	// イメージの ENTRYPOINT と CMD を compose の値で上書きした結果を入れる。
	Argv []string `json:"argv"`
	// Env は KEY=VALUE の形の環境変数である。
	// イメージの ENV に compose の environment を重ねた結果を入れる。
	Env []string `json:"env"`
	// WorkDir は作業ディレクトリである。
	WorkDir string `json:"workDir,omitempty"`
	// User はサービスを動かすユーザーである。
	User string `json:"user,omitempty"`
	// DependsOn は、依存するサービス名と、その起動を待つ条件である。
	DependsOn map[string]Condition `json:"dependsOn,omitempty"`
	// Health はヘルスチェックである。nil ならヘルスチェックをしない。
	Health *Health `json:"health,omitempty"`
}

// Condition は depends_on の起動を待つ条件である。
type Condition string

const (
	// ConditionStarted は、依存先のサービスが起動したら待ちを終える条件である。
	ConditionStarted Condition = "service_started"
	// ConditionHealthy は、依存先のサービスのヘルスチェックが成功したら待ちを終える条件である。
	ConditionHealthy Condition = "service_healthy"
)

// Health はヘルスチェックの設定である。
type Health struct {
	// Test はヘルスチェックのコマンドの引数である。
	// compose の CMD と CMD-SHELL の形は、書き出す前に実行する引数へ解決しておく。
	Test []string `json:"test"`
	// Interval はヘルスチェックを実行する間隔である。
	Interval Duration `json:"interval"`
	// Timeout は 1 回のヘルスチェックの制限時間である。
	Timeout Duration `json:"timeout"`
	// StartPeriod は、失敗を数えない起動直後の猶予である。
	StartPeriod Duration `json:"startPeriod,omitempty"`
}

// Duration は JSON で time.Duration.String の形式の文字列（例："2s"、"1m30s"）として読み書きする時間である。
// services.json を人が読んで、どのような設定で作ったイメージかを調べられるように、数値ではなく文字列にする。
type Duration time.Duration

// MarshalJSON は時間を time.Duration.String の形式の文字列として書き出す。
func (d Duration) MarshalJSON() ([]byte, error) {
	return json.Marshal(time.Duration(d).String())
}

// UnmarshalJSON は time.ParseDuration で解析できる文字列を読み込む。
// 文字列でない値、解析できない文字列、負の値はエラーにする。
func (d *Duration) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return fmt.Errorf("duration must be a string: %w", err)
	}
	v, err := time.ParseDuration(s)
	if err != nil {
		return fmt.Errorf("invalid duration %q: %w", s, err)
	}
	if v < 0 {
		return fmt.Errorf("duration must not be negative: %q", s)
	}
	*d = Duration(v)
	return nil
}

// Marshal は s を services.json の形のバイト列にする。
//
// 2 空白で字下げした JSON の末尾に改行を付けて返す。
// マップのキーは encoding/json が並べ替えるので、同じ値からは同じバイト列ができる。
// スライスの順序は呼び出し側が決める。
// s.SchemaVersion が SchemaVersion と一致しなければエラーにする。版を設定し忘れたイメージを作らないためである。
func Marshal(s *Spec) ([]byte, error) {
	if s == nil {
		return nil, errors.New("spec must not be nil")
	}
	if s.SchemaVersion != SchemaVersion {
		return nil, fmt.Errorf("%w: got %d, want %d", ErrUnsupportedSchemaVersion, s.SchemaVersion, SchemaVersion)
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	// ヘルスチェックのコマンドなどに含まれる &、<、> を & などに置き換えず、人が読める形で残す。
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	// Encoder.Encode は末尾に改行を付ける。
	if err := enc.Encode(s); err != nil {
		return nil, fmt.Errorf("encode spec: %w", err)
	}
	return buf.Bytes(), nil
}

// Decode は r から services.json を読み込む。
//
// 次の場合はエラーにする。
//   - schemaVersion がない、または SchemaVersion と一致しない（ErrUnsupportedSchemaVersion を包む）
//   - 未知のキーがある
//   - 時間の文字列が解析できない、または負である
//   - JSON の値のあとに、さらに値が続く
//
// サービス名の重複など、中身の意味の検査はしない。書き出す側の compose の解析で検査するためである。
func Decode(r io.Reader) (*Spec, error) {
	// 入力全体が 1 つの JSON の値であることを先に確かめる。
	dec := json.NewDecoder(r)
	var raw json.RawMessage
	if err := dec.Decode(&raw); err != nil {
		return nil, fmt.Errorf("decode spec: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		if err != nil {
			return nil, fmt.Errorf("decode spec: unexpected data after JSON value: %w", err)
		}
		return nil, errors.New("decode spec: unexpected data after JSON value")
	}

	// 版を先に確かめる。新しい版の services.json はフィールドが増えている可能性があり、
	// 未知のキーのエラーより、版が対応していないことを伝えるほうが原因を特定しやすいためである。
	var header struct {
		SchemaVersion int `json:"schemaVersion"`
	}
	if err := json.Unmarshal(raw, &header); err != nil {
		return nil, fmt.Errorf("decode spec: %w", err)
	}
	if header.SchemaVersion != SchemaVersion {
		return nil, fmt.Errorf("%w: got %d, want %d", ErrUnsupportedSchemaVersion, header.SchemaVersion, SchemaVersion)
	}

	// 版が一致したら、未知のキーを許さずに全体を読む。
	strict := json.NewDecoder(bytes.NewReader(raw))
	strict.DisallowUnknownFields()
	var s Spec
	if err := strict.Decode(&s); err != nil {
		return nil, fmt.Errorf("decode spec: %w", err)
	}
	return &s, nil
}

// Load は path にある services.json を読み込む。検査の内容は Decode と同じである。
func Load(path string) (*Spec, error) {
	// path は呼び出し側が決める services.json の位置であり、任意のファイルを読む意図がある。
	f, err := os.Open(path) //nolint:gosec // 読むファイルのパスは呼び出し側が指定するものである
	if err != nil {
		return nil, fmt.Errorf("open spec: %w", err)
	}
	defer func() {
		// 読み込み専用で開いたので、閉じるときのエラーは結果に影響しない。
		_ = f.Close()
	}()
	s, err := Decode(f)
	if err != nil {
		return nil, fmt.Errorf("load %s: %w", path, err)
	}
	return s, nil
}
