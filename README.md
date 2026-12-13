# POLDAMGo

[![CLI checks](https://github.com/Hietan/POLDAMGo/actions/workflows/ci.yml/badge.svg)](https://github.com/Hietan/POLDAMGo/actions/workflows/ci.yml)

同じ Java テストがライブラリ更新後に失敗したとき、**どのメソッドで実行経路や値が変わったか**を調べる CLI です。[SELogger](https://github.com/takashi-ishio/selogger) の新旧ログから呼び出し木を作り、差分を端末または単独の HTML で確認できます。

| 調べたいこと | コマンド | 主な出力 |
|---|---|---|
| 1 回の実行で何が呼ばれたか | `poldam build` | 実行木の PDM・JSON・DOT |
| 呼び出しのどこが変わったか | `poldam diff` | 差分一覧・呼び出し経路付きの木 |
| 呼び出し元が変わっても追跡できる原因候補はどれか | `poldam candidates` | メソッド一覧・候補ごとの部分木 |
| 保存した差分をもう一度見たい | `poldam view` | 端末・HTML・JSON・DOT |

[コマンドリファレンス](USAGE.md) · [比較アルゴリズムと制約](COMPARISON.md) · [開発計画](MODERNIZATION.md)

## インストール

Go 1.22 以上を使用します。実行ファイル名は `poldam` です。保存済みログの解析には Java や C++ の実行環境は不要です。

```sh
go install github.com/Hietan/POLDAMGo/cmd/poldam@latest
poldam --version
poldam --help
```

コマンドが見つからない場合は `go env GOBIN` のディレクトリを PATH に追加してください。空なら通常は `$(go env GOPATH)/bin` です。チェックアウト済みのソースからは `go build -trimpath -o poldam ./cmd/poldam` でビルドし、`./poldam` として実行できます。

## 最初の比較

同じテストを同じ SELogger バージョンと記録設定で実行し、出力先を `old/selogger_out` と `new/selogger_out` に分けます。すでにログがある場合はそのまま使えます。

```sh
poldam build old/selogger_out -o old.pdm
poldam build new/selogger_out -o new.pdm

poldam diff old.pdm new.pdm --tree
poldam candidates old.pdm new.pdm -o methods.json
poldam candidates old.pdm new.pdm --both -o suspects.html
```

`suspects.html` をブラウザで開くと、候補の呼び出しから下の差分をたどれます。ハッシュごとの判定を選ぶと、引数と戻り値のどちらが変わったかを確認できます。HTML はオフラインで動作します。

<details>
<summary>SELogger のログを取得するには</summary>

Java エージェントの JAR と実行対象を用意し、実際のパスに置き換えてください。起動例では実行可能な JAR を使っています。

```sh
java -javaagent:/path/to/selogger.jar=format=omni,weave=ALL,output=old/selogger_out -jar old/app.jar
java -javaagent:/path/to/selogger.jar=format=omni,weave=ALL,output=new/selogger_out -jar new/app.jar
```

`omni` のテキストログ、または `omnibinary` のバイナリログと、同じ実行のメタデータをディレクトリごと渡します。`log-00001.txt` 以降の分割ファイルは自動で連結します。`LOG$` で始まるファイルが生成されない実行も解析できます。[必要なファイルと欠損時の扱い](USAGE.md#入力の条件)を参照してください。

</details>

<details>
<summary>Java や実ログなしで試すには（POSIX シェル）</summary>

一時ディレクトリに最小限の合成ログを作ります。整数の戻り値だけを 10 から 11 に変更しています。

```sh
demo=$(mktemp -d)
for value in 10 11
do
  dir="$demo/$value"
  mkdir "$dir"
  printf 'MethodID,ClassName,MethodName,MethodDesc\n0,shop/Cart,total,()I\n' > "$dir/methods.txt"
  printf 'DataID,MethodID,EventType\n1,0,METHOD_ENTRY\n2,0,METHOD_NORMAL_EXIT\n' > "$dir/dataids.txt"
  printf '0,1,0,0\n1,2,0,%s\n' "$value" > "$dir/log-00001.txt"
  poldam build "$dir" -o "$demo/$value.pdm"
done
poldam candidates "$demo/10.pdm" "$demo/11.pdm" --tree
```

`shop/Cart#total()I` の v2 側に `FH=equal return=changed` が出ます。この例で `--both` を付けると候補は 0 件です。

</details>

## 原因候補を絞り込む

ライブラリの更新で間に新しいメソッドが入ると、通常の差分木ではその下の呼び出しが追加・削除にまとめられることがあります。

```text
旧  getILoggerFactory → performInitialization → bind
新  getILoggerFactory → getProvider → performInitialization → bind
```

`candidates` は木全体から共通の JVM シグネチャを探し、同じメソッドの呼び出しを出現順に照合します。この例では新旧の `bind` を直接比較できます。

```sh
# 実行経路か値が変わった共通メソッドを探す
poldam candidates old.pdm new.pdm --filter 'org/slf4j/.*'

# 元のログに MethodHash があれば、バイトコードも変わった候補に限定する
poldam candidates old/selogger_out new/selogger_out --bytecode --both --tree

# 1 つのシグネチャに絞り、差分木を保存して再表示する
poldam diff old.pdm new.pdm --root 'org.slf4j.LoggerFactory#bind()V' -o bind.pdm
poldam view bind.pdm -o bind.html
```

- **広く探す**場合は既定の FH または PH を使います。**両方の変化**に絞る場合は `--both` を使います。戻り値だけが変化したケースもあるため、候補が少なすぎる場合は `--both` を外してください。
- **コード変更と照合**する場合は、ソース解析などから得た JVM シグネチャ一覧を `--changed changes.txt` に渡せます。`--bytecode` は SELogger の `methods.txt` に依存し、ソース差分とは結果が異なる場合があります。
- **大きなログ**では `build --root 'pkg.Test#testName'` で対象を限定し、索引付き PDM を再利用します。`diff` は一致した部分木を省略し、`candidates` は選択範囲のメソッドを集計するため両方の実行木を走査します。

## 結果の読み方

1 ノードは 1 回のメソッド呼び出しです。FH はその呼び出しでの実行経路、PH は値、CFH と CPH はそれぞれ子孫を含めたハッシュです。既定の `hybrid` は、旧 POLDAM 互換の呼び出し引数と、Go v2 の戻り値を分けて記録します。`--hash cpp`、`--hash v2` で片方だけを参照できます。

`diff` の JSON の `status` は `equal`、`different`、`unknown` のいずれかです。正常に比較できた場合の終了コードはすべて 0 です。入力エラーは 1 です。警告や判定不能をエラーにするには `diff --strict` を使います。

検出結果は調査の候補です。内部処理の変更だけでも差が出ます。記録されていない値や一般のオブジェクト内部の変更は確認できません。追加・削除、名前や引数型の変更は `diff` と併せて調べてください。生ログや出力にはアプリケーション由来の情報が含まれるため、共有前に内容を確認してください。

## 開発と参考資料

```sh
make fmt
make check
```

`make check` はフォーマット、golangci-lint、go vet、レース検査付きテストを実行します。[環境と開発手順](USAGE.md#開発)を参照してください。

- 山岡らの [SANER 2024 論文](https://github.com/yebityon/POLDAM/blob/90ffab5cffaac9e902c44020dd628227d6c49f02/latest_papers/Comparing_Execution_Trace_Using_Merkle-Tree_to_Detect_Backward_Incompatibilities.pdf) と [Table II の訂正](https://github.com/yebityon/POLDAM/blob/90ffab5cffaac9e902c44020dd628227d6c49f02/latest_papers/SupplementaryMaterials.md)
- [POLDAM の C++ 実装](https://github.com/yebityon/POLDAM/tree/90ffab5cffaac9e902c44020dd628227d6c49f02)
- 文字列ハッシュの一部は LLVM libc++ から移植しています。[著作権表示とライセンス](internal/cpphash/LICENSE.txt)
