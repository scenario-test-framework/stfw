# 変更サマリ

- event_id: 20270101_170643_reflect_v1110_and_arch_backlog
- trigger_event: rdra:20270101_170643_reflect_v1110_and_arch_backlog, nfr:20270101_170643_reflect_v1110_and_arch_backlog

## 追加

- `tier-cli` の SR-016 に未開始の run の表示を記録。
- `tier-plugin` の SR-107（compare / compareRegex の設定の解決）、SR-108（collectLog の構造化ログと該当 0 件の扱い）、SR-109（外部ツール設定の適用範囲）に、v1.9.0・v1.10.0 の条件 5 件を反映。
- `cross_tier_rules` の CTR-004 に OTLP 送信先の環境変数と TLS 判定を記録。

## 変更

- SP-101 の検証系プラグインの例に compareRegex を追加。

ユーザー確定の項目は変更していない。SR-004（設定の上書き順）の例外は SR-109 に、CTR-002（送信抑制）の補足は CTR-004 に分けて記録した。

## 削除

- なし

## 網羅率

- RDRA 96/103 件（93%）。前回の 89/101 件（88%）から、今回追加した条件 2 件と反映漏れの 5 件がカバーされた。
- 残る未反映は v1.8.0 以前に追加された条件・情報で、今回の範囲外。
