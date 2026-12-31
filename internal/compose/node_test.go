package compose

import "testing"

// このファイルは、node.go の Error と Warning の文字列の形（formatLocated）のテストである。

// TestErrorFormat は、Error.Error() と Warning.String() が、Line と Column の有無に応じて位置を書き出すことを確かめる。
func TestErrorFormat(t *testing.T) {
	tests := []struct {
		name string
		err  Error
		want string
	}{
		{name: "行と列", err: Error{File: "c.yml", Line: 3, Column: 5, Path: "services.a", Reason: "r"}, want: "c.yml:3:5: services.a: r"},
		{name: "行だけ", err: Error{File: "a.env", Line: 3, Path: "services.a.env_file[0]", Reason: "r"}, want: "a.env:3: services.a.env_file[0]: r"},
		{name: "位置なし", err: Error{File: "c.yml", Reason: "r"}, want: "c.yml: r"},
		// Line が 0 なら、Column が正でも位置を書き出さない。
		{name: "列だけ", err: Error{File: "c.yml", Column: 5, Reason: "r"}, want: "c.yml: r"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.err.Error(); got != tt.want {
				t.Errorf("Error() が %q、期待値は %q", got, tt.want)
			}
			w := Warning{File: tt.err.File, Line: tt.err.Line, Column: tt.err.Column, Path: tt.err.Path, Reason: tt.err.Reason}
			if got := w.String(); got != tt.want {
				t.Errorf("String() が %q、期待値は %q", got, tt.want)
			}
		})
	}
}
