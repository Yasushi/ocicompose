# mount を拒否されたときの init の案内に SELinux 向けのオプションを加える

- Priority: Low
- Created: 2026-12-30
- Completed: 2026-12-30
- Model: Opus 5.6
- Branch: feature/add-selinux-mount-hint
- Polished: 2026-12-30
- Refreshed: 2026-12-30

## 関連 issue

- `0031`（完了 2026-12-30）: podman でのビルドの失敗を直した（https://github.com/Yasushi/ocicompose/pull/35 ）。その検証で、macOS の podman での mount の拒否が見つかった。`--security-opt label=disable` は、E2E テストの起動オプション、docs/design.md、`examples/mysql-redis/README.md` に加えた。init のログは変えていない。
- `0021`（open、実装は https://github.com/Yasushi/ocicompose/pull/25 ）: 本文で、init が EACCES のときに出す案内の文言を引用している。PR 25 の README.md の「必要な起動オプション」の表にも、SELinux の行がない。どちらも、この issue ではなく PR 25 のブランチで直す。PR 25 は、ほかの実装のあとにマージするためである。

## 目的

SELinux が有効なホストで `/proc` の mount を拒否されたときに、init のログの案内に従えば解決できるようにする。
今の案内は AppArmor 向けの `--security-opt apparmor=unconfined` だけである。
SELinux による拒否では、案内のとおりに付けても解決しない。

## 優先度根拠

SELinux が有効なホストと podman は、docs/design.md で非保証としている。
必要なオプションは、docs/design.md と `examples/mysql-redis/README.md` に書いてある。
そのため Low とする。

## 現状

### コード

- `mountHint`（`internal/supervisor/supervisor.go`）は、mount の失敗の errno で案内を決める。EPERM なら `add --cap-add SYS_ADMIN to docker run`、EACCES なら `add --security-opt apparmor=unconfined to docker run` を返し、それ以外なら空文字列を返す。
- 案内は、`internal/supervisor/supervisor_linux.go` が、mount に失敗して代替モードに切り替えるときのログの末尾に括弧で付ける。
- `TestMountHint`（`internal/supervisor/supervisor_test.go`）が、errno ごとの案内を確かめる。
- E2E テストの `TestFallback`（`e2e/e2e_test.go`）は、`--cap-add SYS_ADMIN` なしで起動したときの EPERM の案内を確かめる。EACCES の案内を確かめる E2E テストはない。
- docs/design.md は、必要なオプションを「コンテナに必要な権限」に書いているが、init のログの案内の文言は書いていない。

### 観測した失敗

2026-12-30 に、macOS（arm64）、podman 6.2.0、docker CLI 29.10.2 で、公式の mysql と redis を使う統合イメージを `--cap-add SYS_ADMIN --security-opt apparmor=unconfined` で起動した。

```text
[ocicompose] cache: mount proc on /svc/cache/proc: permission denied; falling back to device nodes without /proc and /sys (add --security-opt apparmor=unconfined to docker run)
```

- 案内されたオプションはすでに付けている。
- 代替モードには `/proc` がないので、mysql と redis は終了した。
- `--security-opt label=disable` を加えると、mount は拒否されなくなり、mysql と redis の結合テストが通った。このことから、podman machine の SELinux による拒否と判断した。SELinux の監査ログは確かめていない。

## 設計方針

- `mountHint` の EACCES の案内を次の文に変える。AppArmor と SELinux の両方のオプションと、それぞれの対象が分かる文にする。

  ```text
  add --security-opt apparmor=unconfined (AppArmor) or --security-opt label=disable (SELinux) to docker run
  ```

- どちらによる拒否かは判別しない。errno はどちらも EACCES であり、区別できないためである。
- 両方を示すので、片方をすでに付けている利用者は、もう片方を試せばよいと分かる。「観測した失敗」の場合がこれに当たる。該当しないモジュールのオプションを付けても、mount の可否は変わらない。E2E テストは、どのホストでも両方のオプションを付けている。
- `mountHint` のコメントに、EACCES ではどちらのモジュールによる拒否かを区別できないので両方を示すことを書く。
- EPERM の案内と、ログのほかの部分は変えない。
- docs/design.md と `examples/mysql-redis/README.md` は変えない。必要なオプションをすでに書いてあるためである。

採らない案は次のとおりである。

- `/proc/self/attr/current` などからホストのセキュリティモジュールを調べ、該当するオプションだけを案内する。案内は短くなるが、環境ごとの確認が増える。判定を誤ると、今と同じく、従っても解決しない案内になる。
- `label=disable` だけを案内に加え、対象を書かない。利用者が、自分のホストに要るオプションを選べない。

## テスト方針

- 単体テスト（`TestMountHint`）：EACCES の案内に、`--security-opt apparmor=unconfined` と `--security-opt label=disable` の両方が含まれることを確かめる。EPERM の案内にはどちらも含まれないことと、ENOENT の案内が空文字列であることも確かめる。
- E2E テストには加えない。EACCES を起こすには、AppArmor か SELinux が有効なホストが要るためである。
- 手動の確認：macOS の podman で、公式の mysql と redis を使う統合イメージを `--cap-add SYS_ADMIN --security-opt apparmor=unconfined` で起動し、新しい案内がログに出ることを確かめる。続けて `--security-opt label=disable` を加え、案内に従えば mount できることを確かめる。

## 完了条件

- EACCES で mount に失敗したときのログが、AppArmor と SELinux の両方のオプションを案内する。
- EPERM と、それ以外の errno の案内が変わっていない。
- 上記の単体テストが `make check` で通り、`make e2e` も通る。
- macOS の podman での手動の確認の結果を、`## 解決方法` に書いている。確かめられない場合は、そのことを書いている。
- CHANGELOG.md の `## develop` の `UPDATE` に、次の趣旨のエントリがある：mount を拒否されたときの init の案内に、SELinux が有効なホスト向けの `--security-opt label=disable` を加えた。

## スコープ外

- SELinux が有効なホストを正式に対応する対象にすること。
- 代替モードの mknod が失敗したときに、`--cap-add MKNOD` を案内すること。podman は `CAP_MKNOD` を既定で付けないので起こりうるが、失敗する処理も必要なオプションも異なる。

## 解決方法

`mountHint`（`internal/supervisor/supervisor.go`）の EACCES の案内を、設計方針の文に変えた。
コメントに、AppArmor と SELinux のどちらによる拒否かを errno から区別できないので、両方のオプションを案内することを書いた。
EPERM とそれ以外の errno の案内は変えていない。

`TestMountHint`（`internal/supervisor/supervisor_test.go`）で、EACCES の案内が両方のオプションを含むことと、EPERM の案内がどちらも含まないことを確かめるようにした。
CHANGELOG.md の `UPDATE` にエントリを加えた。

### 検証結果

main の 0033 までを取り込んだあとに、クラウド環境（Ubuntu 24.04、x86_64、Docker Engine 29.10.2、golangci-lint 2.16.0）で確かめた。

- `make check` と同じ `make vet`、`make lint`、`make test` が通った。
- `make build` のあとに、`make e2e` のすべてのテストを 4 組に分けて並列に実行し、すべて通った。

main を取り込む前のコミットで、macOS の podman を使って手動で確かめた。

- `--cap-add SYS_ADMIN --security-opt apparmor=unconfined` で起動すると、`/proc` の mount が拒否され、cache と db の両方のログに新しい案内が出た。代替モードでは redis が終了し、起動は失敗した。
- 案内に従って `--security-opt label=disable` を加えると、両方のサービスが `rootfs prepared with mounts` になり、`it.sh` が `IT OK` を出して終了コード 0 で終わった。

### PR とマージコミット

- PR: https://github.com/Yasushi/ocicompose/pull/46
- マージコミット: `902a909` (`0032 mount を拒否されたときの init の案内に SELinux 向けのオプションを加える (#46)`)
