package version

import "testing"

// TestResolve は、埋め込み値とビルド情報の値の組み合わせごとに、採用されるバージョン文字列を確かめる。
func TestResolve(t *testing.T) {
	cases := []struct {
		name      string
		embedded  string
		buildInfo string
		want      string
	}{
		// リンク時に埋め込んだ値は、ビルド情報より優先する。
		{name: "埋め込み値を優先する", embedded: "v1.2.3", buildInfo: "v0.0.1", want: "v1.2.3"},
		// 埋め込み値がなければ、ビルド情報のモジュールバージョンを使う。
		{name: "ビルド情報のバージョンを使う", embedded: "", buildInfo: "v0.0.1", want: "v0.0.1"},
		// "(devel)" は版を表さないので、"dev" にする。
		{name: "(devel) は dev にする", embedded: "", buildInfo: "(devel)", want: "dev"},
		// どちらもなければ "dev" にする。
		{name: "どちらもなければ dev にする", embedded: "", buildInfo: "", want: "dev"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := resolve(tc.embedded, tc.buildInfo); got != tc.want {
				t.Errorf("resolve(%q, %q) = %q、期待値は %q", tc.embedded, tc.buildInfo, got, tc.want)
			}
		})
	}
}

// TestString は、String が空でない文字列を返すことを確かめる。
// 実際の値はビルド方法（make か go test か）によって変わるため、空でないことだけを確かめる。
func TestString(t *testing.T) {
	if got := String(); got == "" {
		t.Error("String() が空文字列を返した")
	}
}
