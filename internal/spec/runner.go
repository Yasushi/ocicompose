package spec

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"os"
)

// RunnerUser.Source の値である。init がテストコマンドのユーザーの指定をどこから取ったかを表す。
const (
	// RunnerSourceEnv は、コンテナの環境変数 RunnerUserEnv の値を使ったことを示す。
	RunnerSourceEnv = RunnerUserEnv
	// RunnerSourceImage は、services.json の runner.user の値を使ったことを示す。
	// build が x-ocicompose.user と runner イメージの USER を 1 つの値にまとめるので、どちらから来た値かは区別しない。
	RunnerSourceImage = "image"
	// RunnerSourceDefault は、どちらの指定もなく、root を使ったことを示す。
	RunnerSourceDefault = "default"
)

// RunnerUser は、init が決めたテストコマンドのユーザーのファイル（RunnerUserPath）の中身である。
//
// 指定ではなく、解決した結果（uid、gid、補助グループ、ホームディレクトリ）を持つ。
// run が /etc/passwd を読み直さないようにするためである。
// uid 0 のテストコマンドは、ケーパビリティがなくても root 所有の /etc/passwd を書き換えられるので、run が読み直すとユーザーを変えられる。
type RunnerUser struct {
	// Source は指定の出所である。RunnerSourceEnv、RunnerSourceImage、RunnerSourceDefault のどれかである。
	Source string `json:"source"`
	// Spec は解決に使った指定である。Source が RunnerSourceDefault なら空文字列である。
	Spec string `json:"spec"`
	// UID はテストコマンドの uid である。
	UID uint32 `json:"uid"`
	// GID はテストコマンドの gid である。
	GID uint32 `json:"gid"`
	// Groups は補助グループの gid である。nil は空の配列 [] として書き出す。
	Groups []uint32 `json:"groups"`
	// Name は /etc/passwd のエントリーの名前である。エントリーがなければ空である。
	Name string `json:"name,omitempty"`
	// Home はホームディレクトリである。run は、UID が 0 でなく Home が空でなければ、HOME をこの値にする。
	Home string `json:"home,omitempty"`
}

// checkSource は、u.Source が定義済みの値であることを確かめる。
func (u RunnerUser) checkSource() error {
	switch u.Source {
	case RunnerSourceEnv, RunnerSourceImage, RunnerSourceDefault:
		return nil
	default:
		return fmt.Errorf("unknown source %q: must be %q, %q or %q", u.Source, RunnerSourceEnv, RunnerSourceImage, RunnerSourceDefault)
	}
}

// WriteRunnerUser は、u を JSON として path に書く。path にファイルがすでにあれば置き換える。
//
// 同じディレクトリの一時ファイル <path>.tmp に書いてから、rename で置き換える。run が書きかけのファイルを読まないようにするためである。
// パーミッションは umask に関係なく 0644 にする。docker exec -u などで root 以外から呼ばれた run も読めるようにするためである。
// u.Source が定義済みの値でなければ、エラーにする。書き出しても LoadRunnerUser が読めないためである。
func WriteRunnerUser(path string, u RunnerUser) error {
	if err := u.checkSource(); err != nil {
		return fmt.Errorf("encode runner user: %w", err)
	}
	b, err := json.Marshal(u, jsontext.WithIndent("  "))
	if err != nil {
		return fmt.Errorf("encode runner user: %w", err)
	}
	tmp := path + ".tmp"
	// 前回の書き込みが途中で止まると、一時ファイルが残る。O_EXCL で作れるように消しておく。
	if err = os.Remove(tmp); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("write runner user: %w", err)
	}
	if err = writeNewFile(tmp, append(b, '\n'), 0o644); err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("write runner user: %w", err)
	}
	return nil
}

// writeNewFile は、path にファイルを新しく作って data を書き、umask に関係なくパーミッションを perm にする。
// path にファイルがすでにあればエラーにする。
func writeNewFile(path string, data []byte, perm fs.FileMode) (err error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm) //nolint:gosec // G304: 書き出し先は呼び出し側が決める
	if err != nil {
		return err
	}
	defer func() {
		if cerr := f.Close(); err == nil {
			err = cerr
		}
	}()
	if _, err = f.Write(data); err != nil {
		return err
	}
	return f.Chmod(perm)
}

// LoadRunnerUser は、path にあるテストコマンドのユーザーのファイルを読む。
//
// ファイルがなければ、fs.ErrNotExist を包んだエラーを返す。呼び出し側は errors.Is でファイルの有無を判別する。
// 未知のキー、キーの重複、定義済みの値でない source はエラーにする。
func LoadRunnerUser(path string) (RunnerUser, error) {
	b, err := os.ReadFile(path) //nolint:gosec // G304: 読むファイルは呼び出し側が決める
	if err != nil {
		return RunnerUser{}, fmt.Errorf("read runner user: %w", err)
	}
	var u RunnerUser
	if err = json.Unmarshal(b, &u, json.RejectUnknownMembers(true)); err != nil {
		return RunnerUser{}, fmt.Errorf("decode runner user %s: %w", path, err)
	}
	if err = u.checkSource(); err != nil {
		return RunnerUser{}, fmt.Errorf("decode runner user %s: %w", path, err)
	}
	return u, nil
}
