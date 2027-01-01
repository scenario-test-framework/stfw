# アーキテクチャ推論根拠サマリ

- event_id: 20270101_231634_arch_fix_retention_key
- created_at: 2027-01-01T23:16:34
- trigger_event: rdra:20261125_050658_reflect_run_workspace_resume_bundled_tools

| 対象 | confidence | 根拠 |
|---|---|---|
| SR-002 の修正 | user（既存の値を維持） | ユーザーの承認（2027-01-01）、AS-BUILT §5.6、`internal/usecase/runscenario/housekeep.go` の `retentionDaysKey` |

決定記録 `arch-decision-012` にある旧設定名は、当時の記録としてそのまま残す。新しい判断を含まないため、決定記録は追加しない。
