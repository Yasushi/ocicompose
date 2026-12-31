package rootfs

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// testPasswd は、テストに使う /etc/passwd の内容である。
// 空行、コメント、フィールドの足りない行を含め、照合の対象から外れることを確かめる。
//
//nolint:gosec // G101: パスワードを含まない /etc/passwd の形式のテストデータである。
const testPasswd = `root:x:0:0:root:/root:/bin/sh

# コメントの行は飛ばす。
broken:x:2000
app:x:1000:1000:app:/home/app:/bin/sh
nobody:x:65534:65534:nobody:/nonexistent:/usr/sbin/nologin
app:x:1001:1001:second:/home/second:/bin/sh
`

// testGroup は、テストに使う /etc/group の内容である。
// wheel と adm は app を補助グループのメンバーに持つ。sudo は 4 番目のフィールドを持たない。
// dup は wheel と同じ gid を持ち、補助グループの重複の除去を確かめる。
const testGroup = `root:x:0:
wheel:x:10:root,app
sudo:x:27
staff:x:50:other
app:x:1000:
adm:x:4:app
dup:x:10:app
short
`

// TestParseUser は、指定の各形を /etc/passwd と /etc/group で解決できることを確かめる。
func TestParseUser(t *testing.T) {
	// app の補助グループ。/etc/group の出現順（wheel、adm）で、dup の gid 10 は wheel と重複するので除く。
	appGroups := []uint32{10, 4}
	rootGroups := []uint32{10}
	tests := []struct {
		name string
		spec string
		want User
	}{
		// 空文字列は 0 と同じに扱い、uid 0 の行の値を返す。
		{name: "空文字列", spec: "", want: User{UID: 0, GID: 0, Groups: rootGroups, Name: "root", Home: "/root"}},
		{name: "数値の 0", spec: "0", want: User{UID: 0, GID: 0, Groups: rootGroups, Name: "root", Home: "/root"}},
		// 名前は、名前が一致する最初の行を使う。2 つ目の app の行は使わない。
		{name: "名前", spec: "app", want: User{UID: 1000, GID: 1000, Groups: appGroups, Name: "app", Home: "/home/app"}},
		// uid は、uid が一致する最初の行を使う。
		{name: "uid", spec: "1000", want: User{UID: 1000, GID: 1000, Groups: appGroups, Name: "app", Home: "/home/app"}},
		// 先頭に 0 のある数値も、10 進の数値として扱う。
		{name: "先頭に 0 のある uid", spec: "01000", want: User{UID: 1000, GID: 1000, Groups: appGroups, Name: "app", Home: "/home/app"}},
		// 2 つ目の app の行は、uid 1001 では一致する。補助グループは名前 app で集める。
		{name: "後ろの行の uid", spec: "1001", want: User{UID: 1001, GID: 1001, Groups: appGroups, Name: "app", Home: "/home/second"}},
		// 補助グループのメンバーでないユーザーの Groups は nil である。
		{name: "補助グループなし", spec: "nobody", want: User{UID: 65534, GID: 65534, Name: "nobody", Home: "/nonexistent"}},
		// group の gid は、/etc/passwd の gid より優先する。
		// グループを明示した指定では、Docker の --user（runc）と同じく補助グループを集めないので、Groups は nil である。
		// app は wheel と adm のメンバーだが、どのケースでも補助グループに加えない。
		{name: "name:group", spec: "app:wheel", want: User{UID: 1000, GID: 10, Name: "app", Home: "/home/app"}},
		{name: "uid:gid", spec: "1000:50", want: User{UID: 1000, GID: 50, Name: "app", Home: "/home/app"}},
		{name: "name:gid", spec: "app:4", want: User{UID: 1000, GID: 4, Name: "app", Home: "/home/app"}},
		{name: "uid:group", spec: "1000:staff", want: User{UID: 1000, GID: 50, Name: "app", Home: "/home/app"}},
		// 4 番目のフィールドがない行も、グループ名の照合には使う。
		{name: "メンバーの一覧のないグループ", spec: "app:sudo", want: User{UID: 1000, GID: 27, Name: "app", Home: "/home/app"}},
		// /etc/group にない数値の gid は、その数値を使う。
		{name: "/etc/group にない gid", spec: "app:4242", want: User{UID: 1000, GID: 4242, Name: "app", Home: "/home/app"}},
		// /etc/passwd にない数値の uid では、gid を 0、名前とホームディレクトリを空にする。Docker の --user と同じ結果である。
		{name: "/etc/passwd にない uid", spec: "4242", want: User{UID: 4242, GID: 0}},
		// /etc/passwd にない uid で、グループを指定した場合はその gid を使う。名前が空なので補助グループは集めない。
		{name: "/etc/passwd にない uid:gid", spec: "4242:4343", want: User{UID: 4242, GID: 4343}},
		{name: "/etc/passwd にない uid:group", spec: "4242:wheel", want: User{UID: 4242, GID: 10}},
		// uint32 の最大値は数値として受け付ける。
		{name: "使える id の最大値", spec: "4294967294:4294967294", want: User{UID: 4294967294, GID: 4294967294}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseUser(tt.spec, []byte(testPasswd), []byte(testGroup))
			if err != nil {
				t.Fatalf("解決に失敗した: %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("解決したユーザーが期待と異なる:\n got: %+v\nwant: %+v", got, tt.want)
			}
		})
	}
}

// TestParseUserError は、誤った指定と、解決できない指定でエラーになることを確かめる。
func TestParseUserError(t *testing.T) {
	tests := []struct {
		name string
		spec string
	}{
		// : を 2 つ以上含む。
		{name: ": が 2 つ", spec: "app:wheel:x"},
		// 片側が空。
		{name: "user が空", spec: ":1000"},
		{name: "group が空", spec: "1000:"},
		{name: ": だけ", spec: ":"},
		// uint32 の範囲を超える数字の列。
		{name: "範囲を超える uid", spec: "4294967296"},
		{name: "範囲を超える gid", spec: "app:4294967296"},
		// uint32 には収まるが、カーネルでは -1（変更しない、または無効）を表すので、setuid と setgid に使えない値。
		{name: "-1 と同じ uid", spec: "4294967295"},
		{name: "-1 と同じ gid", spec: "app:4294967295"},
		// /etc/passwd にない名前。
		{name: "存在しないユーザー名", spec: "ghost"},
		// フィールドの足りない行は照合の対象から外すので、broken は存在しない名前として扱う。
		{name: "フィールドの足りない行の名前", spec: "broken"},
		// /etc/group にないグループ名。フィールドの足りない行の short も照合の対象から外す。
		{name: "存在しないグループ名", spec: "app:ghost"},
		{name: "フィールドの足りない行のグループ名", spec: "app:short"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseUser(tt.spec, []byte(testPasswd), []byte(testGroup))
			if err == nil {
				t.Errorf("エラーにならなかった: got %+v", got)
			}
		})
	}
}

// TestParseUserInvalidField は、照合に使った行の uid か gid が数値でない場合にエラーになり、
// 照合に使わなかった行のフィールドは検査しないことを確かめる。
func TestParseUserInvalidField(t *testing.T) {
	passwd := "baduid:x:abc:100:bad:/home/bad:/bin/sh\n" +
		"badgid:x:300:abc:bad:/home/bad:/bin/sh\n" +
		"good:x:200:200:good:/home/good:/bin/sh\n"
	group := "badgrp:x:abc:\n" +
		"goodgrp:x:500:\n"

	for _, tt := range []struct {
		name string
		spec string
	}{
		// 名前で一致した行の uid が数値でない。
		{name: "uid が数値でない", spec: "baduid"},
		// 名前で一致した行の gid が数値でない。数値の uid で一致した場合も同じである。
		{name: "gid が数値でない（名前）", spec: "badgid"},
		{name: "gid が数値でない（uid）", spec: "300"},
		// 名前で一致した /etc/group の行の gid が数値でない。
		{name: "グループの gid が数値でない", spec: "good:badgrp"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got, err := ParseUser(tt.spec, []byte(passwd), []byte(group)); err == nil {
				t.Errorf("エラーにならなかった: got %+v", got)
			}
		})
	}

	// 照合に使わなかった行（baduid、badgid、badgrp）のフィールドは検査しないので、good は解決できる。
	got, err := ParseUser("good:goodgrp", []byte(passwd), []byte(group))
	if err != nil {
		t.Fatalf("照合に使わなかった行の誤りで解決に失敗した: %v", err)
	}
	want := User{UID: 200, GID: 500, Name: "good", Home: "/home/good"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("解決したユーザーが期待と異なる:\n got: %+v\nwant: %+v", got, want)
	}
}

// TestParseUserInvalidFieldMessage は、数値でないフィールドのエラーメッセージがファイル名と行番号を含むことを確かめる。
func TestParseUserInvalidFieldMessage(t *testing.T) {
	// 行番号は、空行とコメントの行も数える。baduid は 3 行目である。
	passwd := "\n# comment\nbaduid:x:abc:100:bad:/home/bad:/bin/sh\n" //nolint:gosec // G101: パスワードを含まない /etc/passwd の形式のテストデータである。
	_, err := ParseUser("baduid", []byte(passwd), nil)
	if err == nil {
		t.Fatal("エラーにならなかった")
	}
	if want := `/etc/passwd:3: invalid uid "abc"`; err.Error() != want {
		t.Errorf("エラーメッセージが期待と異なる: got %q, want %q", err.Error(), want)
	}
}

// TestParseUserInvalidSupplementaryGroup は、補助グループの照合に使った行の gid が数値でない場合にエラーになることを確かめる。
func TestParseUserInvalidSupplementaryGroup(t *testing.T) {
	passwd := "app:x:1000:1000:app:/home/app:/bin/sh\n" //nolint:gosec // G101: パスワードを含まない /etc/passwd の形式のテストデータである。
	group := "wheel:x:abc:app\n"
	if got, err := ParseUser("app", []byte(passwd), []byte(group)); err == nil {
		t.Errorf("エラーにならなかった: got %+v", got)
	}
}

// TestParseUserCRLF は、CRLF の改行の行も照合できることを確かめる。
func TestParseUserCRLF(t *testing.T) {
	passwd := "app:x:1000:1000:app:/home/app:/bin/sh\r\n" //nolint:gosec // G101: パスワードを含まない /etc/passwd の形式のテストデータである。
	group := "wheel:x:10:app\r\n"
	got, err := ParseUser("app", []byte(passwd), []byte(group))
	if err != nil {
		t.Fatalf("解決に失敗した: %v", err)
	}
	want := User{UID: 1000, GID: 1000, Groups: []uint32{10}, Name: "app", Home: "/home/app"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("解決したユーザーが期待と異なる:\n got: %+v\nwant: %+v", got, want)
	}
}

// TestLookupUser は、rootfs の /etc/passwd と /etc/group を読んで解決することを確かめる。
func TestLookupUser(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "etc/passwd", testPasswd, 0o644)
	writeFile(t, root, "etc/group", testGroup, 0o644)

	// グループを明示しない指定なので、/etc/group から補助グループを集める。
	got, err := LookupUser(root, "app")
	if err != nil {
		t.Fatalf("解決に失敗した: %v", err)
	}
	want := User{UID: 1000, GID: 1000, Groups: []uint32{10, 4}, Name: "app", Home: "/home/app"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("解決したユーザーが期待と異なる:\n got: %+v\nwant: %+v", got, want)
	}

	// ParseUser のエラーは、rootfs のパスを含めて返す。
	if _, err := LookupUser(root, "ghost"); err == nil {
		t.Error("存在しないユーザー名でエラーにならなかった")
	}
}

// TestLookupUserNoEtc は、/etc/passwd と /etc/group がない rootfs で、数値の指定を解決できることを確かめる。
// distroless のように /etc/passwd を持たないイメージを想定する。
func TestLookupUserNoEtc(t *testing.T) {
	root := t.TempDir()

	got, err := LookupUser(root, "65532:65532")
	if err != nil {
		t.Fatalf("解決に失敗した: %v", err)
	}
	if want := (User{UID: 65532, GID: 65532}); !reflect.DeepEqual(got, want) {
		t.Errorf("解決したユーザーが期待と異なる:\n got: %+v\nwant: %+v", got, want)
	}

	// 空文字列は uid 0 として扱い、/etc/passwd がなくても解決できる。
	got, err = LookupUser(root, "")
	if err != nil {
		t.Fatalf("空文字列の解決に失敗した: %v", err)
	}
	if want := (User{}); !reflect.DeepEqual(got, want) {
		t.Errorf("解決したユーザーが期待と異なる:\n got: %+v\nwant: %+v", got, want)
	}

	// 名前の指定は、/etc/passwd がなければ解決できない。
	if _, err := LookupUser(root, "app"); err == nil {
		t.Error("/etc/passwd のない rootfs で名前の指定がエラーにならなかった")
	}
}

// TestLookupUserSymlinkStaysInRoot は、/etc/passwd と /etc/group が絶対パスのシンボリックリンクのとき、
// リンク先を rootfs の中で解決して読むことを確かめる。
func TestLookupUserSymlinkStaysInRoot(t *testing.T) {
	root := t.TempDir()
	// /etc/passwd -> /usr/share/base/passwd。ホストで解決すれば、ホストの /usr/share/base/passwd を探して失敗する。
	writeFile(t, root, "usr/share/base/passwd", "svc:x:4321:4321:svc:/var/lib/svc:/bin/sh\n", 0o644)
	writeFile(t, root, "usr/share/base/group", "svcgrp:x:777:svc\n", 0o644)
	symlink(t, root, "etc/passwd", "/usr/share/base/passwd")
	symlink(t, root, "etc/group", "/usr/share/base/group")

	got, err := LookupUser(root, "svc")
	if err != nil {
		t.Fatalf("解決に失敗した: %v", err)
	}
	want := User{UID: 4321, GID: 4321, Groups: []uint32{777}, Name: "svc", Home: "/var/lib/svc"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("解決したユーザーが期待と異なる:\n got: %+v\nwant: %+v", got, want)
	}
}

// TestLookupUserSymlinkToHostPath は、/etc/passwd が rootfs の外のファイルのホストのパスを指す絶対パスのシンボリックリンクのとき、
// そのファイルを読まず、存在しないファイルとして扱うことを確かめる。
func TestLookupUserSymlinkToHostPath(t *testing.T) {
	root := t.TempDir()
	// rootfs の外に、host という名前のユーザーを持つファイルを置く。
	outside := filepath.Join(t.TempDir(), "passwd")
	if err := os.WriteFile(outside, []byte("host:x:1234:1234:host:/home/host:/bin/sh\n"), 0o600); err != nil {
		t.Fatalf("rootfs の外のファイルの作成に失敗した: %v", err)
	}
	// rootfs の中では、このリンク先は rootfs の / からたどるので存在しない。
	symlink(t, root, "etc/passwd", outside)

	// rootfs の外のファイルを読まないので、名前の指定は解決できない。
	if got, err := LookupUser(root, "host"); err == nil {
		t.Errorf("rootfs の外のファイルを読んで解決した: got %+v", got)
	}
	// 存在しないファイルとして扱うので、数値の指定は解決できる。
	got, err := LookupUser(root, "1234")
	if err != nil {
		t.Fatalf("解決に失敗した: %v", err)
	}
	if want := (User{UID: 1234}); !reflect.DeepEqual(got, want) {
		t.Errorf("解決したユーザーが期待と異なる:\n got: %+v\nwant: %+v", got, want)
	}
}

// TestLookupUserReadError は、/etc/passwd が存在しないこと以外の理由で読めない場合にエラーになることを確かめる。
func TestLookupUserReadError(t *testing.T) {
	root := t.TempDir()
	// /etc/passwd がディレクトリなので、読み込みに失敗する。
	mkdir(t, root, "etc/passwd")

	if got, err := LookupUser(root, "0"); err == nil {
		t.Errorf("読めない /etc/passwd でエラーにならなかった: got %+v", got)
	}
}
