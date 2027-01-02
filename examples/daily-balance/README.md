# example: daily-balance（日次残高バッチ）


index
- [前提](#前提)
- [実行](#実行)
  - [実行状況の可視化](#実行状況の可視化)
- [シナリオの流れ](#シナリオの流れ)
- [カスタムプラグイン（importMasterData / updateBizdate）](#カスタムプラグインimportmasterdata--updatebizdate)
  - [importMasterData — 共通マスタデータの投入](#importmasterdata--共通マスタデータの投入)
  - [updateBizdate — SUT の業務日付を進める](#updatebizdate--sut-の業務日付を進める)
- [わざと失敗させてみる](#わざと失敗させてみる)
  - [パターン 1: `error` — 最初の比較 NG で止まる（既定）](#パターン-1-error--最初の比較-ng-で止まる既定)
  - [直して部分実行で確認する（`--resume` + `--only` / `--from`）](#直して部分実行で確認する--resume----only----from)
  - [パターン 2: `warn` — 完走して比較 NG を鳥瞰する](#パターン-2-warn--完走して比較-ng-を鳥瞰する)
- [ドキュメント / spec（ラウンドトリップ）](#ドキュメント--specラウンドトリップ)
- [ディレクトリ](#ディレクトリ)
- [比較レイアウトの共通化](#比較レイアウトの共通化)
- [名前が毎回変わるファイルの突合（compareRegex）](#名前が毎回変わるファイルの突合compareregex)
- [設定の共通化（プロジェクト共通 config とプロセス差分）](#設定の共通化プロジェクト共通-config-とプロセス差分)

---

stfw の**組込みプラグインエコシステム**を実プロジェクトに近い形で示す、実行可能なサンプルです。
業務日付（bizdate）をまたいで口座残高の繰越を検証します。

- **Arrange**（準備）→ **Act**（実行）→ **Collect**（収集）→ **Assert**（検証）の 4 フェーズを、
  組込みプラグインと、それらを部品として再利用するカスタムプラグイン
  （importMasterData / updateBizdate）で組み立てます。
- テスト対象システム（SUT）として、postgres に残高を書き込む小さな REST API を同梱しています
  （`sut/`）。外部インフラ不要で end-to-end に動きます。

> 各手順の意図・ディレクトリ規約・プラグイン契約の解説は [`../../docs/GUIDE.md`](../../docs/GUIDE.md) を参照。
> 本 README は「動かし方」に絞っています。


## 前提

- Docker / Docker Compose

## 実行

```sh
./run.sh
```

`run.sh` は次を順に行います。

1. 依存サービス（postgres + トイ API = SUT、Jaeger = トレース送信先）を起動
2. secret を準備（age 鍵生成 + DB パスワード登録）
3. プラグインの外部バイナリ（k6 / compare-files）を install（`stfw:full` は同梱済みのため「インストール済み」で終わる）
4. `stfw run daily-balance` を実行
5. HTML レポート配信（nginx）を起動 → http://localhost:8088
6. 実行トレースを Jaeger UI で閲覧 → http://localhost:16686（service=stfw）

後片付け:

```sh
./run.sh --down
```

> ポートを変えたい場合は `STFW_REPORT_PORT=9000 STFW_JAEGER_PORT=16690 ./run.sh`。

> ⚠️ `sut/schema.sql` は postgres コンテナの**初期化時にだけ**実行されます。スキーマ変更を含む
> 更新を取り込んだ後 (git pull 等) は、`./run.sh --down` で DB を作り直してから `./run.sh` を
> 実行してください。既存コンテナのままだと新テーブル (biz_calendar 等) が存在せず失敗します。

### 実行状況の可視化

- **HTML レポート**（stfw 内蔵）: run の階層ごとの Success/Warn/Error を nginx で配信（`http://localhost:8088`）。
- **OTLP トレース**（Jaeger）: compose の `stfw` サービスに `OTEL_EXPORTER_OTLP_ENDPOINT: http://jaeger:4318`
  を設定済み。1 run = 1 トレースとして run→scenario→bizdate→process→step のスパンツリーを `http://localhost:16686`
  で閲覧できる。
- **k6 レポート**（invokeRest の evidence）: HTML レポート `_30_act_invokeRest/evidence/report.html`
  を出力する。負荷テスト等で十分なデータがあれば k6 の web dashboard レポートを、無ければ
  （本例の単発 Act のように）`summary.json` から生成した自己完結 HTML をフォールバックで出す。

> エビデンス等の実行時生成物は `scenario/` 配下ではなく、run ごとの実行ワークスペース
> `stfw/.stfw/runs/{run_id}/workspace/daily-balance/` 内の同じ相対位置に出力されます
> （run 開始時の stdout `workspace:` 行にパスが表示されます）。

## シナリオの流れ

初期残高 `acc-001=1000` / `acc-002=2000` に対し、2 業務日で取引を反映します。
データ準備（`_010`）と業務日付ごとの実行（`_020` / `_030`）を階層で分離しています。

プロセスのグループ名はフェーズ（arrange / act / collect / assert）に揃えてあり、
ディレクトリ名を見るだけで A→A→C→A の流れが読めます。

| bizdate | プロセス | プラグイン | フェーズ | 内容 |
|---|---|---|---|---|
| `_010_20240101` | `_10_arrange` | clearPostgres | Arrange | users / accounts / transactions を全行削除 |
| | `_15_arrange` | **parallel**（組込み・並走） | Arrange | 互いに独立な下記 2 つの子プロセスを並走させる |
| | ├ `_10_master` | **importMasterData**（カスタム） | Arrange | 口座名義マスタ users を config 内の CSV から投入 |
| | └ `_20_balance` | importPostgres | Arrange | 初期残高 CSV を投入 |
| `_020_20240101` | `_10_arrange` | **updateBizdate**（カスタム） | Arrange | SUT の業務日付（biz_calendar）を 20240101 へ更新 |
| | `_30_act` | invokeRest | Act | API へ取引 POST（acc-001 +500 / acc-002 +300） |
| | `_40_collect` | exportPostgres | Collect | 残高と取引履歴を `evidence/appdb/{accounts,transactions}.csv` へ |
| | `_50_assert` | compare | Assert | 期待残高（1500 / 2300）と取引の業務日付（20240101）を突合 |
| `_030_20240102` | `_10_arrange` | **updateBizdate**（カスタム） | Arrange | SUT の業務日付を 20240102 へ更新（残高は引き継ぐ） |
| | `_30_act` | invokeRest | Act | 前日残高に対して取引（acc-001 -200 / acc-002 +100） |
| | `_40_collect` | exportPostgres | Collect | 累積残高と取引履歴を収集 |
| | `_45_collect` | scripts | Collect | 残高 API の応答を出力時刻入りの名前 `evidence/api/balance_report_{YYYYMMDDHHMMSS}.json` で収集 |
| | `_50_assert` | compare | Assert | **繰越**した累積残高（1300 / 2400）と取引の業務日付（20240102）を突合 |
| | `_55_assert` | **compareRegex** | Assert | 名前が毎回変わる残高レポートを、正規表現（`balance_report_\d{14}\.json`）で期待値と組み合わせて突合 |

`_020` 以降は reset / seed を行いません。**前業務日の残高を引き継いだまま updateBizdate で
業務日付だけを進める**ことで「業務日付をまたぐ」意味を示します。取引の業務日付は API の
payload では渡さず、SUT が業務日付テーブル `biz_calendar` から解決します。

`_010` の `_15_arrange` は組込み **parallel** の実装例です。マスタ投入（users）と初期残高投入
（accounts）は互いに FK 依存が無いため、`_15_arrange_parallel/` 配下の子プロセス
（`_10_master_importMasterData` / `_20_balance_importPostgres`）として並走させています。
子はジャーナル上のステップとして記録され、親のステータスは全子の悪い方に集約されます。

## カスタムプラグイン（importMasterData / updateBizdate）

この example には**カスタムプロセスプラグイン**の実装例が 2 つあります。どちらも
**「カスタムプラグインは組込みプラグインを部品として再利用できる」** ことの実演です。

### importMasterData — 共通マスタデータの投入

`_010` の `_15_arrange_parallel` 配下の `_10_master` は `importMasterData`
（[`stfw/plugins/process/importMasterData/`](stfw/plugins/process/importMasterData/)）の実装例です。
**複数シナリオで共有するテスト共通のマスタ/参照データ**（ここでは口座名義 `users`）を投入します。

共通データは特定シナリオに属さず、プロジェクト共通の場所に集約します。

```
stfw/config/plugins/process/importMasterData/data/appdb/users.csv   # ← 全シナリオで共有
```

各シナリオは `importMasterData` プロセスの config で `tables: [users]` と宣言するだけで、
この共通データを取り込めます。

DB 投入は再実装せず、次の 2 段で実現しています。

1. **ファイル操作**: 組込み `importPostgres` が読む（プロセス配下の）`data/appdb/users.csv` から、
   共通データ `config/plugins/process/importMasterData/data/appdb/users.csv` へ **symlink を張る**
   （実体はコピーせず共通データを唯一の正とする）。プロセス配下の `data/` は gitignore 済み。
2. **委譲**: 委譲先の組込み `importPostgres` を先頭で確保（無ければ早期エラー）し、その `execute` を
   接続系の env を訳して呼び出す。

### updateBizdate — SUT の業務日付を進める

`_020` / `_030` の `_10_arrange` は `updateBizdate`
（[`stfw/plugins/process/updateBizdate/`](stfw/plugins/process/updateBizdate/)）の実装例です。
SUT の業務日付テーブル `biz_calendar`（単一行 `id='system'`）を、**実行中の bizdate ディレクトリの
業務日付**へ更新します。

観点は **stfw の実行コンテキスト env の活用**です。stfw は bizdate 階層以下のプロセスへ
`stfw_bizdate`（YYYYMMDD）を注入するため、シナリオ側に日付をハードコードする必要がなく、
**bizdate ディレクトリ名が業務日付の唯一の正**になります。

1. **CSV 生成**: `stfw_bizdate` から `data/appdb/biz_calendar.csv`（プロセス配下）を生成する。
   プロセス配下の `data/` は gitignore 済み。
2. **委譲**: 組込み `clearPostgres` で `biz_calendar` を初期化（`COPY` は追記のため）し、
   組込み `importPostgres` の `execute` を接続系の env を訳して呼び出す。

`plugins/process/{type}/` に置くだけで組込みより優先して解決されます（プラグイン契約の詳細は
各プラグインの README（[importMasterData](stfw/plugins/process/importMasterData/README.md) /
[updateBizdate](stfw/plugins/process/updateBizdate/README.md)）と
[`../../docs/GUIDE.md`](../../docs/GUIDE.md) を参照）。

## わざと失敗させてみる

Assert が本当に効いていることを確かめるには、期待値を書き換えて再実行します。
比較不一致の扱いは compare プラグインの `on_mismatch` 設定で **2 つの運用モード**から選べるため、
ここで両方を試します。あわせて、失敗からの立て直しに使う**部分実行**（`--only` / `--from`。前回の続きから始めるには `--resume` を併用）も
ここで試します。

| モード | `on_mismatch` | 不一致時の挙動 | 用途 |
|---|---|---|---|
| 回帰テスト運用（既定） | `error` | compare が **Error** → 後続は**実行されない**、exit code `6` | CI で回帰を即検知して止める |
| 差分確認運用 | `warn` | compare が **Warn** → **後続を継続**、exit code `3` | 完走させて全比較結果を鳥瞰する |

### パターン 1: `error` — 最初の比較 NG で止まる（既定）

```sh
# 例: Day1 の期待残高を 1500 → 9999 に変える
vi stfw/scenario/daily-balance/_020_20240101/_50_assert_compare/expect/_40_collect_exportPostgres/appdb/accounts.csv
docker compose run --rm stfw run daily-balance
echo $?   # => 6 (Error)
```

`_020` の compare が差分を検出して **Error** になり、後続の `_030_20240102`（Day2）は
実行されません（レポートにも現れません）。回帰を即検知できる一方、Day2 の比較結果は分かりません。

### 直して部分実行で確認する（`--resume` + `--only` / `--from`）

Error を直すとき、毎回シナリオ全体を回し直す必要はありません。**部分実行**を使います
（パスはシナリオ相対の `{bizdate_dir}[/{process_dir}]`。`--from` / `--only` は排他）。
compare は前回の run が収集したエビデンスを読むため、**`--resume`** で前回の run から引き継ぎます
（付けないと `evidence not found` で Error になります）。

```sh
# 1. 失敗した compare だけをピンポイント再実行し、NG を再現する (全体を回さないので数秒)
docker compose run --rm stfw run --resume --only _020_20240101/_50_assert_compare daily-balance
echo $?   # => 6 (期待値はまだ間違ったまま)

# 2. 期待値を直し (9999 → 1500)、compare だけで修正を確認する
vi stfw/scenario/daily-balance/_020_20240101/_50_assert_compare/expect/_40_collect_exportPostgres/appdb/accounts.csv
docker compose run --rm stfw run --resume --only _020_20240101/_50_assert_compare daily-balance
echo $?   # => 0 (修正 OK)

# 3. エラー箇所から最後まで再開する (Day1 のデータ投入・Act はやり直さない)
docker compose run --rm stfw run --resume --from _020_20240101/_50_assert_compare daily-balance
echo $?   # => 0 (compare 以降 → Day2 まで完走)
```

- **`--resume`**: 最新の完了済み run（失敗で終わったものも含む）の収集結果を引き継ぐ。期待値などの
  修正は `scenario/` 側が優先される。間に別の run を挟んだときは `--resume={run_id}` で引き継ぎ元を指定する
- **`--only`**: 指定サブツリーだけ実行する。シナリオ変更時のピンポイント動作確認向け
  （「期待値や比較レイアウトを直す → compare だけ回す」の高速イテレーション）
- **`--from`**: 指定ノードから最後まで実行する。準備不足などで Error 終了した run を、
  直した箇所から再開する用途向け
- スキップしたノードの副作用（データ投入等）は再現されません。`--resume` が引き継ぐのは実行ワークスペースの
  ファイルだけなので、部分実行は **DB 等の外部状態が
  前回 run の続きで残っていること**が前提です（本例ではコンテナが起動している限り成立）

### パターン 2: `warn` — 完走して比較 NG を鳥瞰する

もう一度 Day1 の期待残高を 1500 → 9999 に変えたうえで、今度は比較 NG を **Warn** として
扱ってみます。

プロジェクト共通の compare 設定
[`stfw/config/plugins/process/compare/config.yml`](stfw/config/plugins/process/compare/config.yml)
の `on_mismatch` を `warn` に書き換えます（1 箇所の変更で全 compare プロセスが切り替わります）。

```yaml
stfw:
  process:
    compare:
      compare_files_version: v2.3.1
      on_mismatch: warn # error から書き換え
```

```sh
docker compose run --rm stfw run daily-balance
echo $?   # => 3 (Warn あり・Error なし)
```

`_020` の compare は **Warn**（黄）として記録され、**Day2 の `_030` まで完走**します。
HTML レポート（`http://localhost:8088`）では Warn バッジが黄色で一覧表示されるため、
**どの業務日のどの比較が NG だったかを 1 枚で鳥瞰**できます。期待値の洗い替えや
仕様変更直後の「差分がどこまで波及しているか」の確認に向いています。

試し終えたら、期待値と `on_mismatch` を元に戻します。

```sh
git checkout -- stfw/scenario/daily-balance/_020_20240101/_50_assert_compare/expect \
                stfw/config/plugins/process/compare/config.yml
```

## ドキュメント / spec（ラウンドトリップ）

シナリオのツリー（=正）から、機械可読な **spec** と人が読む**ドキュメント**をまとめて生成できます
（リバース生成）。逆に spec からツリーを再生成することもできます。

| コマンド | 生成物 | 用途 |
|---|---|---|
| `stfw scenario reverse daily-balance` | [`stfw/docs/daily-balance.yml`](stfw/docs/daily-balance.yml) + [`.md`](stfw/docs/daily-balance.md) | tree → spec (`.yml`) + doc (`.md`) をセット生成 |
| `stfw scenario scaffold <spec.yml> [--sync]` | ディレクトリ骨格 | spec → tree を生成／差分同期（往復の入口） |

- `reverse` は各階層の `metadata.yml`（`description` / `requirement_specifications`）と
  `config/config.yml` を読み取ります。本例では assert プロセスに `REQ-01`〜`REQ-03` を紐づけ、
  doc（`.md`）の「要求トレーサビリティ」表に「どの要求をどの process が検証するか」が出力されます。
- spec（`.yml`）はツリーと可逆で、`reverse → scaffold → reverse` は**完全一致**（骨格：seq /
  bizdate / group / type / description / requirement_specifications / config.yml のサブツリー）。
  data CSV・script・expect などの葉は対象外です。

同梱の `stfw/docs/daily-balance.{yml,md}` は上記コマンドで生成した実出力です。手元で再生成するには
（stfw サービスの作業ディレクトリ `/work` が `stfw/` にマウントされます。既定出力先は `docs/`）:

```sh
docker compose run --rm stfw scenario reverse daily-balance
```

> 詳細は [`../../docs/GUIDE.md` §8](../../docs/GUIDE.md) を参照。

## ディレクトリ

```
examples/daily-balance/
├── run.sh              # 一発実行スクリプト
├── compose.yaml        # SUT(postgres + api) + jaeger(トレース) + stfw + nginx(レポート)
├── sut/                # テスト対象システム (トイ REST API + スキーマ)
│   ├── main.go
│   ├── schema.sql      # biz_calendar(業務日付) / users(マスタ) / accounts(残高) / transactions
│   └── Dockerfile
└── stfw/               # stfw プロジェクト (stfw init 相当 + シナリオ)
    ├── stfw.yml                                             # stfw.db.* = DB 接続先の単一ソース
    ├── config/
    │   ├── inventory/local.yml
    │   └── plugins/process/                                 # プロセスプラグインの共通設定
    │       ├── {clear,import,export}Postgres/config.yml     #   接続系 (${stfw_db_*} 参照)
    │       ├── updateBizdate/config.yml                     #   DB 接続系を共通化
    │       ├── importMasterData/
    │       │   ├── config.yml                               #   DB 接続系を共通化
    │       │   └── data/appdb/users.csv                     #   シナリオ共通のマスタデータ
    │       └── compare/compare_layout/                      #   シナリオ共通の比較レイアウト
    │           ├── accounts.json                            #   残高 CSV (id をキーに突合)
    │           └── transactions.json                        #   取引履歴 CSV (連番 id を除外)
    ├── plugins/            # カスタムプラグイン
    │   └── process/
    │       ├── importMasterData/   # 共通データ → 組込み importPostgres へ委譲
    │       └── updateBizdate/      # stfw_bizdate → biz_calendar 更新 (clear/import へ委譲)
    ├── docs/               # リバース生成物 (spec + doc の実出力例)
    │   ├── daily-balance.yml
    │   └── daily-balance.md
    └── scenario/daily-balance/
        ├── _010_20240101/  # データ準備: clear→importMasterData→import (取引は流さない)
        ├── _020_20240101/  # Day1: updateBizdate→act→collect→assert
        └── _030_20240102/  # Day2: updateBizdate→act→collect→assert (繰越)。名前が毎回変わるレポートの compareRegex も
```

接続情報は config に直書きせず、inventory（ホスト解決）と secret（パスワード）から解決します。
`run.sh` が生成する `stfw/config/encrypt/`・`stfw/config/passwd/`（デモ用鍵・クレデンシャル）は
git 管理外です。

## 比較レイアウトの共通化

エクスポート CSV の突合は、**シナリオ共通の比較レイアウト**
（`stfw/config/plugins/process/compare/compare_layout/*.json`）で項目単位・キー対応付けに
しています。行全体のテキスト比較と違い、物理的な行順に依存しません。

- **transactions.json**: 連番 `id`（BIGSERIAL。clear の全行 DELETE ではシーケンスが
  リセットされず再実行のたびにずれる）を `criteria: "Ignore"` で比較除外し、`account_id` + `bizdate` を
  `compareKey`（行の対応付けキー）、`amount` を `criteria: "Equal"` で厳密比較
- **accounts.json**: `id` を `compareKey`、`balance` を `criteria: "Equal"`

compare プラグインはこのディレクトリを `COMPAREFILES_CLASSPATH` として compare-files へ渡します。
レイアウトは後勝ちマージのため、プロセス固有の上書きが必要なら従来どおり各プロセスの
`config/compare_layout/` に同じ `fileRegexPattern` で定義できます。起動設定
（`compare_files.{json,yaml,yml}`）はプロセスローカル `config/` が最優先です（AS-BUILT §4.11）。

レイアウトの書き方は compare-files リポジトリの [比較レイアウトリファレンス](https://github.com/scenario-test-framework/compare-files/blob/master/docs/compare_layout.md) と [agent skills](https://github.com/scenario-test-framework/compare-files/tree/master/.claude/skills/compare-layout) を参照してください。

## 名前が毎回変わるファイルの突合（compareRegex）

`_030_20240102` の `_45_collect_scripts` は、残高 API の応答を「日次残高レポート」として
**出力時刻入りの名前**（`evidence/api/balance_report_{YYYYMMDDHHMMSS}.json`）で保存します。
実システムのバッチが日時入りのファイルを書き出す状況の代役です。

名前が実行ごとに変わるため、`compare`（相対パスが同じファイルを組み合わせるディレクトリ比較）では
突合できません。そこで **`_55_assert_compareRegex`** が、比較対象設定
[`config/compare_target.csv`](stfw/scenario/daily-balance/_030_20240102/_55_assert_compareRegex/config/compare_target.csv)
の正規表現で期待値と組み合わせます:

```csv
expect/_45_collect_scripts/api,actual/_45_collect_scripts/api,balance_report_\d{14}\.json
```

- 期待値 `expect/_45_collect_scripts/api/balance_report_20240102000000.json` は正規表現に一致する名前の 1 例
- 比較方法がディレクトリ名（`_compare` / `_compareRegex`）で読めるよう、プロセスタイプを分けている
- 収集プロセスも分けているので、`_50_assert_compare` の期待値には `_45_collect_scripts` を置かない
  （置くと、名前の変わるファイルが「片側だけにあるファイル」として差分になる）

わざと失敗させるなら、期待値の `1300` を別の値に書き換えて `./run.sh` を実行すると、
`_55_assert_compareRegex` が差分を検出します（`result/CompareSummary.csv` に `NG`）。

## 設定の共通化（プロジェクト共通 config とプロセス差分）

プラグインの設定は「プラグイン既定 → プロジェクト共通 `config/plugins/process/{type}/config.yml`
→ プロセス `config/config.yml`」の 3 層チェーンで解決されます（全プラグイン共通の仕組み）。
**シナリオを跨いで同じ設定はプロジェクト共通に置き、プロセスには差分だけを書く**のがルールです。

この example では次を共通化しています。

| type | 共通化した設定 | プロセス側の差分 |
|---|---|---|
| `clearPostgres` / `importPostgres` / `exportPostgres` | 接続系（host_group / port / database / user） | `tables` のみ |
| `importMasterData` / `updateBizdate`（カスタム） | 接続系 | `tables` のみ / 差分なし |
| `invokeRest` | `host_group: api` | 差分なし（スクリプトは既定の `script.js`） |
| `compare` | `compare_files_version` | 差分なし |
| `compareRegex` | なし（既定値のまま。比較レイアウトも使わない。置くなら `config/plugins/process/compareRegex/compare_layout/`） | 差分なし（組み合わせは `config/compare_target.csv`） |

特に DB 接続系は、各シナリオのプロセス config に書くとユーザーを変えたときに全プロセスを
直す必要があり、直し忘れやすくなります。そこで **接続系はプロジェクト共通の上書き設定に
一本化** し、各プロセスの `config/config.yml` は `tables` だけを書きます。

```
stfw.yml                                    ← host_group / database / user を単一ソースで宣言 (stfw.db.*)
config/plugins/process/{type}/config.yml   ← ${stfw_db_*} 参照を type ごとに共通定義
scenario/.../{process}/config/config.yml   ← tables のみ (差分がなければ {})
```

- 設定の上書きチェーン（§8.1）: プラグイン既定 → `config/plugins/process/{type}/` →
  各プロセス `config/config.yml`。共通値は真ん中の層に置きます。
- `host_group` / `database` / `user` の値そのものは **`stfw.yml` の `stfw.db.*` が単一ソース**です。
  共通設定は `${stfw_db_host_group}` / `${stfw_db_database}` / `${stfw_db_user}` で参照します。
  `stfw run` 開始時に stfw.yml の値が環境へ export され、config チェーンの `${...}` 展開で
  解決されます（AS-BUILT §8.2）。
- `port` は**プラグイン既定（5432）と同値なら書きません**。既定値の再記載は重複です
  （変える場合だけ共通設定で上書きします）。

```yaml
# stfw/stfw.yml — 接続先 DB の identity をここ 1 か所で管理 (探しやすい)
stfw:
  db:
    host_group: db
    database: appdb
    user: appuser
```

> SUT 側（`compose.yaml` の postgres/api）は「テスト対象そのものの DB 定義」なので compose に
> 置きます。`stfw.yml` の `stfw.db.*` はそこへ接続する側の宣言で、値を一致させます。
> 接続先ホスト・パスワードは `stfw.yml` に書かず、inventory + secret で解決します（禁止契約）。
