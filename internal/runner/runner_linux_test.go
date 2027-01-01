package runner

import (
	"os"
	"path/filepath"
	"testing"
)

// TestLastCap は、cap_last_cap の内容からケーパビリティの最大の番号を決める規則を確かめる。
// 読めない場合と、内容が使えない場合は fallbackLastCap になる。
// パスを渡すので、root でなくても、/proc がなくても確かめられる。
func TestLastCap(t *testing.T) {
	tests := []struct {
		name string
		// content は、ファイルに書く内容である。missing が true ならファイルを作らない。
		content string
		missing bool
		want    int
	}{
		// カーネルは、番号の後に改行を付けて書く。
		{name: "改行付きの数", content: "40\n", want: 40},
		{name: "前後に空白がある数", content: " 41 \n", want: 41},
		{name: "0", content: "0\n", want: 0},
		{name: "ファイルがない", missing: true, want: fallbackLastCap},
		{name: "空のファイル", content: "", want: fallbackLastCap},
		{name: "数でない", content: "abc\n", want: fallbackLastCap},
		{name: "負の数", content: "-1\n", want: fallbackLastCap},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "cap_last_cap")
			if !tt.missing {
				if err := os.WriteFile(p, []byte(tt.content), 0o600); err != nil {
					t.Fatalf("ファイルの作成に失敗した: %v", err)
				}
			}
			if got := lastCap(p); got != tt.want {
				t.Errorf("最大の番号が %d、期待値は %d", got, tt.want)
			}
		})
	}
}
