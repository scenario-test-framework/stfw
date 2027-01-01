# NFR 推論根拠サマリ

- event_id: 20270101_161726_reflect_pq_secret_key
- created_at: 2027-01-01T16:17:26
- trigger_event: rdra:20270101_161726_reflect_pq_secret_key

鍵形式の変更と鍵の入れ替えは、暗号化の対象範囲（資格情報のみ）も移行方式も変えない。3 項目ともグレードを据え置き、根拠だけを更新した。

| ID | 根拠 |
|---|---|
| C.1.2.2 | 鍵の入れ替えは key.txt と config/passwd/ の両方を書き換える（AS-BUILT §9.3）。 |
| D.4.1.2 | stfw secret migrate は、そのときの公開鍵で age 形式へ変換する（AS-BUILT §9.2）。 |
| E.6.1.1 | 新しい鍵は MLKEM768-X25519。v1.11 以前の X25519 鍵も使える（AS-BUILT §9.1）。 |
