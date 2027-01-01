# 変更サマリ

- event_id: 20270101_161726_reflect_pq_secret_key
- trigger_event: rdra:20270101_161726_reflect_pq_secret_key, nfr:20270101_161726_reflect_pq_secret_key

## 追加

- `system_architecture/tiers/tier-file-datastore/policies` の SP-204 に鍵の形式、鍵の入れ替え、組の確認、排他ロックを記録。
- `decisions/arch-decision-016.yaml` に鍵形式の変更と入れ替えの判断を記録。arch-decision-008 の「age (X25519)」を鍵の形式についてだけ改める。

## 変更

- `technology_context/frameworks` の age の説明を耐量子の鍵に更新。
- `domain_architecture/bounded_contexts` の BC-004 の用語「secret」から鍵形式の記載を外した。
- `system_architecture/tiers/tier-file-datastore` の技術候補を「公開鍵暗号化ファイル（age）」に変更。
- SP-202・SR-201（ユーザー確定）の「age (X25519)」を「age」に変更。古くなった鍵形式の記載だけを直し、方針は変えていない。
- `data_architecture/entities` の E-005・E-006 の鍵と暗号化方式の説明を更新。

## 削除

- なし

## 網羅率

- RDRA 89/101 件（88%）。今回追加した条件 2 件はカバー済み。
- 前回の 87/94 件（93%）からの低下は、v1.9.0・v1.10.0 の RDRA 更新で増えた条件 5 件が設計に未反映のため（今回の範囲外）。
