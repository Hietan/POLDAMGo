# POLDAMGo モダナイズ計画

2026-12-13 ／ 参照した公開版は [yebityon/POLDAM 90ffab5](https://github.com/yebityon/POLDAM/tree/90ffab5cffaac9e902c44020dd628227d6c49f02)。

## 実装した範囲

| 責務 | C++ 版 | Go 版 |
|---|---|---|
| 実行と引数解析 | script/example.cpp、util/arg_config.cpp | cmd/poldam の build、diff、candidates、view |
| ログの読み込み | selogger_log_parser | internal/selogger |
| 木の構築とハッシュ | helper/graph_builder.cpp、graph/graph.cpp | internal/tree、internal/cpphash、旧 C++ と Go v2 の両方式 |
| 出力と再読込 | helper/poldamGraph_writer.hpp | internal/render、internal/forest、internal/store |
| 差分 | graph/graph_diff.cpp の試験実装 | internal/diff、比較軸ごとの枝刈りと兄弟列の対応付け |

1. 単一トレースをスレッド別の呼び出し木へ変換。分割ログ、再帰、例外終了、LOG$ ファイルが生成されない実行に対応。
2. JSON の再読込、親子・時系列検証、v2 制御ハッシュ照合と、巨大な木向けの索引付き PDM2 保存を実装。
3. 保存済みの木およびログ同士を比較し、一致・差分・判定不能を区別。JSON と DOT を出力する。[設計・測定と制約](COMPARISON.md)を参照。
4. 差分までの呼び出し経路を統合して端末と HTML に表示。差分木を PDD1 で保存し、元の実行木なしで再表示できるようにした。
5. 新規の木は既定で両方式のハッシュを保持する。旧 C++ 互換値と Go v2 の判定を個別に確認できる。
6. `candidates` は呼び出し元が変わったメソッドを実行木全体から探し、候補ごとに代表となる差分木を保存できる。SELogger の MethodHash または外部で調べた変更一覧で絞り込める。

## 今後の評価・改善候補

- 同じシグネチャの反復や大規模な並べ替えについて、現在の先読み幅と対応付け精度を実験用リポジトリで評価する。非決定的なスレッド順序も分けて検証する。
- ビルド時のピークメモリを下げるため、完了した呼び出しを一時領域へ追記する方式を評価する。現在の索引の効果は主に保存後の比較にある。
- 取得条件の機械的な検証には、記録設定やエージェントの版をトレース生成時に保存する必要がある。Java のソース差分から変更メソッド一覧を自動生成する場合は別途解析が必要になる。
- 実験用 Java プロジェクトと大量のトレースは本体に含めない。テストは小さな合成ログと読み取り回数を制限した仮想木を利用する。
