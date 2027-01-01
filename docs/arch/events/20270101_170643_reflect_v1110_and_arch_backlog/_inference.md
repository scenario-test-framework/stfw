# アーキテクチャ推論根拠サマリ

- event_id: 20270101_170643_reflect_v1110_and_arch_backlog
- created_at: 2027-01-01T17:06:43
- trigger_event: rdra:20270101_170643_reflect_v1110_and_arch_backlog, nfr:20270101_170643_reflect_v1110_and_arch_backlog

| 対象 | confidence | 根拠 |
|---|---|---|
| SR-016 | high | RDRA 条件「未開始の run の扱い」、AS-BUILT §5.5・§7.2 |
| SR-107 | high | RDRA 条件 2 件（比較ルール解決、起動設定補完）、AS-BUILT §4.11・§4.11.1 |
| SR-108 | high | RDRA 条件 2 件（事前検証、該当ログ 0 件）、AS-BUILT §4.8 |
| SR-109 | high | RDRA 条件「外部ツール設定の適用範囲」、AS-BUILT §4.7・§4.8 |
| CTR-004 | high | RDRA 条件「OTLP 送信の TLS 判定」、AS-BUILT §6.1 |

いずれも実装済みの挙動の記録で、レイヤー構成・依存方向・互換境界は変わらない。新しい判断を含まないため、決定記録は追加しない。
