// Package spec は統合イメージの起動設定 /.ocicompose/services.json の型と、その読み書きを提供する。
//
// services.json は、ホスト用 CLI（cmd/ocicompose）が build のときに統合イメージへ書き込み、
// イメージ内用バイナリ（cmd/ocicompose-init）が init、run、exec のときに読む。
// 書く側と読む側が別のバイナリなので、両者が同じ型と同じパスを使うように、このパッケージを共有する。
package spec

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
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
	// LinkPath は、BinPath へのシンボリックリンクのパスである。
	// docker exec でイメージ内用バイナリを短いパスで呼べるようにするために置く。
	LinkPath = "/oc"
	// SpecPath は起動設定 services.json のパスである。
	SpecPath = Dir + "/services.json"
	// SvcDir は、サービスの rootfs を置くディレクトリである。サービスの rootfs は SvcDir/<サービス名> に置く。
	SvcDir = "/svc"
	// RunDir は init が実行時に作るファイルのディレクトリである。
	RunDir = "/run/ocicompose"
	// ReadyPath は全サービスの準備完了を示すファイルのパスである。
	ReadyPath = RunDir + "/ready"
	// EnvDir は、init が決めたサービスの環境変数のファイルを置くディレクトリである。
	// ファイルは EnvDir/<サービス名>.json に置く（ServiceEnvPath）。
	EnvDir = RunDir + "/env"
	// RunnerUserPath は、init が決めたテストコマンドのユーザーのファイル（RunnerUser）のパスである。
	RunnerUserPath = RunDir + "/runner.json"
	// RunnerHomePath は、テストコマンドの uid が /etc/passwd にないときに、init が用意するホームディレクトリのパスである。
	RunnerHomePath = RunDir + "/home"
)

// RunnerUserEnv は、テストコマンドのユーザーを起動時に上書きする、コンテナの環境変数の名前である。
// ユーザーを決めるのは init だけである。run は、値が使われないことを警告するためにだけ読む。
const RunnerUserEnv = "OCICOMPOSE_USER"

// DefaultReadyTimeout は、準備完了を待つ時間の既定値である。
// init が準備完了を待つ時間（環境変数 OCICOMPOSE_READY_TIMEOUT が未設定か空文字列のとき）と、
// run と wait の --timeout の既定値に使う。init と run、wait で既定値を一致させるため、両者が使うこのパッケージで定義する。
// OCICOMPOSE_READY_TIMEOUT を指定しても、run と wait の既定値は変わらない。
const DefaultReadyTimeout = 3 * time.Minute

// ServiceRoot は、サービス名 name のサービスの rootfs の位置（SvcDir/<name>）を返す。
// name の検査はしない。サービス名は compose ファイルの解析で検査するためである。
func ServiceRoot(name string) string {
	return SvcDir + "/" + name
}

// ErrUnsupportedSchemaVersion は、services.json の schemaVersion がないか、SchemaVersion と一致しないことを示す。
var ErrUnsupportedSchemaVersion = errors.New("unsupported schemaVersion")

// Spec は services.json の全体である。
//
// 省略できるフィールドの JSON タグは、型によって omitempty と omitzero を使い分ける。
// encoding/json/v2 の omitempty は、JSON として空の値（""、null、[]、{}）になるフィールドだけを省き、false、0、"0s" は省かない。
//   - bool、int、Duration のフィールドは omitzero で省く。
//   - マップのフィールドは omitempty で省く。omitzero は nil のマップだけを省き、nil ではない空のマップを {} として書き出すためである。
//     omitempty は、nil のマップと空のマップの両方を省く。
//   - 文字列とポインタのフィールドは、omitempty と omitzero のどちらでも出力が同じなので、マップと同じ omitempty に揃える。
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
	// User は、起動時に OCICOMPOSE_USER の指定がない場合に、init がテストコマンドのユーザーとして使う値である。
	// 空なら root で、ケーパビリティは落とす。run はこの値を使わず、init が書いた RunnerUserPath を読む。
	User string `json:"user,omitempty"`
	// Privileged が true なら、テストコマンドのケーパビリティを落とさない（x-ocicompose.privileged）。
	Privileged bool `json:"privileged,omitzero"`
}

// Service は 1 つのサービスの起動設定である。
type Service struct {
	// Name はサービス名である。
	Name string `json:"name"`
	// Root はサービスの rootfs の位置である（例：/svc/db）。
	Root string `json:"root"`
	// Argv は起動するコマンドの引数である。
	// イメージの ENTRYPOINT と CMD を compose の値で上書きした結果を入れる。
	// nil は空の配列 [] として書き出し、読み込むと空のスライスになる。
	Argv []string `json:"argv"`
	// Env は KEY=VALUE の形の環境変数である。
	// イメージの ENV に compose の env_file と environment を重ねた結果を入れる。
	// build に --no-bake-env を付けた場合は、compose の値を重ねず、イメージの ENV だけを入れる。
	// nil は空の配列 [] として書き出し、読み込むと空のスライスになる。
	// 値なしの変数（RuntimeEnv）は含めない。イメージの ENV に同じ名前の変数があれば、その値が残る。
	Env []string `json:"env"`
	// RuntimeEnv は、compose に値なしで書いた変数の名前である。
	// build に --no-bake-env を付けた場合は、env_file と environment に書いたすべての変数の名前である。
	// init は、起動時のコンテナの環境変数のうち、ここに名前がある変数をサービスの環境変数に加える（docs/design.md の「起動時の環境変数」）。
	// 名前は、build が env_file と environment を合成したときに最初に現れた順に並べる。
	// 空なら書き出さない。
	RuntimeEnv []string `json:"runtimeEnv,omitempty"`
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
// JSON では ConditionStarted と ConditionHealthy のどちらかの文字列だけを読み書きし、それ以外の値はエラーにする。
type Condition string

const (
	// ConditionStarted は、依存先のサービスが起動したら待ちを終える条件である。
	ConditionStarted Condition = "service_started"
	// ConditionHealthy は、依存先のサービスのヘルスチェックが成功したら待ちを終える条件である。
	ConditionHealthy Condition = "service_healthy"
)

// valid は c が ConditionStarted と ConditionHealthy のどちらかであるかどうかを返す。
func (c Condition) valid() bool {
	return c == ConditionStarted || c == ConditionHealthy
}

// errUnknownCondition は、c が ConditionStarted と ConditionHealthy のどちらでもないことを示すエラーを返す。
// メッセージには、読んだ値と受け入れる 2 つの値を含める。利用者がメッセージだけから修正後の値を決められるようにするためである。
func errUnknownCondition(c Condition) error {
	return fmt.Errorf("unknown dependsOn condition %q: must be %q or %q", string(c), ConditionStarted, ConditionHealthy)
}

// MarshalJSON は条件を文字列として書き出す。
// ConditionStarted と ConditionHealthy 以外の値はエラーにする。
// UnmarshalJSON はそれらの値を拒否するので、書き出すと Decode が読めない services.json になるためである。
func (c Condition) MarshalJSON() ([]byte, error) {
	if !c.valid() {
		return nil, errUnknownCondition(c)
	}
	return json.Marshal(string(c))
}

// UnmarshalJSON は ConditionStarted と ConditionHealthy のどちらかの文字列を読み込む。
// 文字列でない値と、ConditionStarted と ConditionHealthy 以外の文字列はエラーにする。
// null は空文字列として読むので、未知の条件としてエラーになる。
func (c *Condition) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return fmt.Errorf("dependsOn condition must be a string: %w", err)
	}
	v := Condition(s)
	if !v.valid() {
		return errUnknownCondition(v)
	}
	*c = v
	return nil
}

// Health はヘルスチェックの設定である。
type Health struct {
	// Test はヘルスチェックのコマンドの引数である。
	// compose の CMD と CMD-SHELL の形は、書き出す前に実行する引数へ解決しておく。
	Test []string `json:"test"`
	// Interval はヘルスチェックを実行する間隔である。
	Interval Duration `json:"interval"`
	// Timeout は 1 回のヘルスチェックの制限時間である。
	Timeout Duration `json:"timeout"`
	// StartPeriod は、サービスを起動した直後の、ヘルスチェックの失敗を数えない期間の長さである。
	// サービスを起動してから StartPeriod が経つ前に起動したヘルスチェックは、失敗しても Retries の回数に数えない。
	// この期間にヘルスチェックが成功した場合は、期間を過ぎてから成功した場合と同じく、サービスを healthy にする。
	StartPeriod Duration `json:"startPeriod,omitzero"`
	// Retries は、ヘルスチェックが何回続けて失敗したらサービスを unhealthy とするかを表す。
	// 0 は回数の上限がないことを表し、失敗が続いても unhealthy にしない。負の値は不正である。
	Retries int `json:"retries,omitzero"`
}

// Duration は JSON で time.Duration.String の形式の文字列（例："2s"、"1m30s"）として読み書きする時間である。
// services.json を人が読んで、どのような設定で作ったイメージかを調べられるように、数値ではなく文字列にする。
type Duration time.Duration

// MarshalJSON は時間を time.Duration.String の形式の文字列として書き出す。
// 負の値はエラーにする。
// UnmarshalJSON は負の値を拒否するので、書き出すと Decode が読めない services.json になるためである。
func (d Duration) MarshalJSON() ([]byte, error) {
	if d < 0 {
		return nil, fmt.Errorf("duration must not be negative: %q", time.Duration(d).String())
	}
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
// encoding/json/v2 で、2 空白で字下げした JSON を書き出し、末尾に改行を付けて返す。
// マップのキーは json.Deterministic(true) で並べ替えるので、同じ値からは同じバイト列ができる。
// スライスの順序は呼び出し側が決める。
// &、<、> などの文字は HTML 向けにエスケープしない（encoding/json/v2 の標準の動作）。
// nil のスライスは null ではなく空の配列 [] として書き出す（encoding/json/v2 の標準の動作）。
//
// 次の場合はエラーにする。
//   - s が nil である
//   - s.SchemaVersion と SchemaVersion が不一致である（ErrUnsupportedSchemaVersion を包む）。
//     版を設定し忘れたイメージを作らないためである
//   - 時間が負である。Decode が読めない services.json になるためである
//   - ヘルスチェックの Retries が負である。Decode が読めない services.json になるためである
//   - RuntimeEnv の名前が空である、= を含む、または同じサービスの中で重複する。Decode が読めない services.json になるためである
//   - 依存の条件が ConditionStarted と ConditionHealthy のどちらでもない。Decode が読めない services.json になるためである
//   - 文字列に UTF-8 として不正なバイト列が含まれる。
//     U+FFFD に置き換えて書き出すと、compose に書いた値と異なる値が統合イメージに入るためである
func Marshal(s *Spec) ([]byte, error) {
	if s == nil {
		return nil, errors.New("spec must not be nil")
	}
	if s.SchemaVersion != SchemaVersion {
		return nil, fmt.Errorf("%w: got %d, want %d", ErrUnsupportedSchemaVersion, s.SchemaVersion, SchemaVersion)
	}
	if err := check(s); err != nil {
		return nil, fmt.Errorf("encode spec: %w", err)
	}
	b, err := json.Marshal(s, json.Deterministic(true), jsontext.WithIndent("  "))
	if err != nil {
		return nil, fmt.Errorf("encode spec: %w", err)
	}
	return append(b, '\n'), nil
}

// Decode は r から services.json を読み込む。
//
// encoding/json/v2 で読み込み、キーは大文字と小文字を区別して対応付ける。
// 次の場合はエラーにする。
//   - schemaVersion がない、または SchemaVersion と不一致である（ErrUnsupportedSchemaVersion を包む）。
//     大文字と小文字だけが違うキー（"SchemaVersion" など）は schemaVersion として扱わないので、版がない場合にあたる
//   - 未知のキーがある。大文字と小文字だけが違うキー（"WorkDir" など）も未知のキーとして扱う
//   - 同じオブジェクトの中に同じキーが重複している
//   - 時間が文字列でない、時間の文字列が解析できない、または時間が負である
//   - ヘルスチェックの retries が整数でない、または負である
//   - runtimeEnv の名前が空である、= を含む、または同じサービスの中で重複する
//   - 依存の条件が ConditionStarted と ConditionHealthy のどちらでもない
//   - 文字列に UTF-8 として不正なバイト列が含まれる。U+FFFD に置き換えて読むことはしない
//   - JSON の値のあとに、空白以外のデータが続く
//
// サービス名の重複など、複数の値を突き合わせる中身の意味の検査はしない。書き出す側の compose の解析で検査するためである。
func Decode(r io.Reader) (*Spec, error) {
	b, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("read spec: %w", err)
	}

	// 版を先に確かめる。新しい版の services.json はフィールドが増えている可能性があり、
	// 未知のキーのエラーより、版が対応していないことを伝えるほうが原因を特定しやすいためである。
	// この読み込みは未知のキーを許す。
	// JSON の構文の誤り、キーの重複、UTF-8 として不正なバイト列、末尾に続くデータは、この時点で encoding/json/v2 がエラーにする。
	var header struct {
		SchemaVersion int `json:"schemaVersion"`
	}
	if err := json.Unmarshal(b, &header); err != nil {
		return nil, fmt.Errorf("decode spec: %w", err)
	}
	if header.SchemaVersion != SchemaVersion {
		return nil, fmt.Errorf("%w: got %d, want %d", ErrUnsupportedSchemaVersion, header.SchemaVersion, SchemaVersion)
	}

	// 版が一致したら、未知のキーを許さずに全体を読む。
	var s Spec
	if err := json.Unmarshal(b, &s, json.RejectUnknownMembers(true)); err != nil {
		return nil, fmt.Errorf("decode spec: %w", err)
	}
	if err := check(&s); err != nil {
		return nil, fmt.Errorf("decode spec: %w", err)
	}
	return &s, nil
}

// check は、Marshal と Decode で共通の、サービスごとの値の検査を行う。
// メッセージにはサービス名を含め、どのサービスの設定かを特定できるようにする。
//
//   - ヘルスチェックの Retries が負でないこと。負の Retries は、0（上限なし）とも正の回数とも解釈できないためである。
//   - RuntimeEnv の名前が空でなく、= を含まず、同じサービスの中で重複しないこと。
//     init は名前に = を付けてコンテナの環境変数を探すので、空の名前と = を含む名前は意図しない変数に一致する。
//     重複は、build が名前を一意にして書き出すので、手で書き換えた services.json でだけ起きる。
func check(s *Spec) error {
	for _, svc := range s.Services {
		if svc.Health != nil && svc.Health.Retries < 0 {
			return fmt.Errorf("service %q: health retries must not be negative: %d", svc.Name, svc.Health.Retries)
		}
		seen := make(map[string]bool, len(svc.RuntimeEnv))
		for _, name := range svc.RuntimeEnv {
			switch {
			case name == "":
				return fmt.Errorf("service %q: runtimeEnv name must not be empty", svc.Name)
			case strings.Contains(name, "="):
				return fmt.Errorf("service %q: runtimeEnv name must not contain '=': %q", svc.Name, name)
			case seen[name]:
				return fmt.Errorf("service %q: duplicate runtimeEnv name %q", svc.Name, name)
			}
			seen[name] = true
		}
	}
	return nil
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
