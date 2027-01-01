# 変更サマリ

- event_id: 20270101_170643_reflect_v1110_and_arch_backlog
- 元USDM: 20270101_170643_reflect_v1110_and_arch_backlog
- 生成日時: 2027-01-01T17:06:43

既存 SPEC の affected_models には過去のモデル変更も含まれる。このイベントで適用する差分は以下と同梱の TSV に記載する。

## 追加

- 条件: 未開始の run の扱い（NotStarted の表示、レポート生成の拒否、最新 run の対象。SPEC-006-02・SPEC-006-03）
- 条件: OTLP 送信の TLS 判定（送信先 URL のスキームを優先。SPEC-009-03）
- BUC: 実行結果監視・確認フロー（UC「実行状況を確認する」「HTMLレポートを生成する」に条件「未開始の run の扱い」、UC「実行状況を通知する」に条件「OTLP 送信の TLS 判定」への関連行を追加）

## 変更

- BUC: 実行結果監視・確認フロー → status とレポートの説明に未開始の run を追記
- 条件: compareRegex の比較ルール解決 → 補完規則の対象を compare-files v2.3.0 以降と明記
- 条件: compare / compareRegex の起動設定補完 → 既定版を v2.3.1 に更新
- 情報: Process / Plugin 設定（config.yml） → compare-files の既定版を v2.3.1 に更新
- 外部システム: logfilter（ログ収集 OSS） → 既定版を v2.1.2 に更新
- 外部システム: compare-files（ファイル比較 OSS） → 既定版を v2.3.1 に更新
- 条件: OTel エクスポート先未設定時の送信抑制 → トレース専用の環境変数 OTEL_EXPORTER_OTLP_TRACES_ENDPOINT を送信先の指定方法に追加
- バリエーション: OTel エクスポート設定 → 同じ環境変数を追加
- バリエーション: Docker イメージ構成 → 同梱版を compare-files v2.3.1・logfilter v2.1.2 に更新

## 削除

- なし
