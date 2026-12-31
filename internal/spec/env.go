package spec

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"os"
	"strings"
)

// ServiceEnv は、init が決めたサービスの環境変数のファイル（ServiceEnvPath）の中身である。
//
// init は、services.json の Env に起動時のコンテナの環境変数（RuntimeEnv の名前のもの）を適用した結果を書く。
// HOME は補わない。exec は HOME を補わずにコマンドを実行するので、exec が使う値をそのまま書くためである。
// exec はこのファイルを読み、サービスと同じ起動時の値でコマンドを実行する。
type ServiceEnv struct {
	// Env は KEY=VALUE の形の環境変数である。
	// nil は空の配列 [] として書き出し、読み込むと空のスライスになる。
	Env []string `json:"env"`
}

// ServiceEnvPath は、サービス名 name のサービスの環境変数のファイルの位置（EnvDir/<name>.json）を返す。
// name の検査はしない。サービス名は compose ファイルの解析で検査するためである。
func ServiceEnvPath(name string) string {
	return EnvDir + "/" + name + ".json"
}

// WriteServiceEnv は、env を ServiceEnv の JSON として path に書く。
//
// ファイルは新しく作り、パーミッションを 0600 にする。値にパスワードを含みうるためである。
// path にファイルがすでにあればエラーにする。init は EnvDir を作り直してから書くので、ファイルがあるのは想定外の状態である。
// 文字列に UTF-8 として不正なバイト列が含まれる場合もエラーにする。U+FFFD に置き換えて書くと、サービスと exec で値が一致しなくなるためである。
func WriteServiceEnv(path string, env []string) (err error) {
	b, err := json.Marshal(ServiceEnv{Env: env}, jsontext.WithIndent("  "))
	if err != nil {
		return fmt.Errorf("encode service env: %w", err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // G304: 書き出し先は呼び出し側が ServiceEnvPath で決める
	if err != nil {
		return fmt.Errorf("write service env: %w", err)
	}
	defer func() {
		if cerr := f.Close(); cerr != nil && err == nil {
			err = fmt.Errorf("write service env: %w", cerr)
		}
	}()
	if _, err = f.Write(append(b, '\n')); err != nil {
		return fmt.Errorf("write service env: %w", err)
	}
	return nil
}

// LoadServiceEnv は、path にあるサービスの環境変数のファイルを読み、その Env を返す。
//
// ファイルがなければ、fs.ErrNotExist を包んだエラーを返す。呼び出し側は errors.Is でファイルの有無を判別する。
// 未知のキー、キーの重複、UTF-8 として不正なバイト列、JSON の値のあとに続く空白以外のデータはエラーにする。
func LoadServiceEnv(path string) ([]string, error) {
	b, err := os.ReadFile(path) //nolint:gosec // G304: 読むファイルは呼び出し側が ServiceEnvPath で決める
	if err != nil {
		return nil, fmt.Errorf("read service env: %w", err)
	}
	var v ServiceEnv
	if err := json.Unmarshal(b, &v, json.RejectUnknownMembers(true)); err != nil {
		return nil, fmt.Errorf("decode service env %s: %w", path, err)
	}
	if v.Env == nil {
		v.Env = []string{}
	}
	return v.Env, nil
}

// LookupEnv は、KEY=VALUE の形の環境変数の並び env の中で、最初に現れる key の値を返す。
// glibc の getenv と同じく、同じ名前が複数あれば最初のものを使う。
// key がなければ、空文字列と false を返す。値が空文字列の変数は、定義されている変数として空文字列と true を返す。
// init と run、exec が、サービスやテストコマンドに渡す環境変数から PATH などを読むのに使う。
func LookupEnv(env []string, key string) (string, bool) {
	prefix := key + "="
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, prefix); ok {
			return v, true
		}
	}
	return "", false
}
