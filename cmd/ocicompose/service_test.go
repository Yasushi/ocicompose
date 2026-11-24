package main

import (
	"slices"
	"testing"

	"github.com/Yasushi/ocicompose/internal/compose"
)

// sp は文字列のポインタを返す。compose.EnvVar と compose.EnvFileVar の Value の期待値を書くために使う。
func sp(s string) *string {
	return &s
}

// TestServiceEnv は、イメージの ENV、env_file、environment の合成の優先順位と並びを確かめる。
// 優先順位は、低い順に、イメージの ENV、env_file（同じ名前ならあとに読んだもの）、environment である。
func TestServiceEnv(t *testing.T) {
	tests := []struct {
		name        string
		image       []string
		envFile     []compose.EnvFileVar
		environment []compose.EnvVar
		want        []string
	}{
		{
			name: "すべて空",
			want: nil,
		},
		{
			// 同じファイルの中の重複も、複数のファイルにまたがる重複も、あとに読んだものが優先する。
			// 並びは最初に現れた位置である。
			name: "env_file の重複",
			envFile: []compose.EnvFileVar{
				{Name: "DUP", Value: sp("one")},
				{Name: "A", Value: sp("a")},
				{Name: "DUP", Value: sp("two")},
				{Name: "INFILE_DUP", Value: sp("a")},
				{Name: "INFILE_DUP", Value: sp("b")},
			},
			want: []string{"DUP=two", "A=a", "INFILE_DUP=b"},
		},
		{
			// environment は env_file より優先する。environment にだけある変数は末尾に加える。
			name:        "environment による上書き",
			envFile:     []compose.EnvFileVar{{Name: "OVR", Value: sp("from-env-file")}, {Name: "KEEP", Value: sp("k")}},
			environment: []compose.EnvVar{{Name: "NEW", Value: sp("n")}, {Name: "OVR", Value: sp("from-environment")}},
			want:        []string{"OVR=from-environment", "KEEP=k", "NEW=n"},
		},
		{
			// environment に値なしで書いた変数は、env_file の値を焼き込まない。
			// 0012 の出力 A で、docker compose も NULLOVR をコンテナに渡さなかった。
			name:        "値なしの environment",
			envFile:     []compose.EnvFileVar{{Name: "NULLOVR", Value: sp("from-env-file")}, {Name: "A", Value: sp("a")}},
			environment: []compose.EnvVar{{Name: "NULLOVR"}},
			want:        []string{"A=a"},
		},
		{
			// 値なしの environment が env_file の値を落としても、イメージの ENV の値は残す。
			name:        "値なしの environment とイメージの ENV",
			image:       []string{"PATH=/bin", "NULLOVR=from-image"},
			envFile:     []compose.EnvFileVar{{Name: "NULLOVR", Value: sp("from-env-file")}},
			environment: []compose.EnvVar{{Name: "NULLOVR"}},
			want:        []string{"PATH=/bin", "NULLOVR=from-image"},
		},
		{
			// env_file の値なしの変数は加えず、イメージの ENV の値を残す。
			// env_file の値なしの変数のあとに同じ名前の値のある変数を読めば、その値を使う。
			name:    "env_file の値なしの変数",
			image:   []string{"INH=from-image"},
			envFile: []compose.EnvFileVar{{Name: "INH"}, {Name: "LATER"}, {Name: "LATER", Value: sp("v")}},
			want:    []string{"INH=from-image", "LATER=v"},
		},
		{
			// env_file に値のある変数のあとに同じ名前の値なしの変数を読めば、値なしになり、焼き込まない。
			// 同じ名前ならあとに読んだものが優先するという規則を、値なしの変数にも当てはめる。
			name:    "env_file の値のある変数のあとの値なしの変数",
			envFile: []compose.EnvFileVar{{Name: "A", Value: sp("1")}, {Name: "A"}},
			want:    []string{},
		},
		{
			// env_file はイメージの ENV より優先し、イメージの ENV の位置で値を置き換える。新しい名前の変数は末尾に加える。
			name:        "イメージの ENV との優先順位",
			image:       []string{"PATH=/bin", "IMG=i", "BOTH=image"},
			envFile:     []compose.EnvFileVar{{Name: "BOTH", Value: sp("env-file")}, {Name: "IMG", Value: sp("env-file")}, {Name: "F", Value: sp("f")}},
			environment: []compose.EnvVar{{Name: "BOTH", Value: sp("environment")}},
			want:        []string{"PATH=/bin", "IMG=env-file", "BOTH=environment", "F=f"},
		},
		{
			// KEY= の空文字列は、値なしとは区別し、空文字列の値として焼き込む。
			name:    "空文字列の値",
			image:   []string{"E=image"},
			envFile: []compose.EnvFileVar{{Name: "E", Value: sp("")}},
			want:    []string{"E="},
		},
		{
			// env_file の値は展開せずに使う。展開は 0016 で加える。
			name:    "展開しない",
			envFile: []compose.EnvFileVar{{Name: "X", Value: sp("${HOME}"), Expand: true}},
			want:    []string{"X=${HOME}"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := serviceEnv(tt.image, tt.envFile, tt.environment)
			if !slices.Equal(got, tt.want) {
				t.Errorf("合成した環境変数が %q、期待値は %q", got, tt.want)
			}
		})
	}
}

// TestServiceEnvDoesNotModifyImage は、serviceEnv がイメージの ENV のスライスを書き換えないことを確かめる。
// イメージの設定は、取得したイメージから読んだ値であり、ほかの処理と共有しうるためである。
func TestServiceEnvDoesNotModifyImage(t *testing.T) {
	image := []string{"A=image"}
	serviceEnv(image, []compose.EnvFileVar{{Name: "A", Value: sp("env-file")}}, nil)
	if !slices.Equal(image, []string{"A=image"}) {
		t.Errorf("イメージの ENV が書き換えられた: %q", image)
	}
}
