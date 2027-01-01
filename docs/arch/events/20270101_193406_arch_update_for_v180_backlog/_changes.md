# 変更サマリ

- event_id: 20270101_193406_arch_update_for_v180_backlog
- trigger_event: rdra:20261125_044114_compare_regex_process_type, rdra:20261125_050658_reflect_run_workspace_resume_bundled_tools

## 追加

- `tier-cli`: SR-017（実行ワークスペースの複製）、SR-018（resume の引き継ぎ）
- `tier-plugin`: SR-110（compareRegex の比較の素通り防止。条件「resume 時の compareRegex 比較対象の入れ替え」を含む）、SR-111（外部ツールの解決順）
- `data_architecture`: E-028（実行ワークスペース）、E-029（比較対象設定）と、その保存先・関連図

## 変更

- SR-010（実行結果ハウスキープ）: エビデンスを対象外とする古い記載を、run ディレクトリごと削除する現在の契約に合わせた。設定キーも `stfw.housekeep.retention_days` に直した。
- E-024（エビデンス）の保存先の根拠: 実行ワークスペースの中に置くことを追記。
- E-025（比較結果）・SP-104・関連図: 比較不一致を一律 Error とする記載を、`on_mismatch`（error / warn）に従う現在の契約に合わせた。
- E-025・SR-202: `actual/` の作り方を、収集系 process の `evidence/` 配下の各ファイルへの symlink に直した。
- BC-001 の `owned_entity_ids` に E-029、BC-002 に E-028 を追記。RDRA 情報.tsv のコンテキスト割当に従う。ユーザー確定の境界・語彙・既存の割当は変えていない。

## 削除

- なし

## 網羅率

- RDRA 103/103 件（100%）。前回は 96/103 件（93%）。
