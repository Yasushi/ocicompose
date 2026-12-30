package image

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// allPullPolicies は、--pull のすべての値に対応する PullPolicy である。
var allPullPolicies = []PullPolicy{PullMissing, PullAlways, PullNever}

// closedPortRef は、レジストリの接続先が閉じたポートになる接頭辞なしの参照である。
// ループバックのポート 1 には待ち受けるプロセスがないので、接続を拒否されてすぐに失敗する。
// Go の HTTP クライアントはループバックのアドレスにプロキシを使わない。
// そのため、外部のレジストリに接続せずに、レジストリから取得しようとしたことを確かめられる。
const closedPortRef = "127.0.0.1:1/ocicompose/test:latest"

// TestParsePullPolicy は、--pull の 3 つの値の解析と、String との往復、未知の値のエラーを確かめる。
func TestParsePullPolicy(t *testing.T) {
	valid := map[string]PullPolicy{"missing": PullMissing, "always": PullAlways, "never": PullNever}
	for s, want := range valid {
		got, err := ParsePullPolicy(s)
		if err != nil {
			t.Errorf("%q の解析に失敗した: %v", s, err)
			continue
		}
		if got != want {
			t.Errorf("%q の解析結果が %v、期待値は %v", s, got, want)
		}
		if got.String() != s {
			t.Errorf("%q を解析して String で戻した値が %q になった", s, got.String())
		}
	}
	// 大文字と小文字を区別し、空文字列も受け付けない。
	for _, s := range []string{"", "Always", "MISSING", " never", "if-not-present"} {
		if got, err := ParsePullPolicy(s); err == nil {
			t.Errorf("%q がエラーにならず、%v になった", s, got)
		}
	}
	// Fetcher のゼロ値の動作を、docs/design.md の既定に合わせる。
	var zero PullPolicy
	if zero != PullMissing {
		t.Errorf("PullPolicy のゼロ値が %v、期待値は %v", zero, PullMissing)
	}
}

// assertEmptyDir は、失敗した取得の一時ファイルが作業ディレクトリに残っていないことを確かめる。
func assertEmptyDir(t *testing.T, dir string) {
	t.Helper()
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("作業ディレクトリを読めなかった: %v", err)
	}
	if len(ents) != 0 {
		t.Errorf("失敗した取得の一時ファイルが作業ディレクトリに残っている: %v", ents)
	}
}

// TestFetchPullWithoutDocker は、PATH に docker がないときの、--pull の値ごとの取得の失敗を確かめる。
// docker CLI がある場合の動作は、E2E テストの TestPull で確かめる。
// PATH を書き換えるので、並列には実行しない。
func TestFetchPullWithoutDocker(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	cases := []struct {
		name string
		pull PullPolicy
		ref  string
		// want はエラーメッセージに含まれるべき文字列、notWant は含まれてはならない文字列である。
		want    []string
		notWant []string
		// notFound は、エラーが exec.ErrNotFound を包むことを期待するかどうかである。
		notFound bool
	}{
		{
			// ローカルを探していないので、ローカルにないとは書かない。
			name: "missing はレジストリに切り替える", pull: PullMissing, ref: closedPortRef,
			want:    []string{"docker command not found in PATH, so the local Docker was not searched; pull from registry"},
			notWant: []string{"not found in the local Docker"},
		},
		{
			name: "never はエラーにする", pull: PullNever, ref: closedPortRef,
			want:     []string{"docker command not found in PATH", "--pull never needs the local Docker"},
			notWant:  []string{"pull from registry"},
			notFound: true,
		},
		{
			// always は docker CLI を探さないので、docker には触れない。
			name: "always はレジストリから取得する", pull: PullAlways, ref: closedPortRef,
			want:    []string{"pull from registry"},
			notWant: []string{"docker command not found", "local Docker"},
		},
		{
			// --pull は docker-daemon: の参照に効かない。
			name: "always でも docker-daemon: はローカルから読む", pull: PullAlways, ref: DaemonPrefix + closedPortRef,
			want:     []string{"docker command not found in PATH"},
			notWant:  []string{"pull from registry"},
			notFound: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			workDir := t.TempDir()
			f := &Fetcher{Platform: linuxAmd64, WorkDir: workDir, BaseDir: t.TempDir(), Pull: tc.pull}
			_, err := f.Fetch(context.Background(), tc.ref)
			if err == nil {
				t.Fatal("エラーにならなかった")
			}
			for _, s := range append([]string{tc.ref}, tc.want...) {
				if !strings.Contains(err.Error(), s) {
					t.Errorf("エラーメッセージに %q が含まれない: %v", s, err)
				}
			}
			for _, s := range tc.notWant {
				if strings.Contains(err.Error(), s) {
					t.Errorf("エラーメッセージに %q が含まれる: %v", s, err)
				}
			}
			if got := errors.Is(err, exec.ErrNotFound); got != tc.notFound {
				t.Errorf("exec.ErrNotFound を包むかどうかが %t、期待値は %t: %v", got, tc.notFound, err)
			}
			assertEmptyDir(t, workDir)
		})
	}
}

// TestFetchPullIndependent は、--pull の値によらず結果が同じになる参照を確かめる。
// docker がない環境でも結果が変わらないことを確かめるために、PATH を空のディレクトリにする。
func TestFetchPullIndependent(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	dir := t.TempDir()
	img := makeImage(t, linuxAmd64, makeLayer(t, file("a", "a")))
	writeArchive(t, dir, "image.tar", img)

	for _, pull := range allPullPolicies {
		t.Run(pull.String(), func(t *testing.T) {
			workDir := t.TempDir()
			f := &Fetcher{Platform: linuxAmd64, WorkDir: workDir, BaseDir: dir, Pull: pull}

			got, err := f.Fetch(context.Background(), ArchivePrefix+"image.tar")
			if err != nil {
				t.Fatalf("docker-archive: を読めなかった: %v", err)
			}
			assertDiffIDs(t, got.Image, img)
			if got.Source != SourceArchive {
				t.Errorf("取得元が %q、期待値は %q", got.Source, SourceArchive)
			}
			if got.DockerNotFound {
				t.Error("docker CLI を使わない参照で DockerNotFound が true になった")
			}

			// 参照の解析は docker CLI の起動より先なので、docker がないことのエラーにはならない。
			_, err = f.Fetch(context.Background(), "Invalid Reference!!")
			if err == nil {
				t.Fatal("解析できない参照がエラーにならなかった")
			}
			if !strings.Contains(err.Error(), "parse reference") {
				t.Errorf("エラーメッセージに parse reference が含まれない: %v", err)
			}
			assertEmptyDir(t, workDir)
		})
	}
}

// TestIsNoSuchImage は、docker image inspect の失敗のうち、イメージがないことを表すものだけを見分けることを確かめる。
// イメージがない場合だけ、--pull missing はレジストリに切り替える。
// 文言は、docker CLI 29.10.2 を各接続先に向けて実行したときの標準エラー出力である。
func TestIsNoSuchImage(t *testing.T) {
	cases := []struct {
		name   string
		stderr string
		want   bool
	}{
		{
			name:   "Docker にイメージがない",
			stderr: "Error response from daemon: No such image: busybox:1.36",
			want:   true,
		},
		{
			// podman の文言は、参照が前にあり、末尾にコロンがない。
			name:   "podman にイメージがない",
			stderr: "Error response from daemon: failed to find image busybox:1.36: docker.io/library/busybox:1.36: No such image",
			want:   true,
		},
		{
			// レジストリに切り替えてはならない失敗である。
			name:   "デーモンに接続できない",
			stderr: "failed to connect to the docker API at unix:///var/run/docker.sock; check if the path is correct and if the daemon is running: dial unix /var/run/docker.sock: connect: no such file or directory",
			want:   false,
		},
		{name: "標準エラー出力が空", stderr: "", want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isNoSuchImage(tc.stderr); got != tc.want {
				t.Errorf("判定が %t、期待値は %t: %q", got, tc.want, tc.stderr)
			}
		})
	}
}
