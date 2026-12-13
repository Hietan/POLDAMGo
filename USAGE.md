# POLDAMGo コマンドリファレンス

[導入とクイックスタート](README.md) · [比較の仕組み](COMPARISON.md)

## ハッシュ計算を選ぶ

新規の木は既定で `--hash hybrid` を使う。ログを 1 回読み、同じ木に旧 C++ 版の 4 値と Go v2 の 4 値を保存する。比較中は両方が一致した軸だけを枝刈りする。差分候補が増えるため、テストで期待した出力や API の仕様に照らして確認する。

| `--hash` | FH と PH | 子孫を含む集約 | 実行木 |
|---|---|---|---|
| `hybrid`（既定） | 下記 2 組を独立して保持 | 加算と順序付きの両方 | PDH1 |
| `cpp` | イベントの型・属性など、呼び出し先へ渡した引数 | 64 ビット加算 | PDC1 |
| `v2` | イベント名列、メソッド自身の戻り値 | 呼び出し順を含む SHA-256 | PDM2 |

```sh
./poldam build old/selogger_out -o old.pdm
./poldam build new/selogger_out -o new.pdm
./poldam diff old.pdm new.pdm -o changes.html
# 併用形式で保存しておけば、ログを再処理せず一方式だけでも比較できる
./poldam diff old.pdm new.pdm --hash cpp --tree
./poldam diff old.pdm new.pdm --hash v2 --tree
# 旧 C++ 方式だけで木を作る場合
./poldam build old/selogger_out --hash cpp -o old-cpp.pdm
```

HTML では FH・PH・CFH・CPH の判定を選択すると両方式の内訳が分かる。片方だけでも既知の差があれば差異とする。もう一方が判定不能なら、その情報も残す。既存の Go v2 のファイル同士は従来どおり比較できる。併用形式に切り替えるには元のログから両方の木を再構築する。

## 2つの実行を比較する

```sh
# 初回だけ木を作る。元の実行ごとに保存先を分ける
./poldam build ./before/selogger_out -o before.pdm
./poldam build ./after/selogger_out -o after.pdm

# 差の有無だけを根で確認する
./poldam diff before.pdm after.pdm --quick

# 変化した呼び出しを特定し、比較・枝刈り件数を標準エラーに出す
./poldam diff before.pdm after.pdm --mode both --debug -o changes.json

# 戻り値に注目して可視化する
./poldam diff before.pdm after.pdm --hash v2 --param -o changes.dot
dot -Tsvg changes.dot -o changes.svg

# 木の JSON や SELogger ディレクトリも入力できる
./poldam diff before.json after.json --flow
./poldam diff ./before/selogger_out ./after/selogger_out --root 'com.example.Main#main'
```

`status` は `equal`（指定した観測範囲で一致）、`different`（差あり）、`unknown`（判定不能）。比較が成功した場合の終了コードはどの判定でも 0。CI では JSON の status を読む。`--strict` は入力警告や判定不能の項目があると終了コード 1 で停止する。実行パス・引数と戻り値の選択、旧 C++ CLI との対応、結果の読み方は [COMPARISON.md](COMPARISON.md) に記載した。

## 候補メソッドを抽出する

```sh
./poldam candidates before.pdm after.pdm -o methods.json
./poldam candidates before.pdm after.pdm --both --filter 'com/example/.*' --tree
./poldam candidates before.pdm after.pdm --changed changes.txt -o focus.pdm
./poldam view focus.pdm -o focus.html
./poldam candidates old/selogger_out new/selogger_out --root 'test.App#check' --bytecode --both
```

`build` と `diff` に加え、`candidates` も `--root` に完全な JVM シグネチャを受け取る。両実行で同じテストを指定する。ログに適用した場合、対象外のイベントは集計前に除外する。保存済みの木では入力全体の警告件数が残る。

| オプション | 動作 |
|---|---|
| `--filter RE` | クラス名全体が正規表現に一致するものを集計する。パッケージ区切りは `/`。呼び出し元のクラスが対象外でもその子孫は探索する |
| `--hash hybrid\|cpp\|v2` | 既定は保存時の方式。ログだけなら hybrid。局所ハッシュのない v1 は非対応 |
| `--both` | FH と PH がともに変化したメソッドに一覧・差分木を限定する。集計値は保持する |
| `--changed FILE` | 変更したメソッドのリストと候補の積集合を取る。空ファイルでは候補は0件 |
| `--bytecode` | 新旧ログの `methods.txt` を使う。共通のシグネチャで双方の `MethodHash` が既知かつ異なるものに限定する。欠落や同一シグネチャでの競合は除外する。`--changed` と併用不可 |
| `--tree` | 候補別に最初の差分を根とした木を表示。JSON 形式を明示すると階層付きの差分 JSON を出す |
| `--limit N` | 候補の差分木で保存する個別の差分件数上限。既定の 0 は全件。通常の `diff` の既定値と異なる |
| `-f`, `--format` と `-o`, `--output` | 既定は候補一覧 JSON。拡張子が .html、.pdm、.dot、.tree の場合は候補の差分木。省略時は標準出力 |

`--changed` は UTF-8 で1行1メソッド。空行と `#` で始まる行は読み飛ばす。クラス名の区切りには `.` も使える。引数と戻り値の型は JVM 記述子で記す。

```text
org/example/Codec#decode()I
org/example/Codec#write(Ljava/lang/String;)V
```

候補一覧の `common` と `fh`、`ph`、`cfh`、`cph`、`unknown` は選択範囲内の共通メソッドを母集団とする。`unknown` は FH または PH が判定不能なメソッド数。`either` と `both` は `--changed` または `--bytecode` 適用後の件数。`candidates` は両軸の変化を先に、同じ優先度ではシグネチャ順に並べる。

各項目の `before` と `after` は呼び出し回数。`before_node` と `after_node` は最初に局所差が判明した呼び出し ID。回数差のみなら余分な呼び出しの先頭を示し、反対側は 0 になる。hybrid の `evidence` で引数と戻り値のどちらが変化したかを区別できる。未知の値だけを根拠に変更を確定しない。

## 差分を木で見る

```sh
# 端末に差分と呼び出し元を表示する
./poldam diff before.pdm after.pdm --tree

# ブラウザで開ける単独の HTML を作る
./poldam diff before.pdm after.pdm -o changes.html

# 比較結果を保存しておくと、元の木を開かずに何度でも表示できる
./poldam diff before.pdm after.pdm -o changes.pdm
./poldam view changes.pdm
./poldam view changes.pdm -o changes.html
./poldam view changes.pdm -o changes.dot
./poldam view changes.pdm -o changes.json
```

差分のある呼び出しをルートまでたどり、共通の祖先を一度だけ表示する。端末では `· context` が祖先、`~ changed` が変更、`+` が追加、`−` が削除、`?` が判定不能。各行には変更前後の呼び出し ID とハッシュごとの比較結果が付く。`pruned` は一致したため探索を省いた部分木の数。HTML では枝を折りたためる。メソッド名や差分の種類で絞っても呼び出し元が残る。

**保存範囲**　既定では先頭 1,000 件の表示対象とその祖先を残し、総数は最後まで集計する。全件を保存するには比較時に `--limit 0` を付ける。保存後に比較条件を変えたり、省略した呼び出しを調べたりする場合は元の実行木が必要になる。`build` の実行木と `diff` の差分木は拡張子が同じなので、ファイル名を分ける。

引数を追加しない `diff` はこれまでどおり一覧形式の JSON を返す。階層付き JSON を直接書き出す場合は `./poldam diff before.pdm after.pdm --tree -o changes.json` を使う。

## 木を構築する

```sh
# 選択したメソッドの各呼び出しを起点にする
./poldam build ./selogger_out --root 'com.example.Main#main' -o main.json

# データ欠損時は停止する
./poldam build --strict ./selogger_out -o checked.json

# 大きな木はファイルへ直接出力するかパイプで処理する
./poldam build ./selogger_out -f dot | dot -Tsvg -o calls.svg
```

| オプション | 動作 |
|---|---|
| `-o`, `--output` | 出力先。省略時または `-` は標準出力。既存ファイルは書き込み成功時に置換する |
| `-f`, `--format` | `json`、`dot`、`pdm`。未指定時は `.pdm` が索引付きバイナリ、 `.dot` / `.gv` が DOT、`.json` / 拡張子なし / 標準出力が JSON |
| `--hash` | `hybrid`、`cpp`、`v2`。ログを 2 つ直接比較するときにも使用できる |
| `--root` | `Class#method`。クラス名の区切りは `.` と `/` を許容する。記述子を省略すると全オーバーロードが対象。`Class#method(I)V` なら該当する型だけを選ぶ。選んだ呼び出しの中の再帰はその子孫に残す |
| `--strict` | 未完了・対応しない終了・参照した String の欠落などをエラーにする |

診断は標準エラー出力へ送る。正常終了は 0、入力・出力エラーと strict モードでの警告は 1。引数なしではヘルプを表示する。`build` の `-o` は出力先。旧形式の `diff -o ORIGIN -t TARGET` は比較元を意味する。

## 入力の条件

| ファイル | 扱い |
|---|---|
| `log-00001.txt` 以降 | `format=omni`。各ファイルのヘッダー有無、Timestamp 列の有無に対応 |
| `log-00001.slg` 以降 | `format=omnibinary`。16 バイト単位で読み、連番を 0 から付与 |
| `dataids.txt` | 必須。列名で読み、DataID からイベント種別・MethodID 等を得る |
| `methods.txt` | 0.5 形式で必要。0.6 形式のように dataids.txt に ClassName、MethodName、MethodDesc があれば省略可能 |
| `LOG$String*.txt` | 選択した方式で null 以外の String 引数・戻り値を処理するときだけ読む。分割ファイルを含む |
| `classes.txt` | cpp / hybrid の FH にクラス名とファイル名を使用。欠落時はメソッドのクラス名で代用 |
| `LOG$ObjectTypes*.txt`, `LOG$Types.txt`, `LOG$Exceptions*.txt` | 木の構築には不要 |

分割ファイルは数値順に読み、境界をまたいでスタックを保持する。パート番号は 1 から連続させる。テキストの Seqnum は最初の値から連続している必要がある。形式の混在、空のパート、未知の DataID、破損した行、`METHOD_ENTRY` がない記録はエラーになる。`nearomni` と `freq` は呼び出しの全履歴を復元できないため対象外。

`LOG$` ファイルが 0 件でも処理できる。参照された String が見つからない場合は形を保存し、影響を受けた方式だけで、そのノードの `param_hash` と、そのノードから根までの `control_param_hash` を空にする。記録終了時に未完了の呼び出しは `incomplete` とし、ハッシュを空にする。終了イベントに対応する親フレームに戻る際に閉じられなかった呼び出しも同様に扱い、不整合の影響がある祖先のハッシュを無効にする。警告の件数と先頭 10 件を JSON に残す。ログが途中で切れていても、欠落が観測可能な範囲に限って検出できる。

## JSON から木を復元する

`version` は `poldamgo/hybrid-v1`、`poldamgo/cpp-libcxx64-v1` または `poldamgo/v2`。深い再帰でも JSON のネストが深くならないよう、`nodes` は開始順の配列とした。`roots` はルート ID の配列。`events` はフィルタ前の入力イベント数、`issues` は警告の総数、`warnings` は診断例。

| ノードのキー | 意味 |
|---|---|
| `id`, `parent` | 1 始まりの呼び出し ID と親 ID。親が 0 ならルート |
| `thread` | 記録側のスレッド ID。別スレッドとの因果関係は推測しない |
| `class`, `method`, `descriptor` | JVM のクラス名、メソッド名、シグネチャ |
| `entry`, `exit` | 開始と終了の Seqnum。終了不明時の exit は null |
| `outcome` | `normal`、`exceptional`、`incomplete` |
| `flow_hash`, `param_hash` | 各呼び出しの FH と PH。hybrid ではこの位置に v2 の値を置く |
| `control_flow_hash`, `control_param_hash` | 子孫を含む CFH と CPH。計算できない値は空文字列 |
| `cpp` | hybrid のときだけ同じ 4 キーで旧 C++ 方式の値を追加。各値は 16 桁の小文字 16 進表現 |

Python では以下のように親から子を引ける。

```python
import json
from collections import defaultdict

with open("tree.json", encoding="utf-8") as f:
    tree = json.load(f)
children = defaultdict(list)
for node in tree["nodes"]:
    children[node["parent"]].append(node["id"])
for root in tree["roots"]:
    print(tree["nodes"][root - 1]["method"], children[root])
```

## 互換性と記録条件

従来の Go 版と同じ出力が必要なときは `--hash v2` を指定する。v1 の `param_hash` は引数由来の部分木ハッシュだった。v2 の PH は山岡らの SANER 2024 論文に合わせて戻り値を使う。v1 同士は旧定義で比較できるが、v1 と v2 の直接比較はできない。旧 C++ 版のハッシュは今回検証した macOS arm64 の libc++ 64 ビット ABI v1 に合わせた。別の C++ 標準ライブラリでは数値が異なり得る。詳細は [互換性と検証結果](COMPARISON.md) を参照。

同じ SELogger バージョンと記録条件で取得した木を比較する。詳細な制御フローを調査するには `weave=ALL` 等で必要な命令を記録する。`EXEC` のみではメソッド内部の分岐が区別できない場合がある。元ログに存在しないイベントを復元したり、記録条件の同一性を自動保証したりはしない。

ビルドはイベントを逐次処理するが、メタデータ、必要な String ダイジェスト表、スレッドごとのスタック、呼び出しノードはメモリに保持する。比較対象のテストメソッドが分かっている場合は `build --root` で絞ると保存後の検索も省ける。

## 開発

品質チェックはモジュール直下で実行する。初回は `make` が公式配布の golangci-lint v2.16.0 を SHA-256 で照合して `.tools/` に配置する。macOS と Linux の arm64 / amd64 に対応し、ダウンロードに `curl`、展開に `tar`、検証に `shasum` または `sha256sum` を使う。既に同じバージョンがあれば `make check LINT=/path/to/golangci-lint` で実行ファイルを指定できる。

```sh
make fmt        # Go ソースとテストを自動整形
make fmt-check  # ファイルを変更せず、整形差分があれば失敗
make lint       # ソースとテストを静的解析
make check      # 設定検証、整形確認、lint、go vet、レース検査付きテスト
```

ルールは [`.golangci.yml`](.golangci.yml) を参照。整形には gofumpt、goimports、golines（目安 100 文字）を使う。複雑な分岐、エラーの見落とし、変数の隠蔽、型変換、並行処理などを検査し、報告件数に上限を設けない。関数はコメントを除いて 60 行・40 文まで、循環的複雑度は 10、認知的複雑度は 15 を上限とする。JSON の出力順を保つため、govet のフィールド並べ替え提案は無効にしている。

レース検査には C コンパイラと cgo が必要。通常の CLI ビルドには Make やリンターは不要。ツールを更新するときは `Makefile` のバージョンと `scripts/install-lint.sh` のプラットフォーム別ハッシュを同時に更新する。

テスト用の小さな入力はテスト実行時に生成する。Java プログラム・大規模トレース・再現実験はこのモジュールに含めない。

参照元は [POLDAM 90ffab5](https://github.com/yebityon/POLDAM/tree/90ffab5cffaac9e902c44020dd628227d6c49f02) と [SELogger](https://github.com/takashi-ishio/selogger)。

## ライセンス表記

旧版の文字列ハッシュ用に LLVM libc++ の処理を Go に移植した。[ライセンスと著作権表示](internal/cpphash/LICENSE.txt)を参照。
