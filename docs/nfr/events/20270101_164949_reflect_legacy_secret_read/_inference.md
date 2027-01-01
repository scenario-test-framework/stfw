# NFR 推論根拠サマリ

- event_id: 20270101_164949_reflect_legacy_secret_read
- created_at: 2027-01-01T16:49:49
- trigger_event: rdra:20270101_164949_reflect_legacy_secret_read

旧形式を復号するのは stfw secret migrate だけで、参照はエラーになる（AS-BUILT §9.2）。D.1.1.1 と D.5.1.1 の説明・根拠をこれに合わせた。移行時期を利用プロジェクトが選べることと、.bak 退避で戻せることは変わらないため、グレードは据え置く。
