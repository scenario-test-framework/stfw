# アーキテクチャ推論根拠サマリ

- event_id: 20270101_164949_reflect_legacy_secret_read
- created_at: 2027-01-01T16:49:49
- trigger_event: rdra:20270101_164949_reflect_legacy_secret_read, nfr:20270101_164949_reflect_legacy_secret_read

旧形式を復号するのは stfw secret migrate だけで、参照はエラーになる（AS-BUILT §9.2）。SR-201 はユーザー確定の項目で、2027-01-01 のユーザーの決定に基づいて文言を変えた。構成・依存方向・互換境界への影響はない。
