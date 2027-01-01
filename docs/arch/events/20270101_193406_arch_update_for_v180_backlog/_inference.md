# アーキテクチャ推論根拠サマリ

- event_id: 20270101_193406_arch_update_for_v180_backlog
- created_at: 2027-01-01T19:34:06
- trigger_event: rdra:20261125_044114_compare_regex_process_type, rdra:20261125_050658_reflect_run_workspace_resume_bundled_tools

| 対象 | confidence | 根拠 |
|---|---|---|
| SR-017 / E-028 | high | RDRA 条件「実行ワークスペースの複製」・情報「実行ワークスペース」、AS-BUILT §5.7 |
| SR-018 | high | RDRA 条件「resume の引き継ぎ元とマージ」、AS-BUILT §5.8 |
| SR-110 / E-029 | high | RDRA 条件 2 件（素通り防止、比較対象の入れ替え）・情報「比較対象設定（compare_target.csv）」、AS-BUILT §4.11.1 |
| SR-111 | high | RDRA 条件「外部ツールの解決順」、AS-BUILT §4.8 |
| SR-010 の修正 | high | AS-BUILT §5.6（run ディレクトリごと削除） |
| SP-104・SR-202・E-025 の修正 | 既存の値を維持 | RDRA 条件「比較不一致はステップ失敗」・情報「比較結果」、AS-BUILT §4.11・§4.11.1 |

いずれも実装済みの挙動の記録で、レイヤー構成・依存方向・互換境界は変わらない。新しい判断を含まないため、決定記録は追加しない。
