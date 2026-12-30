# mount を拒否されたときの init の案内に SELinux 向けのオプションを加える

- Priority: Low
- Created: 2026-12-30
- Completed: {YYYY-MM-DD}
- Model: Opus 5.6
- Branch: feature/add-selinux-mount-hint
- Polished: {YYYY-MM-DD}
- Refreshed: 2026-12-30

## 関連 issue

- `0031`（完了 2026-12-30）: podman でのビルドの失敗を直した（https://github.com/Yasushi/ocicompose/pull/35 ）。その検証で、macOS の podman での mount の拒否が見つかった。`--security-opt label=disable` は、E2E テストの起動オプション、docs/design.md、`examples/mysql-redis/README.md` に加えた。init のログは変えていない。
- `0021`（open）: 本文で、init が EACCES のときに出す案内の文言を引用している。文言を変えたら、引用も合わせる。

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

### 観測した失敗

2026-12-30 に、macOS（arm64）、podman 6.2.0、docker CLI 29.10.2 で、公式の mysql と redis を使う統合イメージを `--cap-add SYS_ADMIN --security-opt apparmor=unconfined` で起動した。

```text
[ocicompose] cache: mount proc on /svc/cache/proc: permission denied; falling back to device nodes without /proc and /sys (add --security-opt apparmor=unconfined to docker run)
```

- 案内されたオプションはすでに付けている。
- 代替モードには `/proc` がないので、mysql と redis は終了した。
- `--security-opt label=disable` を加えると、mount は拒否されなくなり、mysql と redis の結合テストが通った。このことから、podman machine の SELinux による拒否と判断した。SELinux の監査ログは確かめていない。

## 設計方針

次の方針を案とする。polish で確定する。

- EACCES の案内を、AppArmor と SELinux の両方のオプションと、それぞれの対象が分かる文にする。文言の案は次のとおりである。

  ```text
  add --security-opt apparmor=unconfined (AppArmor) or --security-opt label=disable (SELinux) to docker run
  ```

- どちらによる拒否かは判別しない。errno はどちらも EACCES であり、区別できないためである。
- 別の案は、`/proc/self/attr/current` などからホストのセキュリティモジュールを調べ、該当するオプションだけを案内することである。案内は短くなるが、環境ごとの確認が増える。

## テスト方針

- 単体テスト（`TestMountHint`）：EACCES の案内に、`--security-opt apparmor=unconfined` と `--security-opt label=disable` の両方が含まれることを確かめる。
- E2E テストには加えない。SELinux が有効なホストが要るためである。
- 手動の確認：macOS の podman で、`label=disable` を付けずに起動し、新しい案内がログに出ることを確かめる。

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
