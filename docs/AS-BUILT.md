# stfw v1.0 As-Built ドキュメント（実装契約仕様書）

本書は stfw v1.0（Go 実装・ブランチ `feature/v1-go-rearch`）の **実装から起こした技術仕様書** です。
すべての記述は実コード・テスト・ゴールデンファイルを根拠とし、各節末尾に「根拠」としてファイルパスを記載します。

- 読者: stfw を利用するテスト担当者 / stfw を保守する開発者
- 位置付け: 実装契約（互換境界・スキーマ・規約）の正確な定義の集約。利用手順は [README.md](../README.md) を参照

---

## 1. システム概要とアーキテクチャ

### 1.1 概要

stfw は業務日付をまたぐシナリオテストをディレクトリ規約で記述し、単一バイナリで自動実行する CLI である。

| 項目 | 内容 |
|---|---|
| 実装言語 | Go 1.26（`go.mod`: `go 1.26.0` / `toolchain go1.26.12`） |
| 配布形態 | 単一バイナリ（実行エンジン内包・常駐サービスなし・外部データストアなし） |
| 主要依存 | cobra（CLI）, yaml.v3（設定）, filippo.io/age（暗号化）, OpenTelemetry SDK（OTLP）, smallstep/pkcs7（旧形式 secret 復号）, go-internal/testscript（受け入れテスト） |
| 静的資産 | プロジェクトテンプレート・同梱プラグイン・デフォルト設定・HTML テンプレートを `go:embed` でバイナリに同梱（`assets/assets.go`） |
| 永続化 | プロジェクトディレクトリ配下のファイルのみ（stfw.yml / journal.jsonl / age 暗号化ファイル / 静的 HTML） |
| 実行モデル | 逐次実行（1 実行 = 1 プロセス）。エラー時は後続の兄弟ノードを実行せず停止。例外として組込み `parallel` プロセス配下の子プロセスのみ並走する（§4.14） |
| 実行分離 | 実行はシナリオツリーを run ワークスペース（`.stfw/runs/{run_id}/workspace/{scenario_name}/`）へ複製した上で行い、`scenario/` 配下（正本）には書き込まない。複数の `stfw run`（同一シナリオを含む）を同一プロジェクトで並走できる（§5.7） |

### 1.2 レイヤー構成（5 層モジュラモノリス）

```mermaid
graph TD
P["presentation<br/>(cli / logger)"] --> U["usecase<br/>(initialize / scaffold / validate / runscenario /<br/>status / report / inventory / secret / sshtrust / plugin)"]
U --> D["domain<br/>(scenario / run / notify / project — 標準ライブラリのみ)"]
U --> R["repository<br/>(config / journal / scenariotree / plugin / hooks /<br/>secret / inventory / report / scaffold)"]
R --> D
R --> G["gateway<br/>(scriptexec / otlptrace / sshkeyscan / htmlwriter)"]
```

| レイヤー | 実パッケージ | 責務 |
|---|---|---|
| presentation | `internal/presentation/cli`, `internal/presentation/logger` | cobra によるコマンド・フラグ定義、終了コードへの変換、slog + マスキング Writer のセットアップ |
| usecase | `internal/usecase/{initialize,scaffold,validate,runscenario,status,report,inventory,secret,sshtrust,plugin}` | ビジネスフロー制御。`runscenario` が実行オーケストレーション（ツリー走査 → スクリプト実行 → ジャーナル追記 → 投影）を担う |
| domain | `internal/domain/{scenario,run,notify,project}` | 依存ゼロの純粋ロジック（値オブジェクト・状態遷移・イベント定義）。他レイヤー・外部ライブラリに依存しない |
| repository | `internal/repository/*` | ファイルアクセス抽象（ドメインモデル ⇔ ファイル表現の変換） |
| gateway | `internal/gateway/*` | Driven 側 I/O（外部プロセス起動・OTLP 送信・ssh-keyscan・HTML 書き出し） |

レイヤー間はインターフェースを介さず直接依存する（IF なし・一方向依存のみ）。

### 1.3 domain の BC（境界づけられたコンテキスト）分割

| BC | パッケージ | 分類 | 内容 |
|---|---|---|---|
| scenario（シナリオ構造管理） | `internal/domain/scenario` | Core | ディレクトリ命名規約の値オブジェクト（Bizdate / Seq / Group / ScenarioName）、階層判定、走査規則を内包する ScenarioTree、規約違反 Violation |
| run（実行管理） | `internal/domain/run` | Core | RunID / NodeID 導出、ジャーナルイベント定義、状態遷移（NodeStatus / StepStatus）、Run 集約（Apply / Replay）、終了コード |
| notify（通知管理） | `internal/domain/notify` | Supporting | ジャーナルイベント → OTLP スパン記述への投影（Projector / Span）。OTel SDK には依存しない |
| project（プロジェクト環境管理） | `internal/domain/project` | Supporting | プロジェクト識別（stfw.yml）、init / keygen / secret 保存の可否判定、inventory のホスト選択、secret ファイル名導出 |

BC 間の共有は ID とジャーナルイベントのみである。notify・HTML レポートは run が発行するジャーナルイベントの投影であり、独自の状態を持たない。
この構成は `docs/arch/latest/arch-design.md` のレイヤー依存図・コンテキストマップと一致する（相違点は本書末尾ではなく保守者向け完了報告に列挙）。

> 根拠: `internal/` 配下パッケージ構成全体, `assets/assets.go`, `go.mod`, `docs/arch/latest/arch-design.md`（レイヤー依存図・BC 定義）

---

## 2. CLI リファレンス

### 2.1 共通仕様

| 項目 | 仕様 |
|---|---|
| バージョン | `stfw --version`。ビルド時に `-ldflags -X ...cli.Version=` で注入（未注入時 `1.11.0-dev`） |
| グローバルフラグ | `-l, --log-level <error\|warn\|info\|debug\|trace>`（未指定時は stfw.yml の `stfw.loglevel`、不明値は info） |
| ログ出力 | slog TextHandler を **stderr** へ出力（stdout はコマンド出力専用）。マスキング Writer（§9.4）を必ず経由する |
| プロジェクトディレクトリ解決 | ① 環境変数 `STFW_PROJ_DIR` → ② カレントから上位への `stfw.yml` 探索 → ③ カレントディレクトリ（未初期化とみなす） |

### 2.2 終了コード

| コード | 定数 | 発生条件 |
|---|---|---|
| 0 | ExitSuccess | 正常終了。validate の警告のみの場合も 0 |
| 3 | ExitWarn | `stfw run` が Warn あり・Error なしで完走した場合（差分確認モードの CI 検知用、§4.6）。`stfw plugin install` でインストール済みプラグインを再インストールした場合（v0.2 互換） |
| 6 | ExitError | 上記以外の全エラー（validate のエラー違反・run の Error・引数パースエラーを含む） |

この 0 / 3 / 6 の体系はプラグイン実行契約の終了コード（§4.6）と同一の定義（`run.ExitCode`）を共有する。

### 2.3 コマンド一覧

| コマンド | 引数・フラグ | 動作 |
|---|---|---|
| `stfw init [--skip-plugin-init]` | なし | 同梱テンプレートをプロジェクトディレクトリへ展開（sample シナリオ・フック雛形・inventory・stfw.yml・.gitignore）。`stfw.yml` が既に存在する場合はエラー（再初期化禁止）。展開後、解決可能な全プラグインの provisioning（`bin/install/install`）を自動実行する（`--skip-plugin-init` で抑止。個々の失敗は warn 継続、§4.8） |
| `stfw new scenario <name>` | name | `{proj}/scenario/{name}/` を作成し `metadata.yml` を生成（冪等）。`scenario/` ディレクトリと stfw.yml の存在が前提 |
| `stfw new bizdate <seq> <bizdate>` | seq, bizdate（YYYYMMDD） | カレントがシナリオディレクトリであることを要求。`_{seq}_{bizdate}/metadata.yml` を生成（冪等） |
| `stfw new process <seq> <group> <type>` | seq, group, type | カレントが業務日付ディレクトリであることを要求。プラグインを解決し `_{seq}_{group}_{type}/` を**削除して作り直し**、プラグイン `template/` を展開 + `metadata.yml` 生成（`template/` が無いプラグインは既定 `config.yml` を `config/config.yml` として複製し、`plugin.yml` の `provision_keys` のキーは除く。§4.7） |
| `stfw scenario reverse <name> [-o, --out-dir <dir>]` | name | シナリオから spec (`<name>.yml`) + doc (`<name>.md`) をセット生成 (tree → spec + doc、§12)。既定出力先 `docs/` |
| `stfw scenario scaffold <spec.yml> [--sync]` | spec ファイルパス | spec (structured yaml) からシナリオ骨格を生成 (spec → tree、§12 往復の入口)。既存シナリオディレクトリはエラー (`--sync` で差分同期: 追加/維持/削除) |
| `stfw validate [scenario...]` | 省略時は全シナリオ | ディレクトリ規約・プラグイン解決可否・`config/config.yml` 存在を静的検証。エラー違反があれば exit 6、警告のみは exit 0 |
| `stfw run [-d, --dry-run] [--from <path>] [--only <path>] [--resume[=<run_id>]] <scenario...>` | 1 つ以上のシナリオ名 | 内蔵ランナーで実行（§4, §5）。実行前に validate 相当の静的検証を自動実行。実行対象シナリオを run ワークスペースへ複製してから実行する（§5.7。`scenario/` 正本には書き込まない）。dry-run は execute / post_execute をスキップ。`--from` / `--only` は部分実行（§3.4。排他・指定時はシナリオ 1 つのみ。path は `{bizdate_dir}[/{process_dir}]` のシナリオ相対）。`--resume` は前 run のワークスペースを引き継ぐ resume（§5.8。値省略時は最新の**完了済み** run（成否は問わない。実行中・初期化中の run は除く）、指定時は `--resume=<run_id>` 形式）。終了コードは全 Success=0 / Warn あり（Error なし）=3 / Error あり=6（§4.6） |
| `stfw status [run_id]` | 省略時は最新 run | ジャーナルをリプレイして階層ツリーとステータスを表示。未開始の run は `run [NotStarted]`（§5.5）。stdout が端末のときはステータスを色付けする（Success=緑 / Warn=黄 / Error=赤 / Blocked・NotStarted=灰。パイプ時は色なし） |
| `stfw report [run_id] [-o, --out <dir>]` | 省略時は最新 run / `.stfw/reports` | ジャーナルから HTML レポート（index.html + runs/{run_id}.html）を再生成。未開始の run はエラー（exit 6。§5.5） |
| `stfw inventory list [group]` | 省略時は `all` | グループのホスト一覧を改行区切り出力（昇順・重複排除。未定義グループは空出力） |
| `stfw inventory exists <group>` | group | グループの存在を `true` / `false` で出力 |
| `stfw inventory arch <host>` | host | ホストに設定された arch を出力（未設定・未定義ホストは空行）。収集系プラグインが logfilter バイナリを arch 別に送り分けるために使う（§4.8） |
| `stfw secret keygen [-f, --force]` | | age（耐量子）キーペア生成。既存キーは `--force` 必須（登録済みの secret は復号できなくなる。残したまま鍵を替えるときは `secret rotate`）。受信者公開鍵（`age1pq1...`）を stdout 出力 |
| `stfw secret rotate` | なし | 新しい鍵を作り、登録済みの age 形式の secret をすべて暗号化し直す。受信者公開鍵を stdout 出力（§9.3） |
| `stfw secret set [-f, --force] <host> <user> [password]` | password 省略時: 端末なら非エコー対話入力、パイプなら stdin 1 行 | age 暗号化して `config/passwd/{host}-{user}` へ保存。既存エントリは `--force` 必須 |
| `stfw secret show <host> <user>` | | 復号して stdout へ表示（意図的な表示のためマスキング登録しない） |
| `stfw secret migrate` | なし | v0.2 形式（openssl S/MIME）の secret を age へ一括変換（§9.2） |
| `stfw ssh trust <host\|group>` | inventory グループ名 or 単一ホスト | SSH サーバキーを `~/.ssh/known_hosts` へ登録（§9.6） |
| `stfw plugin list` | なし | プロセスプラグイン名一覧（プロジェクト + 同梱の和集合・`_` 始まり除外・昇順） |
| `stfw plugin install <type>` | type | プラグインの `bin/install/install` を実行。インストール済みは警告終了（exit 3）。設定を読む前に、`stfw run` と同じく stfw.yml のフラット化結果を環境変数へ export する（§8.2。プラグイン設定の `${...}` が install と run で同じ値に展開されるように。v1.9.0〜） |
| `stfw plugin mysql-tsv-to-csv` | なし（stdin→stdout） | 隠しコマンド。`mysql --batch` 出力を RFC4180 CSV へ変換する組込み RDBMS プラグイン用ヘルパ（§4.9） |
| `stfw plugin redis-encode-row` | `--key/--type/--ttl`（stdin→stdout） | 隠しコマンド。redis 値を正規化し CSV 1 行へ変換する組込み Redis プラグイン用ヘルパ（§4.10） |
| `stfw plugin redis-decode` | なし（stdin→stdout） | 隠しコマンド。export CSV を redis-cli コマンド列へ変換する組込み Redis プラグイン用ヘルパ（§4.10） |

> 根拠: `internal/presentation/cli/*.go`（全コマンド定義）, `internal/domain/run/exitcode.go`, `internal/presentation/logger/logger.go`, `test/acceptance/testdata/script/{init_初期化する場合_雛形を展開し再初期化を拒むこと,new_シナリオを作成する場合_ディレクトリ規約で生成すること,validate_規約違反の場合_エラーになること,status_異常系の場合_エラーになること,report_run中とオンデマンドの場合_HTMLを生成すること,inventory_グループを問い合わせる場合_ホストを解決すること,secret_鍵生成とパスワード設定の場合_暗号化して保存すること,sshTrust_未登録ホストの場合_knownhostsへ登録すること,plugin_listとinstallの場合_解決順で操作できること,reverse_treeを入力する場合_specとdocを生成すること,scaffold_specを入力する場合_treeを生成すること,roundtrip_specを往復する場合_同一に戻ること}.txtar`

---

## 3. ディレクトリ規約（互換境界 1）

### 3.1 階層構造

```
{proj}/                                  # stfw.yml の存在がプロジェクトルートの識別条件
└── scenario/                            # シナリオルート（固定名）
    └── {scenario_name}/                 # シナリオ（深さ 2）
        └── _{seq}_{bizdate}/            # 業務日付（深さ 3）
            └── _{seq}_{group}_{type}/   # プロセス（深さ 4）
                ├── config/config.yml    # プロセス設定（必須。validate がエラー検出）
                ├── metadata.yml
                └── scripts/             # scripts タイプのステップ配置先
```

階層判定は「プロジェクトルートからの相対深さ」で行う（scenario ルート = `scenario` そのもの、シナリオ = 深さ 2、業務日付 = 深さ 3、プロセス = 深さ 4）。

プロセスディレクトリは原則として階層の葉であり、配下のディレクトリは実行対象にならない。
唯一の例外は組込み `parallel` タイプで、プロセスディレクトリ直下に**子プロセスディレクトリ**
（親と同形式 `_{seq}_{group}_{type}`）を持ち、それらを並走させる（契約の詳細は §4.14）。

### 3.2 値オブジェクトの検証規則

| 要素 | 形式 | 検証規則（生成時に強制） |
|---|---|---|
| scenario_name | 任意文字列 | 空・`.`・`..`・パス区切り（`/` `\`）を禁止 |
| seq | 数字列 | 半角数字のみ（1 文字以上）。先頭ゼロは保持（内部表現は文字列） |
| bizdate | `YYYYMMDD` | 8 桁の半角数字 **かつ実在する日付**（`time.Parse("20060102")` が通ること）。v0.2 は桁数・数字のみの検査だったが v1.0 で実在日付検証を追加 |
| group | 任意文字列 | 空・`_`・パス区切りを禁止（`_` 区切りパースの保護） |
| process_type | 任意文字列 | 空・`_`・パス区切りを禁止 |

### 3.3 ディレクトリ名のパース規則

| 階層 | 形式 | パース |
|---|---|---|
| 業務日付 | `_{seq}_{bizdate}` | `_` で分割して 3 要素・先頭要素が空であること。seq / bizdate は上記の値オブジェクト検証を通す |
| プロセス | `_{seq}_{group}_{type}` | `_` で分割して 4 要素・先頭要素が空であること。seq / group / type を検証 |

v0.2 は `cut -d '_'` で切り出すのみだったが、v1.0 はパース後の値オブジェクト検証まで行う。

### 3.4 走査規則（実行対象と実行順）

- **`_` 始まりのディレクトリのみ** を実行対象とする（業務日付・プロセス階層に適用）
- 実行順は **ディレクトリ名の昇順**（Go の文字列比較 = バイト順）
- シナリオの実行順: `stfw run` で指定した順（重複除去）。指定なし（validate 等）は名前昇順
- scripts のステップ: `scripts/` **直下のファイルのみ**（サブディレクトリは対象外・symlink はファイル実体なら対象）を名前昇順

**部分実行（`stfw run --from` / `--only`）**

失敗した run のやり直し（途中から再開）と、特定ノードのピンポイント実行のための実行対象フィルタ。
実行順は変えず、実行対象のみを絞り込む。

| フラグ | 引数 | 動作 |
|---|---|---|
| `--from {bizdate_dir}[/{process_dir}]` | シナリオ相対パス（ディレクトリ名の完全一致） | 指定ノードより実行順で前のノードをスキップし、指定ノードから最後まで実行する。process まで指定した場合、その bizdate 内の先行 process のみスキップし、後続 bizdate は全 process を実行する |
| `--only {bizdate_dir}[/{process_dir}]` | 同上 | 指定ノードのサブツリーのみ実行する（bizdate 指定なら配下全 process、process 指定ならその process のみ） |

- `--from` と `--only` は**排他**（同時指定はエラー）。空値の明示指定（`--from=` / `--only=`）もエラー（全体実行へ化けさせない）。`--dry-run` とは併用できる。
- 部分実行時は run に指定できるシナリオは **1 つのみ**（複数指定はエラー）。
- 指定ノードが存在しない場合は **fail-fast**（run_id 採番・ジャーナル作成前にエラー。§3.5 の実行前ゲートと同じ扱い）。
- 静的検証（validate 相当・requires・接続情報直書き）は**フィルタ前のシナリオ全体**に対して行う。
- スキップされたノードは実行されず、**ジャーナルへ一切記録されない**（node_start / node_end もフックも無い）。
  実行されるノードの祖先階層のフック（run / scenario / 実行対象を含む bizdate の setup・teardown）は通常どおり実行される。
- **スキップした前提の再現はユーザー責務**: `--from` / `--only` で飛ばしたノードの副作用（データ投入等）は再現されない。
- **部分実行も新しい実行ワークスペースで実行される**（§5.7）: 過去 run のワークスペース内エビデンスは既定では参照されない。前 run の生成物（エビデンス・実行時生成の入力）を引き継いで途中から再開するには **`--resume` を併用する**（§5.8）。resume なしで compare を含む部分実行を行う場合は、依存する収集プロセスを実行対象に含める必要がある（例: `--only {bizdate_dir}` で bizdate 全体を実行する）。

### 3.5 validate の検出項目

| レベル | 検出内容 |
|---|---|
| error（exit 6） | 業務日付・プロセスディレクトリ名の形式違反 / プロセスタイプのプラグイン未解決（`process-plugin: {type} is not installed`）/ `config/config.yml` 不存在 / **接続情報（`host` / `hosts` / `password` / `passwd`）の config 直書き**（§4.7） |
| warn（exit 0） | シナリオ配下に残存する `*.dig` ファイル（v1.0 では不要・削除推奨） / **プラグイン `plugin.yml` の `requires` に宣言された前提コマンドが PATH に存在しない**（§4.7） / **プロセスの `config/config.yml` に `plugin.yml` の `provision_keys`（ツールの版など）が書かれている**（使われない。プロジェクト共通 `config/plugins/process/{type}/config.yml` で指定する。§4.7） |

出力形式は 1 違反 1 行: `[{level}] {対象}: {メッセージ}`。`{対象}` はディレクトリ規約・接続情報違反ではプロジェクトルート相対パス、プラグイン依存（requires）違反ではプロセスタイプ名（ディレクトリに紐づかないため）。同じ検証が `stfw run` の開始前にも自動実行され、エラー違反があれば run は開始されない。実行前ゲートでは requires 欠落も **error 扱い**（validate は環境非依存でないため警告に留めるのと対）で、run は fail-fast する（ジャーナルを作成しない）。

> 根拠: `internal/domain/scenario/{bizdate,seq,group,name,dirname,hierarchy,tree,filter,violation}.go`, `internal/repository/scenariotree.go`, `internal/usecase/validate/validate.go`, `internal/usecase/runscenario/runscenario.go`（run 前検証・部分実行フィルタ）, `test/acceptance/testdata/script/{validate_規約違反の場合_エラーになること,run_fromを指定する場合_指定ノード以降のみ実行すること,run_onlyを指定する場合_指定サブツリーのみ実行すること,run_部分実行の指定が不正な場合_failfastすること}.txtar`

---

## 4. プラグイン実行契約（互換境界 2）

### 4.1 契約の骨子

- 入力: 環境変数（§4.5）。プロセスの `env` は `os.Environ()` に契約変数（キー昇順）を追記したもの
- 出力: リターンコード（0 = Success / **3 = Warn: 記録して続行** / その他の非 0 = Error: 停止 + Blocked 伝播。§4.6）
- 実装言語: 任意（実行可能ファイルを直接 exec する。shebang 解釈は OS に委ねる）

### 4.2 プロセス 5 フェーズ

プロセス 1 件の実行は次の順で進む:

```
setup（階層フック） → pre_execute → execute → post_execute → teardown（階層フック）
```

| 規則 | 内容 |
|---|---|
| dry-run | `execute` / `post_execute` をスキップ（`pre_execute`・setup / teardown フック・ステップの計画列挙は行う） |
| setup 失敗 | プロセスを Error とし、**teardown も実行しない**（v0.2 互換） |
| フェーズ失敗 | 非 0・非 3 の時点で後続フェーズを実行せず Error。exit 3 は Warn として記録し後続フェーズを続行する（§4.6） |
| teardown 失敗 | プロセスの結果に影響しない（警告ログのみ） |
| teardown への追加 env | `stfw_run_status`（`Success` / `Warn` / `Error`）と `stfw_process_retcode`（`0` / `3` / `6`） |

プロジェクト独自プラグイン（type ≠ scripts）の場合:

- エントリポイント: `{plugin}/bin/run/{pre_execute,execute,post_execute}`（作業ディレクトリは **プロセスディレクトリ**）
- 実行前提: `{plugin}/bin/install/is_installed` を実行し **stdout が `true`**（exit 0）であること。満たさない場合はプロセス Error
- プラグイン解決順: `{proj}/plugins/process/{type}` → 同梱 `assets/plugins/process/{type}`（プロジェクト優先）
- 同梱プラグインは実行前に run 単位の `.stfw/runs/{run_id}/plugins/process/{type}/` へ展開（毎回削除して再展開。shebang `#!` 始まりのファイルには 0755 を付与。§5.7）。`.stfw/plugins/process/{type}/` は `stfw plugin install` の展開先

### 4.3 組込み scripts タイプ（Go ネイティブ実行）

`scripts` タイプは同梱プラグイン解決時に外部スクリプトを呼ばず Go ネイティブで実行する（v0.2 scripts プラグインの移植）:

1. **計画列挙**: `scripts/` 直下のファイル名を昇順で列挙し `steps_enumerated` イベントで全件 Pending 登録（dry-run でも行う。0 件なら列挙イベントなし）
2. **setup フック** 実行（失敗時は teardown なしで Error）
3. **pre_execute 相当**: `scripts/` 直下の実行権限がないファイルへ `+0755` を付与
4. **execute**（dry-run 時スキップ）: ステップを昇順に逐次実行。作業ディレクトリは `scripts/`。exit 0 → `Success`、exit 3 → `Warn`（記録して続行、§4.6）、その他の非 0 → `Error`（実行不能もエラー扱い・exit_code 6 で記録）。**Error 発生後の後続ステップは実行せず `Blocked` として記録**（Blocked 伝播。Warn は後続を止めない）
5. **post_execute 相当**: 何もしない（v0.2 も exit 0 のみ）
6. **teardown フック** 実行（結果へ影響しない）

プロジェクトに `plugins/process/scripts/` を置いた場合はプロジェクト側が優先解決され、exec 契約（§4.2）で実行される（ネイティブ実行は同梱解決時のみ）。

### 4.4 階層フック

| 項目 | 仕様 |
|---|---|
| 配置 | `{proj}/plugins/{run\|scenario\|bizdate\|process}/_common/{setup\|teardown}/` 直下のファイル（昇順・symlink follow） |
| 実行タイミング | 各階層ノードの開始直後（setup）と終了直前（teardown）。process 階層は §4.2 / §4.3 の位置 |
| 作業ディレクトリ | フックスクリプトの配置ディレクトリ |
| setup 失敗 | 当該階層を Error とし子を実行しない |
| teardown | run / scenario / bizdate 階層では **エラー時も必ず実行**（v0.2 の `_error` ハンドラ相当）。`stfw_run_status` を注入。teardown 失敗は当該階層を Error にする（process 階層のみ結果に影響しない） |
| 未定義 | 正常（フックなしで続行） |

実行順の全体像（正常系ゴールデン）:

```
run setup → scenario setup → bizdate setup → process setup
  → (steps) → process teardown → bizdate teardown → scenario teardown → run teardown
```

### 4.5 公開環境変数の完全な一覧

env 契約ゴールデンテスト（`test/acceptance/testdata/script/run_実行する場合_公開envが契約どおりであること.txtar` の `env_golden.txt`）で固定されている全変数:

| 変数 | 値・意味 |
|---|---|
| `STFW_PROJ_DIR` | プロジェクトルートの絶対パス |
| `STFW_PROJ_DIR_CONFIG` | `{proj}/config` |
| `STFW_PROJ_DIR_DATA` | `{proj}/.stfw`（内部データディレクトリ） |
| `STFW_PROJ_DIR_PLUGIN` | `{proj}/plugins` |
| `STFW_VERSION` | stfw のバージョン文字列 |
| `run_id` | 実行 ID（`_{yyyymmddhhmmss}_{pid}`） |
| `run_mode` | `--run` / `--dry-run` |
| `stfw_scenario_dir` | シナリオディレクトリ絶対パス（scenario 階層以下で注入）。**run ワークスペース内の複製**（`.stfw/runs/{run_id}/workspace/{scenario_name}`）を指す（§5.7） |
| `stfw_scenario_name` | シナリオ名 |
| `stfw_bizdate_dir` | 業務日付ディレクトリ絶対パス（bizdate 階層以下で注入）。`stfw_scenario_dir` 配下（run ワークスペース内） |
| `stfw_bizdate_dirname` | 業務日付ディレクトリ名（`_{seq}_{bizdate}`） |
| `stfw_bizdate_seq` | 業務日付の連番 |
| `stfw_bizdate` | 業務日付（YYYYMMDD） |
| `stfw_bizdate_start_ts` | 業務日付ノードの node_start 時刻（RFC3339）。収集系プラグインが「この業務日付の実行開始以降のログ」を絞り込む基準に使う |
| `stfw_process_dir` | プロセスディレクトリ絶対パス（process 階層で注入）。`stfw_bizdate_dir` 配下（run ワークスペース内） |
| `stfw_process_dirname` | プロセスディレクトリ名（`_{seq}_{group}_{type}`） |
| `stfw_process_seq` | プロセスの連番 |
| `stfw_process_group` | プロセスのグループ名 |
| `stfw_process_type` | プロセスタイプ（プラグイン名） |
| `stfw_plugin_cache_dir` | プラグインが provisioning した資産の永続キャッシュ（`.stfw/cache/plugins/{type}/`）。`.stfw/plugins/` と異なり実行をまたいで保持される（§4.8） |
| `stfw_plugin_bundled_dir` | **stfw は注入しない**（OS 環境変数としてプラグインへ継承される）。stfw:full イメージが ENV で `/opt/stfw/bundled` を設定し、外部ツールを DL するプラグインのフォールバック先になる（§4.8「イメージ同梱版へのフォールバック」・§10.2） |
| `stfw_*`（設定フラット化） | stfw.yml + プラグイン設定チェーンのフラット化結果（§8）。例: `stfw_loglevel`, `stfw_timezone`, `stfw_project_version`, `stfw_process_scripts_some_key` |

teardown フックのみに追加注入される変数:

| 変数 | 値・意味 |
|---|---|
| `stfw_run_status` | 当該階層の確定ステータス（`Success` / `Warn` / `Error`）。run / scenario / bizdate / process の teardown で注入。Warn あり・Error なしの階層では `Warn`（SPEC-023-05） |
| `stfw_process_retcode` | process teardown のみ。`0`（Success）/ `3`（Warn）/ `6`（Error） |

各階層の env は親階層の env を複製して階層コンテキストを追記したものであり、上位階層のフック（例: run setup）には下位の `stfw_scenario_*` 等は存在しない。`STFW_HOME` は廃止（単一バイナリ化のため代替なし）。

### 4.6 終了コード体系（契約側）

| コード | 意味 | ランナーの扱い |
|---|---|---|
| 0 | SUCCESS | Success |
| 3 | WARN | **Warn として記録して続行**（後続のステップ・プロセス・階層を止めない。SPEC-023-01） |
| 6 | ERROR | Error（後続のステップ・兄弟ノードを実行せず停止。後続ステップは Blocked として記録） |

**実行意味論（v1.2.0 で追加・REQ-023）**

- ステップ / プロセスの exit 3 は `Warn` として実行ジャーナルに記録し、後続の実行は止めない。exit 6 等（非 0・非 3）は従来どおり停止 + Blocked 伝播。
- 上位階層（process / bizdate / scenario / run）の集約は **Error > Warn > Success** の優先度（SPEC-023-02）。子に Warn があれば親も Warn（子に Error があれば親は Error）。
- `stfw run` の終了コードは全 Success=0 / Warn あり（Error なし）=3 / Error あり=6（SPEC-023-03。CI で「差分あり」を終了コードで検知できる）。
- 階層フック（§4.4）は対象外: フックの成否判定は従来どおり「0 か否か」で、非 0 は失敗（当該階層 Error）。
- **互換性**: RC 契約（0/3/6）自体は不変。v1.1 以前は成否判定が「0 か否か」で 3 も Error 扱いだったため、3 を返していたプラグインは「止まらなくなる」挙動変化がある（リリースノートで明示）。

### 4.7 組込みプラグイン契約基盤（メタデータ・接続情報・エビデンス規約）

組込みプラグイン群（収集系・データストア系・compare・invoke。要求 REQ-012〜016）の共通基盤。

**プラグインメタデータ `plugin.yml`（ランタイム依存宣言）**

- 配置: `{plugin}/plugin.yml`（同梱・プロジェクトいずれも可）。任意ファイルで、無ければ依存宣言なし。
- スキーマ: `requires`（前提コマンドのリスト。例: `mysql`, `mysqldump`, `scp`, `k6`）、`provision_keys`（任意。プロビジョニング＝外部ツールの取得に使う設定キーのリスト。`stfw.process.{type}.` の下のキー名。例: collectLog は `logfilter_version` / `logfilter_arches`、compare / compareRegex は `compare_files_version`、invokeRest / invokeWeb は `k6_version`）。
- `provision_keys` のキーは**プロジェクト共通までの設定（プラグイン既定 → `config/plugins/process/{type}/config.yml`）だけで決める**（v1.9.0〜）。プロセスの `config/config.yml` に書いても使わず（キーそのものに加え、別の書き方で同じ env 名に展開される値、例: `logfilter: {version: ..}` も捨てる）、実行時の env（`is_installed` / `execute` 等）にもプロジェクト共通までの値を渡す。install（プロセス非依存）と実行で同じ版を見るようにし、雛形でコピーされた旧既定版がツールの版上げ後に実行を止めるのを防ぐため。プロセスの設定に書かれていれば `stfw validate` が警告する（§3.5）。`stfw new process` の雛形（プラグインに `template/` が無い場合の既定 `config.yml` の複製）も、これらのキーを除いて書き出す。
- 検証: `stfw validate` と `stfw run` の実行前ゲートが、シナリオで使用するプロセスタイプの `requires` を `exec.LookPath`（`gateway.CommandExists`）で存在チェックする。validate は警告、run は error（fail-fast）。

**接続情報のグループ名参照（config 直書き禁止）**

- プロセス設定（`stfw.process.{type}` 配下）に接続情報（末尾セグメントが `host` / `hosts` / `password` / `passwd` のキー）を直書きすることを禁止。validate・run 双方で error。
- ホストは inventory グループ名（`host_group` / `targets[].group` 等、末尾が `group` のキーは許可）で参照し、パスワードは secret の `{host}-{user}` を参照する。解決はプラグインスクリプトが既存の `stfw inventory` / `stfw secret` サブコマンドを介して行う。

**エビデンスディレクトリ規約（互換境界 3）**

収集系・比較系プラグインの入出力ディレクトリ構造。ディレクトリ規約（§3）・プラグイン実行契約（§4）に次ぐ第 3 の互換境界。

| 種別 | パス | git |
|---|---|---|
| 収集出力ルート | `{process}/evidence/` | gitignore |
| collectFile / collectLog | `evidence/{host}/{収集元の絶対パスを再現}` | gitignore |
| exportMysql / exportPostgres | `evidence/{database}/{table}.csv` | gitignore |
| exportRedis | `evidence/{host}/{keyパターン名}.csv` | gitignore |
| invokeWeb / invokeRest | `evidence/summary.json`（k6 end-of-test サマリ）+ `evidence/report.html`（k6 web dashboard の HTML レポート） | gitignore |
| compare / compareRegex 期待値 | `{process}/expect/{収集系 process 名}/…`（evidence 配下と同型） | **git 管理** |
| compare / compareRegex 実測値 | `{process}/actual/…`（収集系 process の evidence 配下の各ファイルへの file-level symlink） | gitignore |
| compare / compareRegex 結果 | `{process}/result/` | gitignore |
| compareRegex 比較対象設定 | `{process}/config/compare_target.csv`（§4.11.1） | **git 管理** |
| scpPut 配置元 | `{process}/target/{group}/…`（リモートへ配置するローカルツリー） | **git 管理** |
| sshExec / scpPut | エビデンス出力なし（sshExec の実行スクリプトは `{process}/scripts/` に git 管理で置く） | — |

`evidence/` / `actual/` / `result/` はプロジェクトテンプレートの `.gitignore` で除外する（`expect/` のみ git 管理）。パス構築・検証は `internal/domain/evidence`（絶対パス再現時のトラバーサルは常に `evidence/{host}/` 配下に収まる）が担う。

表中の `{process}` は **run ワークスペース内のプロセスディレクトリ**（`.stfw/runs/{run_id}/workspace/{scenario_name}/{bizdate_dir}/{process_dir}`）を指す（§5.7）。実行出力（`evidence/` / `actual/` / `result/`）は run ワークスペースにのみ生成され、`scenario/` 配下の正本には書き込まれない。この 3 つはプロセスディレクトリ直下の予約出力ディレクトリ名であり、ワークスペース複製時にも正本側のプロセスディレクトリ直下の同名ディレクトリ（旧バージョンの実行残骸）はコピーしない（§5.7）。テンプレートの `.gitignore` 除外は旧バージョンで生成された残骸の誤コミット防止のため維持する。

> 実装状況: 本節はプラグイン契約の**基盤**（P1）を記述する。収集系プラグイン本体（collectFile / collectLog）は §4.8（P2）、RDBMS 系（export / import / clear × MySQL / PostgreSQL）と secret 値の Masker 登録経路は §4.9（P3）、KVS 系（Redis）は §4.10（P4）、compare（Assert）は §4.11（P5。正規表現比較の compareRegex は §4.11.1）、invoke（Act: invokeWeb / invokeRest）は §4.12（P6）、リモートアクセス系（sshExec / scpPut。GitHub issue #3）は §4.13（P7）で実装済み。全組込みプラグインが実装完了。

> 根拠: `internal/usecase/runscenario/{runscenario,process,env}.go`, `internal/gateway/{scriptexec,lookpath}.go`, `internal/repository/{hooks,plugin,pluginmeta,evidence,config}.go`, `internal/domain/evidence/evidence.go`, `assets/plugins/process/scripts/`（同梱 scripts プラグイン）, `assets/template/.gitignore`, `test/acceptance/testdata/script/{run_実行する場合_公開envが契約どおりであること,run_全ステップ成功の場合_Successになること,run_途中でexit6になる場合_後続がBlockedになること,run_途中でexit3になる場合_Warnで続行すること,run_Warn後にexit6になる場合_Errorが優先されること,run_dryrunの場合_executeとpostexecuteをスキップすること,run_scripts以外の独自プラグインの場合_exec契約どおり実行すること,plugin_契約を検証する場合_requires不足と接続情報直書きを検出すること}.txtar`

### 4.8 組込み収集プラグイン（collectFile / collectLog）と接続情報・プロビジョニング

Collect フェーズの組込みプラグイン。エビデンスディレクトリ規約（§4.7）に従いテスト対象ホストからエビデンスを収集する。

**接続モデル（inventory + secret + ssh trust の統合）**

| 要素 | 解決元 | 備考 |
|---|---|---|
| ホスト | collect config `targets[].group` → `stfw inventory list {group}` | inventory グループ名参照（config 直書き禁止、§4.7） |
| ユーザー | collect config `targets[].user` | グループ内ホスト共通のログインユーザー |
| パスワード | `stfw secret show {host} {user}` | secret `{host}-{user}`（age 暗号化）。プラグインが環境変数 `SSHPASS` + `sshpass -e` で非対話認証（argv に載せない。#54） |
| arch | inventory の構造化ホストエントリ `arch` → `stfw inventory arch {host}` | collectLog が logfilter バイナリを arch 別に送り分けるために使う |
| ホストキー | `stfw ssh trust`（事前登録した `~/.ssh/known_hosts`） | ssh は `-o StrictHostKeyChecking=yes` |

inventory は後方互換で**文字列ホスト**と**構造化エントリ（`host` + `arch`）**の両形式を受理する（§8 の inventory 参照）。

**collectFile**（`assets/plugins/process/collectFile`、requires: `ssh` / `sshpass`）

- config: `targets[]`（`group` / `user` / `paths`。`paths` は posix-extended 正規表現リスト）。
- 処理: 各 host で `ssh find -regex` により対象ファイルを列挙 → 1 ファイルずつ `ssh cat` で `evidence/{host}/{収集元の絶対パスを再現}` へ収集。scp を使わないのは、scp がリモートのパスを既定の SFTP 方式ではグロブとして、旧方式ではリモートのシェルで解釈し、`[` や `'` を含む名前をそのまま取れないため（#55）。
- 収集の前に host ごとに `echo` の結果だけが返るかを末尾の改行まで照合し、ログインシェルが標準出力に余計な文字列を（前でも後でも）出す host は exit 6（`ssh cat` の出力をそのままファイルにするため、混ざると収集ファイルが黙って壊れる）。
- secret 欠落・収集失敗は exit 6（それ以外の host は継続。失敗したファイルの書きかけは消す）。

**collectLog**（`assets/plugins/process/collectLog`、requires: `ssh` / `scp` / `sshpass`）

- config: `targets[]`（collectFile と同じ）+ `logfilter_version` / `logfilter_arches`（provisioning 対象の `{os}_{arch}` をスペース区切り）。既定の `logfilter_version` は `v2.1.2`。
- **構造化ログ（v1.9.0〜）**: `targets[]` の各エントリに次のキーを書くと、そのエントリの `paths` を JSON Lines / logfmt として読み、ログ内の時刻フィールドで絞り込む（logfilter v2.1.0 の機能。書かなければ従来どおりテキスト形式）。

  | キー | 値 | logfilter に渡すオプション |
  |---|---|---|
  | `log_format` | `text`（既定）/ `json`（JSON Lines）/ `logfmt` | `-lf`（`text` のときは渡さない） |
  | `timestamp_key` | 時刻フィールドのキー（JSON Lines はドット区切りで入れ子をたどれる。例: `log.ts`。logfmt ではドットもキー名の一部）。省略時は logfilter の既定の候補（`time` / `timestamp` / `ts` / `@timestamp`）を順に探す | `-tk` |
  | `timestamp_format` | `auto`（既定）/ `unix` / `unixms` / `unixus` / `unixns` | `-tfmt` |

  - 値の検査はどのホストにも接続する前に、収集と同じ範囲のエントリ（先頭から、最初に `group` が無いエントリの手前まで）について行い、不正なら exit 6（fail-fast）。3 つのキーのどれかを YAML の配列で書いた（フラット化で `{key}_{数字}` に展開されるもので判定する。同じ接頭辞の別のキーは対象外。空の配列・マップ `[]` / `{}` は何も展開されないため、書かなかったのと同じ既定値になる。値をマップで書いた場合は検出できない）、`log_format` が上の 3 つ以外、`timestamp_format` が上の 5 つ以外、`log_format` が `text` なのに `timestamp_key` か `timestamp_format` を書いた（logfilter も構造化ログでのみ受け付ける）、のいずれか。明示的な空文字も不正として扱う（未定義の変数の展開に気づけるよう）。
  - 絞り込みの基準時刻は従来どおり `-tf`（`stfw_bizdate_start_ts` を変換したもの）。ログ側の時刻の読み方は logfilter v2.1.0 のとおり: `T` 区切りの ISO 8601 形式と Apache 形式はオフセットを読む、空白区切りの日時は収集先ホストのローカル時刻として読む（オフセット付きの表記は確実には読めない。`2024-01-02 09:00:00+00:00` はローカル時刻扱い、`-05:00` は変換エラーで収集失敗。オフセットを使うときは `T` 区切りにする）、Unix 時刻（数値・`unix*`）は絶対時刻。
  - logfilter v2.1.0 は `-tk` の値の両端が同じ引用符（`'` か `"`）だと一組取り除くため、キー名そのものがそうなっている場合は同じ引用符を一組足して渡す（キー名の引用符を残す）。
  - ログレベルでの絞り込み（logfilter の `-l` / `-lk`）は collectLog では使わない。
- **基準時刻以降のログが 0 件のとき（v1.9.0〜）**: logfilter は該当 0 件を exit 3（警告）で返し、空の出力ファイルを作る。collectLog は exit 3 を失敗にせず、空のファイルをエビデンスとして収集して続行する（そのファイルは成功扱い。テキスト・構造化ログとも）。「その日はログが出ない」を空の期待値で確かめられるようにするため。v1.8 までは exit 3 を収集失敗として exit 6 にしていた。exit 0 / 3 以外（オプション不正 = 6 など）は従来どおり収集失敗。
  - `logfilter_version` を v2.1.0 より前に上書きしたまま `log_format: json` / `logfmt` を書くと、logfilter がオプションを受け付けず、そのファイルの収集が失敗する（exit 6）。キャッシュ（`.stfw/cache/plugins/collectLog/logfilter/`）に v2.1.0 より前の logfilter が残っている場合も同じ（キャッシュは版を照合せず同梱版より優先されるため、版を上書きしていなくても起きる）。そのときは原因と対処（プロジェクト共通の `logfilter_version` が旧版ならまず v2.1.0 以降にするか外し、そのうえでキャッシュを消して `stfw plugin install collectLog`）を stderr に出す。
- provisioning（`bin/install/install`）: `logfilter`（scenario-test-framework/logfilter, GitHub Releases）を `logfilter_arches` 分ダウンロードし `stfw_plugin_cache_dir/logfilter/{os_arch}/logfilter` へ配置。`is_installed` はキャッシュ内の logfilter 存在で判定（キャッシュに無い arch は版一致のイメージ同梱版で補う。下記「イメージ同梱版へのフォールバック」）。
- 処理: host に `mktemp -d /tmp/stfw.XXXXXXXX` で専用ディレクトリを作る → arch 版 logfilter を `scp` でそこへ転送 → `ssh` で実行し「業務日付の実行開始日時以降」のログ行に絞り込み（出力も専用ディレクトリ）→ `scp` で `evidence/{host}/{絶対パス}` へ収集 → 専用ディレクトリごと削除（転送失敗時も削除する。削除できなければ残った場所を示して exit 6）。共有の `/tmp` に推測できる固定名で置かない（#55）。専用ディレクトリを作る前に collectFile と同じ方法でログインシェルが標準出力に何も足さないことを確かめ、足す host は exit 6（作ってから名前を読めなくなると消せないため）。mktemp の出力が `/tmp/stfw.` + 英数字等でなければ、その名前は信用せず exit 6。名前が返っても ssh か mktemp が失敗していれば、そのディレクトリを消してから exit 6。フィルタ基準時刻は `stfw_bizdate_start_ts`（RFC3339）を logfilter の `-tf 'YYYY-MM-DD HH:MM:SS.000'` へ純 bash で変換（実行ホストの TZ 基準。**収集先ホストとの時刻同期が前提**）。

**プラグイン provisioning 機構（P2 で追加）**

- `stfw init` は展開後に解決可能な全プラグインの `bin/install/install` を自動実行する（`--skip-plugin-init` で抑止）。個々の失敗は warn 継続で、`stfw plugin install {type}` により個別再実行できる。
- provisioning 資産は**永続キャッシュ** `stfw_plugin_cache_dir`（`.stfw/cache/plugins/{type}/`）に置く。同梱プラグインの展開先（run 時は `.stfw/runs/{run_id}/plugins/`、install 時は `.stfw/plugins/`。§5.7）はプロセス実行のたびにワイプされるため、ダウンロードしたバイナリはキャッシュ側に保持する。
- `install` / `is_installed` にはプラグイン設定（config.yml + プロジェクト上書き。プロセス非依存の `PluginConfigEnv`）も公開され、`logfilter_version` / `logfilter_arches` 等を参照できる。
- **イメージ同梱版へのフォールバック**: 外部ツールを DL する組込みプラグイン（collectLog = logfilter / compare・compareRegex = compare-files / invokeRest・invokeWeb = k6）は、環境変数 `stfw_plugin_bundled_dir`（stfw は注入しない。stfw:full イメージが ENV で `/opt/stfw/bundled` を設定。§10.2）が指す同梱ディレクトリ `{stfw_plugin_bundled_dir}/{tool}/{os_arch}/{bin}` を参照できる。
  - 解決順は **永続キャッシュ → 同梱版 → 未プロビジョニング**（キャッシュがあれば同梱より優先。既存の「初回 install 優先」を維持）。`is_installed` と `bin/run/execute` は同じ解決順を持つ。
  - 同梱版は `{stfw_plugin_bundled_dir}/{tool}/VERSION` が**設定版**（`logfilter_version` / `compare_files_version` / `k6_version`）と一致するときだけ使う。プロジェクト共通設定（`config/plugins/process/{type}/config.yml`）で同梱版と**異なる**版を指定した場合は同梱を使わず、従来どおり install（DL）を要求する（同梱版と同じ版の指定なら同梱を使う。判定は値の一致）。
  - **版の上書き単位はプロジェクト共通設定**。install / `is_installed`（provisioning 時）はプロセス非依存の `PluginConfigEnv` を見る。v1.9.0 からは run 時も、`plugin.yml` の `provision_keys` に宣言したキー（版・arches）はプロセスローカル `config/config.yml` の値を使わず、プロジェクト共通までの値で決める（§4.7。v1.8 までは run 時だけプロセスローカルの値が効き、雛形でコピーされた旧既定版がツールの版上げ後に同梱版と食い違って run を止めていた）。プロジェクト共通で同梱版と異なる版を指定し、キャッシュも無い場合、run 時の `is_installed` は版不一致で false（exit 6）となるため、版不一致時は `is_installed` が原因と対処（`bundled {tool} is {同梱版} but {key} is {設定版} (set {key} in config/plugins/process/{type}/config.yml and run ...)`）を **stderr** に出す（stdout は判定専用で利用者に見えない）。
  - collectLog は `logfilter_arches` の **arch ごと**に「キャッシュ → 同梱」で解決する（同梱に無い arch を要求した場合、その arch は install が必要）。
  - 同梱版で `is_installed=true` になるため、`stfw plugin install {type}` は「インストール済み」（exit 3）、`stfw init` は "already provisioned" となり DL しない。`stfw_plugin_bundled_dir` 未設定（ホスト実行・通常版イメージ）では挙動は変わらない。

> 根拠: `assets/plugins/process/{collectFile,collectLog}/`, `internal/repository/{inventory,plugin}.go`（inventory arch / `PluginCacheDir` / `PluginConfigEnv`）, `internal/usecase/plugin/plugin.go`（`InitAll` / `provisionEnv`）, `internal/usecase/inventory/inventory.go`（`Arch`）, `internal/presentation/cli/{init,inventory}.go`, `test/acceptance/testdata/script/{collectFile_ホスト上のファイルを収集する場合_エビデンス規約で出力すること,collectLog_ログを収集する場合_時刻フィルタで抽出すること,collectLog_同梱logfilterがある場合_installなしで収集できること,collectLog_構造化ログを指定する場合_logfilterへ形式と時刻キーを渡すこと,init_プラグイン自動provisioningの場合_skipで抑止できること}.txtar`

### 4.9 組込み RDBMS プラグイン（export / import / clear × MySQL / PostgreSQL）と secret マスキング

Arrange（clear / import）と Collect（export）の組込みプラグイン。DB クライアント（`mysql` / `psql`）で TCP 直結し、接続情報は §4.7 の禁止契約に従い inventory / secret から解決する（config 直書き禁止）。SSH は使わない。

**接続モデル**

| 要素 | 解決元 | 備考 |
|---|---|---|
| ホスト | config `host_group` → `stfw inventory list {host_group}` の**先頭ホスト** | RDBMS は単一 DB サーバ対象。複数解決時は先頭を使い stderr へ警告 |
| ポート | config `port`（MySQL 既定 3306 / PostgreSQL 既定 5432） | |
| 文字コード（MySQL のみ） | config `charset`（既定 `binary` = 変換なし） | 接続の文字コード（`--default-character-set`）と import の `LOAD DATA ... CHARACTER SET`。SQL に埋め込むため `^[A-Za-z0-9_]+$` 以外は exit 6 |
| データベース | config `database` | |
| ユーザー | config `user` | |
| パスワード | `stfw secret show {host} {user}` | `MYSQL_PWD` / `PGPASSWORD` 環境変数でクライアントへ渡す（コマンドライン非露出） |
| テーブル | config `tables[]` | 各テーブルを添字ループで処理 |

**プラグイン一覧**（`assets/plugins/process/{export,import,clear}{Mysql,Postgres}`、requires: MySQL=`mysql` / PostgreSQL=`psql`）

| タイプ | 処理 | 入出力 |
|---|---|---|
| exportMysql | `mysql --batch --default-character-set={charset}` で `SELECT * FROM t` → `stfw plugin mysql-tsv-to-csv` で RFC4180 CSV 変換 | `evidence/{database}/{table}.csv` |
| exportPostgres | `psql COPY (SELECT * FROM t) TO STDOUT WITH (FORMAT csv, HEADER, NULL '\N')` をシェルリダイレクトで受ける（ネイティブ RFC4180） | `evidence/{database}/{table}.csv` |
| importMysql | `LOAD DATA LOCAL INFILE ... INTO TABLE t CHARACTER SET {charset} FIELDS TERMINATED BY ',' OPTIONALLY ENCLOSED BY '"' IGNORE 1 LINES` | 入力 `{process}/data/{database}/{table}.csv` |
| importPostgres | `psql COPY t FROM STDIN WITH (FORMAT csv, HEADER, NULL '\N')` をシェルリダイレクトで与える | 入力 `{process}/data/{database}/{table}.csv` |
| clearMysql | `START TRANSACTION; DELETE FROM t; ...; COMMIT` を単一 `--execute` で発行（全削除が原子的） | — |
| clearPostgres | `DELETE FROM t; ...` を単一 `--command` で発行（psql の `-c` は複数文を単一トランザクションで処理・`ON_ERROR_STOP=1`） | — |

- CSV は 1 行目ヘッダー・NULL は `\N`（空文字と区別、mysqldump 慣行）。文字コードは UTF-8。MySQL 系 3 プラグインは接続の文字コードと import の `LOAD DATA ... CHARACTER SET` を config `charset` で指定する。既定の `binary` は変換なしで、CSV と DB の間でバイト列をそのまま受け渡す（v1.6.12 までは未指定で、クライアント既定の 1 バイト文字コードで話したため、export で utf8mb4 列の日本語が `?` に化け、import では latin1 のデータベースの utf8mb4 列に二重に符号化された値が入った。#52）。既定を `utf8mb4` にしないのは、latin1 列に UTF-8 のバイト列を入れている既存のデータベースで、import では日本語が `?` になり、export では二重に変換されて化けるため（実サーバーで確認）。`binary` では UTF-8 以外で格納されている値（その文字コードで正しく格納した latin1・Shift_JIS 列など）がその文字コードのまま export され CSV が UTF-8 にならないため、そうした列では `charset: utf8mb4` を指定してサーバーに変換させる。export / import は下記制約の範囲でラウンドトリップ可能。
- 入力 CSV（import）は `{process}/data/{database}/{table}.csv`（テスト作者が用意・git 管理）。ソース不在・DB クライアント非 0 は exit 6。
- **MySQL import の制約**: `LOAD DATA LOCAL INFILE` は既定で `ESCAPED BY '\\'` のため、`\N`→NULL は正しく解釈される一方、RFC4180 CSV（バックスラッシュを特別扱いしない）中の**リテラルのバックスラッシュを含む値**は MySQL のエスケープ解釈で変化し得る。厳密なラウンドトリップはバックスラッシュを含まないデータで保証される（PostgreSQL の `\copy` はこの制約を受けない）。RFC4180 と LOAD DATA の本質的な非整合。
- **clear の削除セマンティクス**: TRUNCATE ではなく DELETE を使い、**FK 制約は無効化しない**（`FOREIGN_KEY_CHECKS` 等に触れない。整合性検証は常に DBMS に委ねる）。`tables[]` は**FK の子 → 親の順に列挙**する（行単位で FK 検証されるため）。参照行が残る親を削除しようとした場合は DBMS の FK 違反エラーを stderr にそのまま露出して exit 6。全削除は 1 トランザクションで原子的（部分削除は残らない。MySQL は対象テーブルが InnoDB 等のトランザクション対応エンジンであることが前提）。`ON DELETE CASCADE` は DDL 宣言どおり波及する。シーケンス / AUTO_INCREMENT はリセットしない（必要ならカスタムプラグインで行う）。
- テーブルループは添字を**読み取り直後にインクリメント**し、`continue` でも無限ループしない（P2 の教訓）。
- SQL 組み立て時、テーブル名は識別子クオート（MySQL=バッククオート / PostgreSQL=ダブルクオート）内でクオート文字を二重化してエスケープする。ファイルパスについては、PostgreSQL は `COPY ... TO STDOUT / FROM STDIN` をシェルリダイレクトで扱いパスを SQL に載せない（psql メタコマンド `\copy` のバックスラッシュ解釈を回避）。MySQL import は LOAD DATA のパスを SQL 文字列リテラルとしてバックスラッシュ（MySQL のエスケープ文字）→シングルクオートの順に二重化する（`'`・`\` を含むシナリオ名・テーブル名でも壊れない）。
- プラグイン stdout/stderr は行バッファ方式の Masker を通すため、`gateway.RunScript` が各スクリプト完了時に Flush し、未改行の出力が後続ログより遅れて出力順が崩れないようにする。出力順序の保証は**各ストリーム内（stdout 内・stderr 内それぞれ）**まで。stdout と stderr の相対順序は、別ストリーム・別コピー goroutine のため（バッファの有無に関わらず）保証しない。

**MySQL CSV 変換ヘルパ（`stfw plugin mysql-tsv-to-csv`、隠しコマンド）**

- `mysql --batch` のタブ区切り出力（エスケープ `\n` `\t` `\0` `\\`、SQL NULL は文字列 `NULL`、行区切り LF）を stdin で受け、Go の `encoding/csv` で RFC4180 CSV へ変換して stdout へ出力する。
- NULL 判定: データ行のフィールドが完全一致 `NULL` なら `\N` を出力。ヘッダー行は NULL 判定せず un-escape のみ。
- 既知の制約（mysql クライアント出力の本質的な非可逆性。`client/mysql.cc` の `safe_put_field` で確認）: SQL NULL と文字列 `"NULL"` は `--batch` 出力上区別できず、両者を NULL（`\N`）として扱う。PostgreSQL は `\copy` がネイティブに区別するためこの制約はない。

**secret 値の Masker 登録経路（P1 で先送りした事項）**

- `stfw run` は実行前に `secret.RegisterAll` で config/passwd 配下の全シークレットを復号し Masker へ登録する（プラグインは別プロセスのため、`stfw secret show` で得たパスワードを実行側で事前登録する）。
- プラグインの stdout / stderr は Masker 経由（`Masker.Wrap`。ロガー stderr と同一のシークレットレジストリを共有）でルーティングし、登録済みシークレットを `[secret]` へ置換する。個別シークレットの復号失敗（未移行の v0.2 形式等）は実行を止めずスキップする。

> 根拠: `assets/plugins/process/{export,import,clear}{Mysql,Postgres}/`, `internal/repository/mysqlcsv.go`（`MySQLBatchTSVToCSV`）, `internal/presentation/logger/masker.go`（`secretRegistry` / `Wrap`）, `internal/usecase/secret/secret.go`（`RegisterAll`）, `internal/presentation/cli/{run,plugin}.go`, `test/acceptance/testdata/script/{mysql_exportimportclearの場合_CSVを往復できること,postgres_exportimportclearの場合_CSVを往復できること}.txtar`

### 4.10 組込み KVS プラグイン（Redis: export / import / clear）

KVS 系の Arrange / Collect プラグイン。`redis-cli` で TCP 直結し、接続情報は §4.7 の禁止契約に従い inventory / secret から解決する（config 直書き禁止）。RDBMS 系（§4.9）と同じ接続モデル（host_group→先頭ホスト、パスワードは secret `{host}-{user}`）。パスワードは `REDISCLI_AUTH` 環境変数で渡し、ACL ユーザーは `--user`、DB 番号は `-n`。

**プラグイン一覧**（`assets/plugins/process/{export,import,clear}Redis`、requires: `redis-cli`）

| タイプ | 処理 | 入出力 |
|---|---|---|
| exportRedis | `key_patterns[].match` ごとに `--scan` でキー列挙 → 各キーの type/ttl/値（`redis-cli -2 --json`）を `stfw plugin redis-encode-row` で正規化 + CSV 化 | `evidence/{host}/{name}.csv` |
| importRedis | `{process}/data/{host}/{name}.csv` を `stfw plugin redis-decode` で redis-cli コマンド列へ変換し redis-cli 標準入力へ投入（各キーは DEL 後に再作成、ttl>0 は EXPIRE） | 入力 `{process}/data/{host}/{name}.csv` |
| clearRedis | `key_patterns[].match` ごとに `--scan` で列挙したキーを DEL | — |

**CSV 形式（`key,type,ttl,value`）と正規化**

- 1 行目ヘッダー。`value` は type=string は生値、list/set/hash/zset は正規化 JSON（compare 安定性のため）。
  - list: 順序保持の JSON 配列。set: 要素ソート済み配列。hash: field 昇順の JSON オブジェクト。zset: member 昇順の `[[member,score],...]`。
- export/import はラウンドトリップ可能（import は type に応じて SET/RPUSH/SADD/HSET/ZADD を発行）。
- 値の取得は `redis-cli -2 --json`（RESP2 のフラット配列 + JSON エスケープ）。正規化・CSV 化・逆変換は Go の `encoding/json` / `encoding/csv`（隠しコマンド `stfw plugin redis-encode-row` / `redis-decode`。後者は redis-cli のダブルクオート `\xNN` 形式でバイナリ安全にコマンド生成）。
- **既知の制約**: 対象は UTF-8 テキスト値（バイナリ値は対象外）。`--scan` 出力は改行区切りのため、改行を含むキーは非対応。

**エビデンス完全性（exportRedis「成功時のみ再配置」）**

- 各キーパターンは一時ファイル（`{name}.csv.tmp.$$`）へ書き出し、全キーの type/ttl/値取得が成功した場合のみ `mv` で出力先へ再配置する。
- パターン処理の開始時に既存の出力先を削除し、per-key 失敗・SCAN 失敗・ヘッダ書き込み失敗・公開（`mv`）失敗・クラッシュのいずれでも、前回 run で成功した古いエビデンスが残らないようにする（失敗時に成果物を公開しない・再実行時に残留しない）。上記のいずれの失敗もリターンコード 6 に反映する。

> 根拠: `assets/plugins/process/{export,import,clear}Redis/`, `internal/repository/rediscsv.go`（`RedisEncodeRow` / `RedisDecode` / `redisQuote`）, `internal/presentation/cli/plugin.go`（`redis-encode-row` / `redis-decode`）, `test/acceptance/testdata/script/redis_exportimportclearの場合_データを往復できること.txtar`

### 4.11 組込み compare プラグイン（Assert・外部 OSS compare-files）

Assert フェーズの組込みプラグイン。期待値（`expect/`）と収集エビデンス（`actual/`）を外部 OSS [`scenario-test-framework/compare-files`](https://github.com/scenario-test-framework/compare-files)（Go 単一バイナリ `compare_files`）で突合する。比較不一致の扱いは設定キー `on_mismatch` による選択制（SPEC-014-02 改訂）: `error`（既定）は該当ステップの Error として既存のエラー時停止・Blocked 伝播に載せ（回帰テスト運用）、`warn` は Warn として記録して後続を継続する（差分確認運用。§4.6）。

**プロビジョニング（`assets/plugins/process/compare`）**

- compare-files はローカルで `expect`/`actual` を比較するため、`install` は**実行ホストの os_arch 版 1 種のみ**を取得する（収集系プラグインのような arch 送り分けはしない）。os_arch は `uname -s`/`uname -m` から解決する。
- リリース資産名は `compare-files_{version無しv}_{os}_{arch}.tar.gz`（GitHub Releases）。既定バージョンは `v2.3.1`、ダウンロード元は `stfw_compare_files_download_base` で差し替え可能。バイナリは永続キャッシュ `${stfw_plugin_cache_dir}/compare-files/{os_arch}/compare_files` に配置する。`is_installed` が同キャッシュの存在で実行前ゲートする。
- プロビジョニングモデルは collectLog（logfilter §4.8）と同一の「初回 install 優先」。キャッシュ済みなら再ダウンロードしない。**`compare_files_version` を変更したときは `${stfw_plugin_cache_dir}/compare-files/` を削除してから再 install する**（キャッシュパスに版を含めず、両プラグインで同じ運用にそろえている）。
- キャッシュが無い場合は、版一致のイメージ同梱版 `${stfw_plugin_bundled_dir}/compare-files/{os_arch}/compare_files` を使う（stfw:full。解決順・版一致条件は §4.8「イメージ同梱版へのフォールバック」）。

**ディレクトリ規約（エビデンスディレクトリ規約 §4.7）**

| ディレクトリ | 内容 | git |
|---|---|---|
| `expect/` | 直下に「同一 bizdate 内の収集系 process ディレクトリ名」を置き、その配下は当該 process の `evidence/` 配下と同型 | **git 管理** |
| `actual/` | `expect` と同じ構造。実体は各収集系 process の `evidence/` 配下の各ファイルへの **file-level symlink** | gitignore（自動生成） |
| `result/` | compare-files の比較結果（`CompareSummary.csv` 等）の出力先 | gitignore |

**処理**（`bin/run/execute`、作業ディレクトリ = プロセスディレクトリ）

1. `expect/` 直下の各エントリ名（収集系 process 名）について `${stfw_bizdate_dir}/{name}/evidence` を解決する。ディレクトリが無ければ Error（exit 6）。
2. `actual/` を作り直し、evidence 配下を **file-level symlink** でツリー再現する。
3. **プロジェクト共通レイアウトの注入**: `{proj}/config/plugins/process/compare/` が存在する場合、`COMPAREFILES_CLASSPATH` の末尾へ連結（既存値があれば `:` 区切り）してから起動する。
4. **起動設定のプロセスローカル優先**: プロセスディレクトリの `config/compare_files.{json,yaml,yml}`（この優先順で探索）が存在する場合、`-config` で明示指定して起動する（compare-files の既定解決は前勝ちのため、明示しないと手順 3 で注入したプロジェクト共通側が勝ってしまう）。`-config` 指定時も、欠落キーは compare-files の既定の探索（`COMPAREFILES_CLASSPATH` の各要素 → カレント → `./config`）で**最初に見つかった起動設定 1 件**の値で補完される（実行環境の既存の `COMPAREFILES_CLASSPATH` に起動設定が無ければプロジェクト共通のもの）。補完されるのは書いていない項目と、`null` を書いた真偽・一覧・文字列・画像スタイルの項目、空文字の文字列項目で（数値の項目は `null` を書くと 0 になり補完されない）、書いた `false`（`sorted` / `writeDiffOnly` / `deleteWorkDir`）と空配列 `[]`（`ignoreFileRegexList` / `ignoreItemList` / `ignoreAreaList`）はそのまま使う（共通側が `true` や一覧でも、プロセスローカルで無効化・解除できる。compare-files v2.3.0〜。v2.2.4 までは `false` と `[]` も欠落扱いで補完元の値を引き継いでいた）。同梱の `config/compare_files.json` を複製したプロセスローカルの起動設定は、書かれた `sorted` / `writeDiffOnly` の `false` が v2.3.0 からプロジェクト共通側の `true` より優先されるため、共通側の値を使いたい項目は複製から消す。`sorted` などの設定項目のキーを大文字・小文字だけ変えて併記した起動設定（`Sorted` と `sorted` など）は、v2.3.0 から読込エラーで Error（exit 6）になるため、どちらか一方にそろえる。真偽の項目に書いた空文字 `""` も `false` として効く（共通側の値を引き継ぐには、キーを書かないか `null` にする）。同じ項目をフラット形式（大文字・小文字違いの綴りを含む）と階層形式（`input` / `compare` / `output`）の両方で書いた場合、v2.3.0 からは綴りにかかわらず階層形式の値が使われる（v2.2.4 までは綴りが正規名と異なるフラットキーの値が勝つことがあった）。
5. `compare_files [-config {process-local}] -od result expect actual` を実行する。

**設定・レイアウトの解決順（シナリオ横断の共通化）**

- **比較レイアウト（`compare_layout/`）**: compare-files は「同梱デフォルト → `COMPAREFILES_CLASSPATH` の各ディレクトリ → カレント → `./config`」の**後勝ちマージ**で読む。シナリオを跨いで同じレイアウト（例: エクスポート CSV の連番列を `criteria: "Ignore"`・キー列を `compareKey` にする定義）は **`{proj}/config/plugins/process/compare/compare_layout/*.json`** に置き、プロセス固有の上書きは従来どおりプロセスディレクトリの `config/compare_layout/` に置く（同一 `fileRegexPattern` は後勝ちで上書き）。
- **起動設定（`compare_files.{json,yaml,yml}`）**: 優先順は**プロセスローカル `config/`（手順 4 の `-config` で最優先） → プロジェクト共通 `{proj}/config/plugins/process/compare/`（CLASSPATH 前勝ち） → バイナリ同梱デフォルト**。プロジェクト共通に置いた起動設定は「プロジェクト既定」として機能し、プロセスローカルがあればそちらが優先される。

**設定**（config.yml の `stfw.process.compare`。上書きチェーンは §8.1）

| キー | 説明 |
|---|---|
| `compare_files_version` | 取得する compare-files のリリースタグ（既定 `v2.3.1`） |
| `on_mismatch` | 比較不一致（compare-files exit 3）の扱い。`error`（既定）= exit 6 に変換してステップ失敗（従来挙動・回帰テスト運用）/ `warn` = exit 3 のまま返して Warn 記録・続行（差分確認運用）。`error` / `warn` 以外の値は設定不正として exit 6 |

**終了コードの対応付け**

- compare-files: `0=一致（OK/Ignore）` / `3=差分（NG/LeftOnly/RightOnly）` / `6=エラー`。
- 一致（exit 0）は on_mismatch の設定によらず Success。比較エラー（exit 6 等の非 0・非 3）は常に exit 6（Error）。
- 差分（exit 3）は `on_mismatch: error`（既定）のとき **exit 6 に変換**（Error。ランナーが後続ステップを Blocked にする）、`on_mismatch: warn` のとき **exit 3 のまま返す**（ランナーが Warn として記録し後続を継続する。§4.6）。

**file-level symlink の理由**

- compare-files のディレクトリ比較は `filepath.WalkDir` を使い**ディレクトリへの symlink を辿らない**（symlink はファイル扱いになり配下が列挙されない）。そのため `actual/` は evidence ツリーを実ディレクトリで再現し、各**ファイル**を evidence 実体への symlink とする（ファイル比較時の `os.Open` は symlink を辿るため比較は成立する）。
- **既知の制約**: evidence 配下のファイル名に改行を含むケースは非対応（`find` の行区切り前提）。

> 根拠: `assets/plugins/process/compare/`, `test/acceptance/testdata/script/{compare_expectとactualを突合する場合_合否を判定すること,compare_同梱バイナリがある場合_installなしで実行できること,compare_プロジェクト共通レイアウトがある場合_探索パスへ注入されること,compare_onmismatchがwarnの場合_差分をWarnとして続行すること}.txtar`, compare-files `internal/cli/runner.go`（`configSearchDirs`/`LoadLayoutManager`）・`internal/bulk/dir.go`（`relPathList`/`Counts.ProcessStatus`）・`internal/status/status.go`（`ExitCode`）

#### 4.11.1 組込み compareRegex プラグイン（Assert・正規表現で比較対象を決める）

compare の**ディレクトリ比較**は expect と actual の「相対パスの完全一致」でファイルを組み合わせるため、実行ごとに名前が変わるファイル（出力時刻・連番入りのファイル名）を比較できない。compareRegex は compare-files の**正規表現比較**（同じリリース物に含まれる `compare_regex`）で、**比較対象の組み合わせを正規表現で指定**する。比較方法をプロセスタイプ名で明示するため、compare の設定で動作を切り替えるのではなく別のプロセスタイプとする（シナリオのディレクトリ名 `_{seq}_{group}_compareRegex` だけで比較方法が読める）。

**プロビジョニング（`assets/plugins/process/compareRegex`）**

- compare と同じリリース資産 `compare-files_{version無しv}_{os}_{arch}.tar.gz` を取得し、`compare_regex` を永続キャッシュ `${stfw_plugin_cache_dir}/compare-files/{os_arch}/compare_regex` に配置する（同じディレクトリの一時名へコピーして実行権限を付けてから最終名へ移す。容量不足などで途中で失敗しても、壊れたバイナリが最終名に残って「インストール済み」と判定されないようにする）（`stfw_plugin_cache_dir` はプラグイン種別ごと = `.stfw/cache/plugins/compareRegex/`）。既定バージョン `v2.3.0`、ダウンロード元は `stfw_compare_files_download_base` で差し替え可能、「初回 install 優先」、`compare_files_version` 変更時はキャッシュの `compare-files/` を削除して再 install、はいずれも compare と同じ。
- キャッシュが無い場合は、版一致のイメージ同梱版 `${stfw_plugin_bundled_dir}/compare-files/{os_arch}/compare_regex` を使う（stfw:full は compare と同じ `compare-files/` へ `compare_files` と `compare_regex` を同梱し、`VERSION` を共有する。§4.8・§10.2）。
- compare と compareRegex は同梱版を共有するため、両者の既定 `compare_files_version` が食い違うとイメージのビルドを失敗させる（invokeRest / invokeWeb の k6 と同じ）。

**ディレクトリ規約（エビデンスディレクトリ規約 §4.7。compare と同じ）**

| パス | 内容 | git |
|---|---|---|
| `expect/` | compare と同じ（直下に同一 bizdate 内の収集系 process ディレクトリ名、その配下は evidence と同型） | **git 管理** |
| `actual/` | compare と同じ（evidence 配下の各ファイルへの file-level symlink） | gitignore（自動生成） |
| `result/` | compare-files の比較結果（`CompareSummary.csv` 等） | gitignore |
| `config/compare_target.csv` | **比較対象設定（必須）**。compare-files の比較対象設定ファイルの書式そのまま（CSV・UTF-8・`#` 始まりはコメント・1 行 = `左ディレクトリ,右ディレクトリ,ファイル名正規表現`） | **git 管理** |

- 左右のディレクトリは作業ディレクトリ（= プロセスディレクトリ）からの相対パスで、`expect/{収集系 process 名}/…` と `actual/{収集系 process 名}/…` を指す。
- compare-files の仕様により、探索は**指定ディレクトリの直下のみ**（再帰しない）、ファイル名順で**最初に一致した 1 件**を比較する（ディレクトリのエントリも名前で一致の対象になる）。正規表現は compare-files の正規表現エンジン（dlclark/regexp2）で評価し、`\d` や先読みを使える。
- 1 行の判定（compare-files `writeNgResult`）: 左右とも一致すれば内容を比較（OK / NG）。左右のディレクトリが両方あって片側だけ一致すれば LeftOnly / RightOnly（差分）、どちらにも一致しなければ比較エラー。**片側のディレクトリが無い**場合は、もう一方に一致ファイルがあるかに関係なく LeftOnly / RightOnly（差分）、両方無ければ比較エラー。`actual/` は evidence のファイルだけを再現するため、evidence 側で空のディレクトリは `actual/` に現れず「右ディレクトリが無い」= 差分になる。
- resume（§5.8）は前 run の evidence を引き継ぐ。時刻入りのファイルを出す収集ステップが前回のファイルを消さないと、ファイルが溜まって名前順で最初の（古い）ファイルが比較される。**収集ステップは自分が出す時刻入りファイルを入れ替える**（daily-balance の `_45_collect_scripts` が実例）。
- **CSV に書かなかったファイルは比較しない**（ディレクトリ比較の「片側だけにあるファイル = 差分」は働かない）。

**処理**（`bin/run/execute`、作業ディレクトリ = プロセスディレクトリ）

1. `compare_regex` を解決する（キャッシュ → 版一致の同梱版。無ければ exit 6）。`on_mismatch` を検証する（`error` / `warn` 以外は exit 6。未定義のときだけ既定の `error` にし、明示的な空文字は exit 6）。
2. `actual/` と `result/` を削除して作り直す（以降のどの失敗でも古い比較結果を残さない）。削除・作成に失敗したら exit 6（古い `actual/` を今回の実測値として比べないため）。
3. `config/compare_target.csv` が無ければ exit 6。**BOM 付き UTF-8 は exit 6**（compare-files は BOM を取り除かず、1 行目の左ディレクトリが存在しない名前になって比較が 1 件抜けたまま差分扱いになるため）。**データ行が 1 行も無ければ exit 6**（compare-files は対象 0 件を一致として exit 0 を返すため、検証の素通りを防ぐ）。**CSV は「1 行 = 1 レコード」になる書き方だけを受け付け**、外れるものは比較の前に exit 6 にする。各行は compare-files の CSV リーダー（`internal/csvio/reader.go`）と同じ規則でフィールドに分ける: `"` は**フィールドの先頭でだけ**クォートを開き、クォート内の `""` は `"` 1 文字、クォート内の `"` で閉じる（フィールド途中の `"` はただの文字）。リーダーはクォート内の改行を値に含め、CR 単独もレコードの終わりとするため、**行末でクォートが閉じていない行**（コメント行でも後続のデータ行を飲み込む）と**行の途中の CR** は拒否する。行の終わりは LF か CRLF。読み飛ばす行は compare-files と同じく、空のフィールド 1 つだけの行（空行・`""` だけの行）と、先頭のフィールドが `#` で始まる行。**データ行は 3 列**（compare-files も 3 列以外をエラーにする。正規表現にカンマを含めるときは `"…"` でクォートする）。**データ行は、左ディレクトリが `expect/{収集系 process 名}/…`、右ディレクトリが `actual/{収集系 process 名}/…` を指し、`.` と `..` の要素を含まないこと**。外れる行があれば exit 6（右にも `expect/` を書くと期待値どうしを比べて合格し、process 名を省くと意図した期待値を読まないため。空白だけの行もここで exit 6）。
4. compare と同じ手順で `expect/` から `actual/` を組み立てる（expect 不在・収集系 process ディレクトリ無し・evidence 不在は exit 6）。
5. プロジェクト共通の比較ルール **`{proj}/config/plugins/process/compareRegex/`** が存在する場合、`COMPAREFILES_CLASSPATH` の末尾へ連結（既存値があれば `:` 区切り）してから起動する（compare が自分のディレクトリを注入するのと同じ。どのプラグインも `config/plugins/process/{type}/` を自分の共通ディレクトリとして読む）。ここには stfw の設定（`config.yml`）と並べて、比較レイアウト `compare_layout/*.json` と起動設定 `compare_files.{json,yaml,yml}` を置ける。compare のディレクトリ `{proj}/config/plugins/process/compare/` は読まない（compare と同じ比較ルールを使うときは複製する）。v1.8.0 は compare のディレクトリを読み、自分のディレクトリは `config.yml` 専用だった（挙動変化）。
6. 起動設定はプロセスローカル `config/compare_files.{json,yaml,yml}` があれば `-config` で明示指定する（compare と同じ）。`-config` で渡した起動設定の欠落キーは、compare-files の既定の探索（`COMPAREFILES_CLASSPATH` → カレント → `./config`）で最初に見つかった起動設定から補われる（実行環境の既存の `COMPAREFILES_CLASSPATH` に起動設定が無ければ、プロジェクト共通 `config/plugins/process/compareRegex/` の起動設定）。`./config` より前の探索先（既存の `COMPAREFILES_CLASSPATH`・プロジェクト共通・カレント）のどこにも起動設定が無いと、プロセスローカルのファイル自身が既定として選ばれて欠落キーが補われないため、`{}` だけでは必須キー（`outputCharset` など）不足で exit 6 になる（compare-files の実物で確認）。**プロセスローカルの起動設定は compare-files 同梱の `config/compare_files.json` を複製して編集する**のが確実。同梱の複製には `sorted` / `writeDiffOnly` の `false` が書かれており、v2.3.0 からはこれがプロジェクト共通側の `true` より優先される（v2.2.4 までは共通側の `true` が勝っていた。空でない一覧は以前から複製側が優先）。共通側の値を使いたい項目は複製から消す。補完されるのは書いていない項目と、`null` を書いた真偽・一覧・文字列・画像スタイルの項目、空文字の文字列項目で（数値の項目は `null` を書くと 0 になり補完されない）、書いた `false`（`sorted` / `writeDiffOnly` / `deleteWorkDir`）と空配列 `[]`（`ignoreFileRegexList` / `ignoreItemList` / `ignoreAreaList`）はそのまま使う（共通側が `true` や一覧でも、プロセスローカルで無効化・解除できる。compare-files v2.3.0〜。v2.2.4 までは `false` と `[]` も欠落扱いで補完元の値を引き継いでいた）。プロセスローカルの比較レイアウト `config/compare_layout/` も compare と同じく後勝ちで効く。
7. `compare_regex [-config {process-local}] -od result config/compare_target.csv` を実行する（`-od` は起動設定の `outputDir` より優先され、結果は必ずプロセスの `result/` に出る）。
8. 終了コードが 0（一致）か 3（差分）でも `result/` が空なら exit 6（比較が行われていない。compare-files は環境変数 `COMPAREFILES_OPT` の引数を先頭に足すため、`-v` / `-h` が入っていると版表示だけで exit 0 になる）。

**設定**（config.yml の `stfw.process.compareRegex`。上書きチェーンは §8.1）

| キー | 説明 |
|---|---|
| `compare_files_version` | 取得する compare-files のリリースタグ（既定 `v2.3.1`。compare の既定と一致させる）。**上書きはプロジェクト共通 `config/plugins/process/compareRegex/config.yml` で行う**（install はプロセス非依存の設定を見る。§4.8） |
| `on_mismatch` | compare と同じ（`error`（既定）= 差分を exit 6 / `warn` = 差分を exit 3 のまま返す / それ以外は exit 6） |

**終了コードの対応付け**: compare-files の `compare_regex` も `0=一致（OK/Ignore）` / `3=差分（NG/LeftOnly/RightOnly）` / `6=エラー` を返し、対応付けは compare と同じ（差分は `on_mismatch` に従う。比較エラーは常に exit 6）。

> 根拠: `assets/plugins/process/compareRegex/`, `test/acceptance/testdata/script/{compareRegex_対象指定CSVで突合する場合_正規表現で対応付けて合否を判定すること,compareRegex_同梱バイナリがある場合_installなしで実行できること}.txtar`, compare-files `cmd/compare_regex/main.go`・`internal/bulk/regex.go`（`LoadRegexTargetList`/`matchedTargetFile`/`writeNgResult`）・`internal/bulk/dir.go`（`Counts.Result`: 対象 0 件は Ignore = 成功）

### 4.12 組込み invoke プラグイン（Act・外部 OSS grafana k6）

Act フェーズの組込みプラグイン。テスト対象への取引入力と検証を [grafana k6](https://github.com/grafana/k6)（Go 単一バイナリ `k6`）で実行する。**invokeRest**（API への取引入力・レスポンス検証）と **invokeWeb**（k6 ブラウザモードでの画面操作・検証）の 2 種（SPEC-015-01/02）。

**プロビジョニング（`assets/plugins/process/{invokeRest,invokeWeb}`）**

- k6 はローカルでテストを実行するため、`install` は**実行ホストの os_arch 版 1 種のみ**を取得する。os_arch は `uname -s`/`uname -m` から解決する。
- リリース資産名は `k6-{version}-{os}-{arch}.{tar.gz|zip}`（GitHub Releases）。**os 命名は k6 独自で `linux`/`macos`、arch は `amd64`/`arm64`。linux は `tar.gz`・macos は `zip`** のため展開ツールを OS で分岐する（tar / unzip）。既定バージョンは `v2.4.0`、ダウンロード元は `stfw_k6_download_base` で差し替え可能。バイナリは永続キャッシュ `${stfw_plugin_cache_dir}/k6/{os_arch}/k6` に配置する（collectLog と同一の「初回 install 優先」。版変更時はキャッシュ削除）。`is_installed` が同キャッシュの存在で実行前ゲートする。キャッシュが無い場合は、版一致のイメージ同梱版 `${stfw_plugin_bundled_dir}/k6/{os_arch}/k6` を使う（stfw:full。invokeRest / invokeWeb で共有。§4.8「イメージ同梱版へのフォールバック」）。
- invokeWeb のブラウザモードは実行時に Chrome / Chromium を必要とする（stfw:full イメージに Google 公式の Chrome for Testing の画面なし版を同梱。§10.2。§4.12 の install は k6 バイナリのみを配置し、ブラウザの導入はイメージ／実行環境の責務）。

**設定**（config.yml の `stfw.process.{invokeRest|invokeWeb}`）

| キー | 説明 |
|---|---|
| `script` | k6 テストスクリプトのパス（プロセスディレクトリ基準。既定 `script.js`） |
| `host_group` | （任意）inventory グループ名。先頭ホストを `-e stfw_target_host` で `__ENV` へ注入 |
| `user` | （任意）secret `{host}-{user}` のパスワードを解決 |
| `env` | （任意）k6 へ渡す `"KEY=VALUE"` のリスト（`-e` で注入） |

**処理**（`bin/run/execute`、作業ディレクトリ = プロセスディレクトリ）

1. キャッシュした k6 バイナリを解決する（未配備なら exit 6）。`script` が無ければ exit 6。
2. `host_group` があれば `stfw inventory list` で先頭ホストを解決し `-e stfw_target_host=<host>` を付与（複数解決時は先頭 + 警告）。`user` があれば secret のパスワードを解決する。
3. **パスワードは argv に載せず環境変数 `stfw_target_password` として export する**（k6 は `--include-system-env-vars` 既定 true で `__ENV` へ取り込む）。Masker が secret を出力からマスクする。
4. `k6 run --summary-export evidence/summary.json [-e ...] <script>` を実行する。invokeWeb は `K6_BROWSER_HEADLESS=true` を既定で export する。
5. end-of-test サマリを `${stfw_process_dir}/evidence/summary.json` へ出力する。HTML レポート `${stfw_process_dir}/evidence/report.html` は **(1)** k6 web dashboard（`--out web-dashboard=export=…`。負荷テスト等で十分なデータがある場合に k6 が生成）を優先し、**(2)** 生成されなかった場合（単発 Act 等でデータ不足）はサマリから自己完結 HTML をプラグインがフォールバック生成する（k6 が出したレポートは上書きしない）。実行前に前回の report.html を削除し、k6 失敗時もサマリからフォールバックするため report.html は常に残る。

**終了コードの対応付け**

- k6: `0=成功` / `99=閾値失敗（検証 NG）` / `100+=各種エラー` / `105=外部中断`（`errext/exitcodes/codes.go`）。
- 本プラグインは「Act の失敗はステップ失敗」に従い、**非 0 を一律 exit 6**（Error）に正規化する。exit 6 のためランナーでは常に Error となり、後続ステップは Blocked になる（exit 3 = Warn を返す経路はない。§4.6）。

> 根拠: `assets/plugins/process/{invokeRest,invokeWeb}/`, `test/acceptance/testdata/script/{invoke_k6でRestとWebを実行する場合_Actが成功すること,invoke_同梱k6がある場合_installなしで実行できること}.txtar`, k6 `errext/exitcodes/codes.go`（終了コード）・`internal/cmd/runtime_options.go`（`-e/--env`・`--summary-export`・`--include-system-env-vars`）

### 4.13 組込みリモートアクセスプラグイン（sshExec / scpPut）

リモート操作の組込みプラグイン（GitHub issue #3・要求 REQ-018）。収集系（collectFile / collectLog）が担うエビデンス収集の逆方向として、**sshExec**（Act: リモートスクリプト一括実行）と **scpPut**（Arrange: ローカルファイルの配置）を提供する（SPEC-018-01/02）。リモートからの取得は収集系が担うためスコープ外。

**接続基盤（収集系と共通・§4.8）**

- 接続先ホストは inventory グループで指定、ログインユーザは config で指定（ホスト + ユーザのグルーピング）。
- パスワードは secret `{host}-{user}` から `stfw secret show` で解決し、config.yml への直書きは禁止（`host`/`hosts`/`password` キーは不可、`host_group`/`group` は可）。
- SSH ホストキーは `stfw ssh trust`（known_hosts）を利用。`ssh_opts=(-o StrictHostKeyChecking=yes -o ConnectTimeout=10)`。
- **パスワードは argv 露出を避けるため `SSHPASS` 環境変数 + `sshpass -e` で渡す**（P6 invoke で確立した方針。収集系 collectFile / collectLog も #54 で同じ方式に移行済み）。Masker が secret を出力からマスクする。
- 追加バイナリのプロビジョニングは無い（`ssh`/`scp`/`sshpass` はシステムコマンド）。`plugin.yml` の `requires` で実行前 PATH ゲート、`is_installed` は前提コマンド存在のみ確認。

**sshExec**（`assets/plugins/process/sshExec`、requires: `ssh` / `sshpass`）

- 設定: `host_group`（必須）、`user`（必須）。
- 処理: 自プロセスの `scripts/` 配下の各ファイルを**ファイル名昇順**に、解決した各ホストへ `ssh ... 'bash -s' < script`（stdin パイプ送信）で一括実行する。
- **fail-fast**: スクリプトが 1 つでも失敗したら即時 exit 6 で終了し、以降のスクリプト・ホストは実行しない（SPEC-018-01）。

**scpPut**（`assets/plugins/process/scpPut`、requires: `ssh` / `scp` / `sshpass`）

- 設定: `targets[]`（`group` / `user` / `dest`）。`dest` はリモートシェルへ渡すため**安全文字 `^[A-Za-z0-9._/-]+$` のみ許可**（シェルメタ文字はコマンド破綻・注入防止のため exit 6 で拒否）。
- 処理: ローカル `${stfw_process_dir}/target/{group}/` 配下（隠しファイル・空ディレクトリ含む）を各ホストへ配置する。
  1. `dest` の**隣接一時ディレクトリ**（`${dest}.stfw_scpput_$$_{idx}`、dest と同一 FS）へ `scp -r target/{group}/. tmp/` で put。
  2. tmp を dest へ**ディレクトリ丸ごと rename（atomic swap）**で入れ替える。既存 dest は old へ退避 → tmp を dest へ rename → old 削除。
  3. 最終 rename 失敗時は old を dest へ戻して**配置前の完全状態へロールバック**。ロールバックの mv も失敗する二重障害時は旧配置を old に保全し退避先を stderr へ通知する（旧データは失われない）。
- 原子性: dest は「配置前」か「配置後」の完全な状態でのみ観測され、転送途中の不完全ファイルや混在状態は現れない（SPEC-018-02 の「一時ディレクトリへ put 後 mv して原子的に配置」）。
- **全置換セマンティクス**: 空ディレクトリを含む source のツリー全体をそのまま反映するため、dest は source 内容で全置換される（source に無い既存 dest 内容は残らない）。dest には専用の配置先ディレクトリを指定する。

**終了コードの対応付け**

- sshExec / scpPut ともエラーは一律 exit 6（Error）に正規化する。exit 6 のためランナーでは常に Error となり、後続ステップは Blocked になる（exit 3 = Warn を返す経路はない。§4.6）。

> 根拠: `assets/plugins/process/{sshExec,scpPut}/`, `test/acceptance/testdata/script/{sshExec_各ホストへ送信する場合_ファイル名昇順で実行すること,scpPut_各ホストへ配置する場合_tmp経由でdestへmvすること}.txtar`, `internal/repository/plugin.go`（shebang 付きスクリプトの 0755 展開）

### 4.14 組込み parallel プロセス（子プロセス並走・Go ネイティブ実行）

`parallel` タイプは、プロセスディレクトリ配下に定義した**子プロセス**を並走させる組込みネイティブタイプ
（scripts §4.3 と同じく、同梱プラグイン解決時は外部スクリプトを呼ばず Go ネイティブで実行する）。

**ディレクトリ規約**

```
_{seq}_{group}_parallel/
├── config/config.yml            # parallel 自体の設定（max_parallel）。必須（他プロセスと同じ）
├── _{seq}_{group}_{type}/       # 子プロセス（親プロセスと完全に同形式）
│   ├── config/config.yml        # 子の設定（必須）
│   ├── data/ …                  # 子のプラグインが要求する入力（通常プロセスと同じ）
│   └── evidence/ …              # 子のプラグインの出力（stfw_process_dir が子を指すため自然に分離）
└── _{seq}_{group}_{type}/
```

| 規則 | 内容 |
|---|---|
| 子の走査 | 走査規則（§3.4）と同一: `_` 始まりのディレクトリのみ・名前昇順。seq は**実行キューへの投入順と表示順**にのみ使う（完了順は不定） |
| 子の命名 | `_{seq}_{group}_{type}`（§3.3 のプロセスと同じパース・値オブジェクト検証） |
| 入れ子禁止 | 子のタイプに `parallel` は指定できない（validate エラー） |
| 子 0 件 | validate エラー（子を持たない parallel は定義不正） |
| validate | 子にも通常プロセスと同じ検証を適用する: ディレクトリ名形式 / プラグイン解決可否 / `config/config.yml` 存在 / 接続情報直書き禁止（§4.7）/ `plugin.yml` requires（§4.7） |

**実行セマンティクス**

1. **計画列挙**: 子ディレクトリ名を昇順で列挙し `steps_enumerated` イベントで全件 Pending 登録する
   （**子プロセス 1 件 = ジャーナル上の 1 ステップ**。dry-run でも行う）
2. **setup フック**（process 階層）を親 parallel プロセスで 1 回実行する（失敗時は teardown なしで Error）。
   **子では process 階層フックを実行しない**
3. **子の並走実行**: 各子を goroutine で実行する。実行キューへの投入は seq 昇順で、`max_parallel`
   超過分は空きが出た順に seq 昇順で開始される。**同時に起動される子同士の実開始タイミングの
   前後は保証しない**（並走のため本質的に不定）。
   各子の実行は通常プロセスと同じ内容（プラグイン解決 → config チェーン注入 → exec 契約 §4.2 の
   pre_execute → execute → post_execute。dry-run 時は pre_execute のみ）。
   組込み scripts タイプの子は Go ネイティブで実行するが、ステップイベントは記録しない
   （粒度は「子 1 件 = 1 ステップ」。子内スクリプトの逐次・Blocked 規則は §4.3 と同じ挙動でログにのみ現れる）
4. **子の記録**: 子の完了ごとに `step_end`（ステップ名 = 子ディレクトリ名、status = Success/Warn/Error、
   exit_code = 0/3/6、start_ts / end_ts = 実実行時間）を記録する。
   **子同士に Blocked は無い**（並走に順序依存が無いため、先行子が Error でも全子を必ず最後まで実行する）
5. **集約**: 親 parallel プロセスのステータス = 全子の悪い方（Error > Warn > Success。§4.6 と同じ優先度）。
   親が Error の場合は既存規則どおり後続の兄弟プロセスを実行せず停止する
6. **teardown フック**（process 階層）を親で 1 回実行する（`stfw_run_status` / `stfw_process_retcode` は親の集約結果）

**max_parallel（同時実行数の上限）**

- 実効値は env `stfw_process_parallel_max_parallel`（設定チェーンで解決。後勝ち）:
  同梱デフォルト stfw.yml（`stfw.process.parallel.max_parallel: 0`）→ プロジェクト stfw.yml →
  プロジェクト `config/plugins/process/parallel/config.yml` → プロセス `config/config.yml`
- `0` = 上限なし（全子を同時起動）。正整数 = 同時実行数の上限（超過分は seq 順に待機）。
  負数・非整数は設定不正として親プロセスを Error にする（子の計画列挙より前に検出する）
- プロジェクト全体の既定は stfw.yml、特定の parallel プロセスのみ制限したい場合はプロセスの
  `config/config.yml` で上書きする

**env / エビデンス**

- 子の env は親 parallel プロセスの env（親の config チェーン注入済み）を複製し、
  `stfw_process_dir` / `stfw_process_dirname` / `stfw_process_seq` / `stfw_process_group` /
  `stfw_process_type` / `stfw_plugin_cache_dir` を**子の値で上書き**したもの
- `stfw_process_dir` が子ディレクトリを指すため、エビデンス規約（§4.7 `{process}/evidence/` 等)は
  無変更で子ごとに分離される
- 子のプラグイン設定は通常の上書きチェーン（§8.1: プラグイン config.yml → プロジェクト
  `config/plugins/process/{子type}/config.yml` → 子の `config/config.yml`）で解決する。
  親 parallel の `config/config.yml` は parallel 自体の設定（max_parallel）のためのもの

**制約・注意**

- 子の stdout / stderr は並走のため**行単位で交錯し得る**（各ストリームの行内は壊れない）。
  行内保証のため、改行で終わらない子の最終出力には**改行を補って**転送する
- ジャーナルの `step_end` は子の完了時に記録される。**記録順はイベント直列化（排他）の獲得順**であり、
  厳密な完了時刻順は保証しない（実時刻は各イベントの `start_ts` / `end_ts` が保持する）。
  ステップはステップ名でキーされるため status / report の表示順は列挙順（seq 昇順）で安定する
  （§5 のスキーマ・状態遷移は一切変更しない）
- 部分実行 `--from` / `--only`（§3.4）で指定できるのは親 parallel プロセスまで（子は指定不可）
- `stfw new process` は子プロセスの scaffold に対応しない（子は手動作成または `scenario scaffold` §12 で生成する）
- プロジェクトに `plugins/process/parallel/` を置いた場合はプロジェクト側が優先解決され、
  exec 契約（§4.2）で実行される（ネイティブ実行は同梱解決時のみ。scripts §4.3 と同じ規則）。
  その場合も本節の子ディレクトリ規約の validate は適用される（タイプ名 `parallel` は子構造を前提とする）

> 根拠: `internal/usecase/runscenario/parallel.go`（`runParallelProcess` / `execChildren` / `execChildProcess`）, `internal/domain/scenario/tree.go`（子ノード構築・validate）, `internal/domain/run/status.go`（`WorstStatus`）, `assets/plugins/process/parallel/`, `test/acceptance/testdata/script/{run_parallelの場合_子プロセスを並走させること,run_parallelでWarnとErrorが混在する場合_悪い方を採用すること,run_maxparallelを指定する場合_同時実行数を制限すること,run_parallelのscripts子の場合_フックは親のみでステップイベントを記録しないこと,validate_parallelの子が不正な場合_エラーになること,roundtrip_parallelを含むspecを往復する場合_同一に戻ること}.txtar`

---

## 5. 実行ジャーナルと実行ワークスペース

### 5.1 配置とファイル形式

| 項目 | 仕様 |
|---|---|
| パス | `.stfw/runs/{run_id}/journal.jsonl` |
| 形式 | 追記専用 JSONL（1 イベント = 1 行）。イベントごとに `fsync`（実行中でもリプレイ可能） |
| 作成 | run ディレクトリを `os.Mkdir`、ファイルを `O_CREATE\|O_EXCL`（0644）で新規作成。既存 run_id と衝突した場合は採番時刻を +1 秒ずつずらして最大 10 回まで再採番 |
| 不変性 | イベントの訂正・削除は行わない。再実行は常に新しい run_id の別実行 |

### 5.2 run_id / NodeID の導出規則

| ID | 規則 |
|---|---|
| run_id | `_{yyyymmddhhmmss}_{pid}`（採番時刻 + プロセス ID）。パターン `^_\d{14}_\d+$`。v0.2 の `run_spec.uniq_id` と互換 |
| 採番時刻 | 現在時刻（秒単位）。ただし既存の最新 run の採番時刻が現在時刻以上で、その差が 24 時間以内なら「最新 run の採番時刻 + 1 秒」にする（同一秒に続けて実行しても採番時刻で新旧が決まるようにするため。pid は時刻順にならず、コンテナ内では毎回同じ pid になりうる）。このため 1 秒に複数回実行すると採番時刻は実時刻より先行しうる。最新 run が 24 時間を超えて未来（時計の異常）の場合は現在時刻を使う（以後の run_id が未来時刻に引きずられ続けることを防ぐ）。この場合だけは新しい run がその未来の run より古い扱いになる。同一プロジェクトで同時に採番した並走 run は同じ採番時刻になりうる |
| NodeID | run_id にツリーのパスセグメントを `+` で連結: `{run_id}+run[+{scenario}[+{bizdate_dirname}[+{process_dirname}]]]`。深さは run=1 / scenario=2 / bizdate=3 / process=4 セグメント（run_id を除く）。セグメントに `+` `^` `/` `\` と空文字は使用不可 |
| parent_id | NodeID の最後の `+` 以降を除いた文字列。run 階層の親は run_id 自身 |

v0.2 の webhook_id 導出規則と同一（余分な `}` を付与していた v0.2 のバグは修正済み。digdag 廃止により `^sub` セグメントは含まれない）。

### 5.3 イベントスキーマ

イベント共通フィールド:

| フィールド | 型 | 意味 |
|---|---|---|
| `event` | string | イベント種別（下表の 4 種） |
| `ts` | string | イベント時刻。ISO 8601 / 実行ホストのローカルタイムゾーン（`2006-01-02T15:04:05Z07:00`） |
| `node_id` | string | 対象ノードの NodeID |

種別ごとのフィールド（`omitempty` のため無関係のフィールドは行に現れない）:

| event | 追加フィールド | 内容 |
|---|---|---|
| `node_start` | `parent_id`, `node_type`（`run\|scenario\|bizdate\|process`）, `attrs` | 階層の実行開始（Started）。attrs は階層別: run = `run_id` / `run_mode`（`--run` / `--dry-run`）/ `params`（指定シナリオ名の空白連結）/ 部分実行時のみ `from` / `only`（§3.4）/ resume 時のみ `resume_from`（引き継ぎ元 run_id。§5.8）、scenario = `name`、bizdate = `dirname` / `seq` / `bizdate`、process = `dirname` / `seq` / `group` / `process_type` |
| `steps_enumerated` | `steps`（string 配列・実行順） | プロセスのステップ全件を Pending 登録（scripts のスクリプト名 §4.3 / parallel の子ディレクトリ名 §4.14）。Started な process ノードに 1 度だけ記録できる。空リスト・重複ステップ名は不正 |
| `step_end`（Success / Warn / Error） | `step`, `status`, `exit_code`（int）, `start_ts`, `end_ts` | ステップの実行終了。start_ts / end_ts は実実行時間 |
| `step_end`（Blocked） | `step`, `status`（=`Blocked`） | 先行エラーによる未実行。exit_code / start_ts / end_ts を持たない |
| `node_end` | `status`（`Success` / `Warn` / `Error`） | 階層の実行終了 |

### 5.4 状態遷移

| 状態機械 | 遷移 |
|---|---|
| NodeStatus（階層: run / scenario / bizdate / process） | `Started → Success \| Warn \| Error` のみ。終了状態からの再遷移は不正 |
| StepStatus（scripts のスクリプト / parallel の子プロセス） | `Pending → Success \| Warn \| Error \| Blocked` のみ（parallel の子は Blocked にならない。§4.14） |

`Warn` は v1.2.0 で追加（REQ-023）。追加的変更のため、旧バージョンの run のジャーナル（Warn なし）もそのままリプレイでき、新旧ジャーナルが混在しても status / report / ハウスキープは壊れない（SPEC-023-04）。

### 5.5 リプレイ時の再検証

`stfw status` / `stfw report` / 実行中の投影は、すべて同一の `Run.Apply` を通してイベントを適用する。生成（実行）経路とリプレイ（復元）経路が同じ検証を共有するため、外部から編集された不正なジャーナルはリプレイ時に検出されエラーになる（`journal replay: journal line {n}: ...`）。検証内容:

- NodeID の形式・run 所属・種別と深さの対応
- node_start: 未開始ノードであること / parent_id が導出値と一致 / 親ノードが Started であること（run を除く）
- steps_enumerated: Started な process ノードに 1 度だけ
- step_end: 列挙済みステップの Pending からの正当な遷移
- node_end: Started からの正当な遷移

`ListRunIDs` は `.stfw/runs/` 直下の run_id 形式のディレクトリを昇順で返し、最新 run は昇順の末尾（= 採番時刻が最も新しいもの）。順序は採番時刻（`yyyymmddhhmmss` 部分）で決め、同一の採番時刻どうしは pid を**数値として**比較する（文字列比較だと桁数の異なる pid で順序が逆転するため）。この順序を `stfw status` / `stfw report` の最新 run、レポート一覧の並び、`--resume` の最新の完了済み run が共有する。

**未開始の run**: ジャーナルが未作成または 0 バイトの run。run ディレクトリ作成から最初のイベント（run の node_start）記録までの間の run で、初期化中（シナリオ複製中で生きている）か、その間に強制終了した残骸かのどちらか。ジャーナルだけでは区別できないため、どちらも表示専用のステータス `NotStarted` として見せる（ジャーナルには現れない）。未開始の run も最新 run の対象から外さない（過去の run へ切り替えると、過去の実行結果を今回の結果と誤認するため）。

| 場面 | 未開始の run の扱い |
|---|---|
| `stfw status`（省略時の最新 run・明示指定とも） | `run_id: {run_id}` と `run [NotStarted]` の 2 行を表示する（exit 0） |
| `stfw report`（省略時の最新 run・明示指定とも） | 詳細ページを作らず `run {run_id} is not started` でエラー（exit 6）。一覧も再生成しない |
| レポート一覧 | `NotStarted` の行として表示する（詳細ページが無いためリンクなし） |
| `--resume` | 完了済みではないため引き継ぎ元にならない（§5.8） |
| ハウスキープ | 他の run と同じ扱い。保存日数を過ぎれば削除され、未設定なら残る（§5.6。未開始の run だけの特別な回収はしない） |

> 未開始の run の表示: `test/acceptance/testdata/script/status_未開始のrunが最新の場合_NotStartedと表示すること.txtar`

> 根拠: `internal/domain/run/{event,run,steps,status,runid,nodeid}.go`, `internal/repository/journal.go`, 採番時刻と順序は `internal/domain/run/runid_order_test.go`・`internal/repository/journal_order_test.go`・`internal/usecase/runscenario/runid_order_test.go`, `internal/usecase/status/status.go`, `test/acceptance/testdata/script/{run_全ステップ成功の場合_Successになること,run_途中でexit6になる場合_後続がBlockedになること,run_途中でexit3になる場合_Warnで続行すること,run_Warn後にexit6になる場合_Errorが優先されること,run_dryrunの場合_executeとpostexecuteをスキップすること}.txtar` の `journal_golden.jsonl`

### 5.6 実行結果ハウスキープ（run 開始時・REQ-019）

run 毎に累積する実行結果（実行ジャーナル + HTML レポート）を、`stfw run` の**開始時の振る舞い**として自動削除する（GitHub issue #4。専用サブコマンド・常駐ジョブは設けない）。

| 項目 | 仕様 |
|---|---|
| 設定 | stfw.yml の `stfw.housekeep.retention_days`（保存日数）。**未設定・`0` は無効（無期限保存）**。負数・非整数は警告して無効扱い |
| 実行契機 | `stfw run` の検証ゲート（構造検証 / requires / 接続情報直書き禁止）通過後・run_id 採番前（誤ったコマンドで削除だけが走ることを防ぐ） |
| 期限判定 | run_id 埋め込みの採番時刻（`RunID.Time()`、ローカルタイムゾーン解釈）が `now - retention_days` より前なら期限切れ。**ファイル mtime に依存しない決定的判定** |
| 削除対象 | `.stfw/runs/{run_id}/`（ディレクトリごと。実行ワークスペース = **エビデンスを含む**、§5.7）と `.stfw/reports/runs/{run_id}.html`（レポート不在は許容） |
| index 再生成 | 1 件でも削除したらレポート index を再生成する（削除済み run が index に残らない） |
| 失敗時 | ハウスキープは補助処理のため **best-effort**。個別の削除失敗は残りを止めず、警告ログのみで本体の実行は継続する |
| 定期実行 | daily 実行の仕組みは提供しない（サーバレス）。定期実行が必要な場合は cron 等の外部スケジューラから `stfw run` を回す運用（run 都度ハウスキープされるため保存期間は実質的に維持される） |

> 根拠: `internal/repository/housekeep.go`, `internal/usecase/runscenario/housekeep.go`, `internal/domain/run/runid.go`（`Time()`）, `test/acceptance/testdata/script/run_開始時ハウスキープの場合_保存期間超過を削除すること.txtar`

### 5.7 実行ワークスペース（run workspace・同一シナリオ並走）

実行時生成物を run_id で名前空間化し、同一シナリオを含む複数の `stfw run` を同一プロジェクトで並走可能にする。

| 項目 | 仕様 |
|---|---|
| 配置 | `.stfw/runs/{run_id}/workspace/{scenario_name}/`（run ディレクトリの一部） |
| 複製契機 | run_id 採番・ジャーナル作成の直後、実行開始（run の node_start）前に、実行対象シナリオごとに `scenario/{name}/` を丸ごとコピー。コピー（resume 時はマージ含む）の失敗は実行を開始せずエラー終了（exit 6）し、空ジャーナルの run ディレクトリを削除する（best-effort・stderr へログ）。`run_id:` は複製**前**に出力するため（大きなシナリオの複製中に無出力にしない意図的な順序）、この場合は出力済みの run_id が無効になる |
| コピー規則 | 通常ファイルとディレクトリを複製し、**パーミッションを保持**する（0600 の入力を group/other へ広げない。setuid/setgid/sticky は保持しない）。通常ファイル・ディレクトリ以外（FIFO 等）は複製時エラー。シンボリックリンクは**リンク先の実体を複製**する（リンクのまま複製すると実行が正本・外部ツリーへ書き込む/相対リンクが切れるため。参照切れ・リンク循環は複製時エラー）。予約出力ディレクトリ名 `evidence/` / `actual/` / `result/` は旧バージョンの実行残骸のため、**ディレクトリ規約上のプロセス位置**（bizdate 直下のプロセスディレクトリ、および parallel の子プロセスディレクトリ）**の直下に限り**コピーしない（§4.7。`data/` 等の入力ディレクトリ配下の同名はコピーする） |
| 実行 | プロセスは複製ツリー上で実行する。階層フック（§4.4）の実体と作業ディレクトリはプロジェクト側 `plugins/{level}/_common/{phase}/` のままで、env（`stfw_scenario_dir` / `stfw_bizdate_dir` / `stfw_process_dir`）が複製側を指す（§4.5）。`scenario/` 配下の正本は読み取りのみで、実行によって変更されない |
| 同梱プラグイン展開先 | run 単位の `.stfw/runs/{run_id}/plugins/process/{type}/` へ展開する（通常プロセスは実行のたびにワイプ + 再展開。parallel の子は並走中の展開衝突を避けるため並走開始前にタイプ単位で 1 回のみ展開する（§4.14）。並走 run 間では展開が衝突しない）。`stfw plugin install` の展開先 `.stfw/plugins/` は従来どおり |
| stdout | run 開始時に `run_id: {run_id}` に続けて `workspace: {絶対パス}` を出力する（エビデンスの所在案内） |
| ライフサイクル | ワークスペースは run ディレクトリの一部としてハウスキープ（§5.6）で削除される。**エビデンス（`evidence/` / `actual/` / `result/`）も run と共に削除される**ため、保存が必要なエビデンスは `retention_days` 内に外部へ回収する。期限判定は run_id 採番時刻ベース（§5.6）のため、`retention_days` は想定される最長の run 実行時間より十分長く設定する（実行中 run のワークスペースが並走 run のハウスキープで削除されることを防ぐ） |
| 並走時に共有のままの領域 | `.stfw/reports/index.html`（全 run 共有。原子的書き込みの後勝ちスナップショットで、並走 run の終了タイミングによっては**完了済み run が Started 表示のまま残り得る**。次の `stfw run` / `stfw report` の再生成で整合する）、`.stfw/cache/plugins/`（provisioning 済み資産の読み取り共有）、プロジェクトの `plugins/` / `config/`（読み取り共有） |

> 根拠: `internal/repository/workspace.go`, `internal/repository/plugin.go`（`MaterializePlugin`）, `internal/usecase/runscenario/{runscenario,process,parallel}.go`, `test/acceptance/testdata/script/{run_実行する場合_ワークスペースへ複製して実行すること,run_実行する場合_公開envが契約どおりであること}.txtar`

### 5.8 resume（`--resume`・前 run ワークスペースの引き継ぎ）

失敗した run のやり直し（`--from` / `--only` との併用が主用途）で、前 run が生成したエビデンス・実行時生成の入力を新しい run へ引き継ぐ。

| 項目 | 仕様 |
|---|---|
| 指定 | `--resume`（値省略 = 最新の**完了済み** run）/ `--resume=<run_id>`（明示指定。`=` 区切りのみ）。`--resume=`（空値）はエラー。「最新の完了済み run」は成否を問わない（Error 完走も対象。実行中・初期化中の run はスキップ）ため、引き継ぎたい run の後に別の run（resume なしの部分実行等）を挟んだ場合は `--resume=<run_id>` で明示指定する |
| 引き継ぎ元の解決 | ハウスキープ（§5.6）後・新 run_id 採番前に解決・検証する（引き継ぎ元の不正・対象シナリオ不在は採番前に fail-fast する。マージ実行時の I/O 失敗は §5.7 複製契機と同じ扱い = run ディレクトリ削除 + 出力済み run_id は無効）。**完了済み（run の node_end 記録済み）の run のみ**引き継ぎ元にできる（実行中 run の書き込み途中ワークスペースを非原子的に取り込むことを防ぐ）。完了済み run が無い / 指定 run_id が不正・不存在・未完了 / 引き継ぎ元ワークスペースに対象シナリオが無い場合は実行を開始せずエラー（exit 6） |
| マージ規則 | 正本の複製（§5.7）を行った**後**、引き継ぎ元 run のワークスペースの同一シナリオツリーを**既存ファイルを上書きせずに**マージ取り込みする。**正本（今回の複製）が優先** = 正本への修正が resume 後の実行に反映される。同一パスの種別（ファイル/ディレクトリ）が正本と前 run で異なる場合も正本を優先し、前 run 側は取り込まない。前 run にのみ存在するもの（`evidence/` / `actual/` / `result/`、実行時生成された `data/` 等）が引き継がれる。正本から削除したファイルが前 run のワークスペースに残っている場合は引き継がれる（削除は反映されない） |
| ジャーナル | 新しい run_id の別実行として記録する（§5.1 の不変性は維持）。run の node_start attrs に `resume_from`（引き継ぎ元 run_id）を記録する（§5.3） |
| stdout | `workspace:` 行に続けて `resume_from: {run_id}` を出力する |
| 適用範囲 | 実行対象の全シナリオに適用する（`--from` / `--only` なしでも指定可。ただし収集プロセスが再実行されれば引き継いだエビデンスは上書きされる） |

> 根拠: `internal/repository/workspace.go`（`MergeRunWorkspace`）, `internal/usecase/runscenario/runscenario.go`, `internal/presentation/cli/run.go`, `test/acceptance/testdata/script/run_resumeを指定する場合_前runの生成物を引き継ぐこと.txtar`

---

## 6. OTLP トレースエクスポート

### 6.1 エクスポート設定の解決順

| 優先 | 設定 | 挙動 |
|---|---|---|
| 1 | 環境変数 `OTEL_EXPORTER_OTLP_ENDPOINT` または `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT` | OTel SDK（otlptracehttp）の標準解決に委ねる（stfw はオプションを指定しない） |
| 2 | stfw.yml の `stfw.otel.endpoint` | `WithEndpointURL` として使用。パス無し URL は `/v1/traces` が補完される |
| 3 | どちらも未設定 | **TracerProvider を組み立てず一切送信しない** |

プロトコルは OTLP/HTTP（既定 `application/x-protobuf`）。OTel 標準環境変数 `OTEL_EXPORTER_OTLP_PROTOCOL` /
`OTEL_EXPORTER_OTLP_TRACES_PROTOCOL` に `http/json` を指定すると JSON で送信する（otel SDK v1.47.0 以降の SDK 側解決。
`grpc` を指定しても gRPC にはならず HTTP のまま送信する）。環境変数で送信先を指定した場合、TLS か平文かは
URL のスキームで決まり、`OTEL_EXPORTER_OTLP_INSECURE` / `OTEL_EXPORTER_OTLP_TRACES_INSECURE` より優先される（otel SDK v1.48.0 以降の
SDK 側解決。以前は `https://` + `INSECURE=true` が平文、`http://` + `INSECURE=false` が TLS だった。TLS で送るには `https://` を指定する）。リソース属性は `service.name=stfw`, `service.version={バージョン}`。

### 6.2 スパンマッピング

1 run = 1 トレース。ルート（run）の `node_end` でスパンツリー全体を確定し、開始順（親が先）でエクスポートする。step スパンは親 process スパンの直後に並ぶ。スパンの開始・終了時刻はジャーナルイベントの時刻と一致する。

| 階層 | スパン名 | スパン属性 | スパンステータス |
|---|---|---|---|
| run | `stfw run` | `stfw.run_id`, `stfw.node.type`=`run`, `stfw.node.id`, `stfw.run.mode`（`run` / `dry-run` — `--` 接頭辞を除去して正規化） | Success → Ok / Warn → **Ok + 属性 `stfw.node.status`=`Warn`** / Error → Error |
| scenario | シナリオ名 | `stfw.run_id`, `stfw.node.type`=`scenario`, `stfw.node.id` | 同上 |
| bizdate | ディレクトリ名 | `stfw.run_id`, `stfw.node.type`=`bizdate`, `stfw.node.id`, `stfw.bizdate`, `stfw.seq` | 同上 |
| process | ディレクトリ名 | `stfw.run_id`, `stfw.node.type`=`process`, `stfw.node.id`, `stfw.seq`, `stfw.group`, `stfw.process.type` | 同上 |
| step（Success / Warn / Error） | スクリプト名 | `stfw.run_id`, `stfw.node.type`=`step`, `stfw.node.id`（`{process_node_id}+{step名}`）, `stfw.step.status`, `stfw.step.exit_code`（int64） | Success / Warn → Ok / Error → Error（メッセージ: `step {名} failed with exit_code {n}`） |
| step（Blocked） | スクリプト名 | 同上（`stfw.step.status`=`Blocked`。exit_code なし） | **Unset**（未実行のため。開始 = 終了 = イベント時刻の点として記録） |

Error スパンのステータスメッセージ（階層）: `{node_type} {name} finished with status Error`。
OTel のスパンステータスには Warn 相当がない（Ok / Error / Unset のみ）ため、Warn はスパンステータス Ok + 属性で表現する（SPEC-024-03）: 階層ノードは `stfw.node.status`=`Warn`（Warn のときのみ付与）、step は既存の `stfw.step.status` が `Warn` を持つ。
未終了（node_end 未記録）のノードはスパンにしない。Pending の列挙（steps_enumerated）はスパンにしない。

### 6.3 失敗時の扱い

- 投影・送信の失敗は **警告ログのみで実行結果へ影響しない**（exporter のセットアップ失敗時は無効化して続行）
- run 終了時に `ForceFlush` + `Shutdown` を **10 秒タイムアウト** で待つ（送信先が到達不能でもそれ以上待たない）。エラー時（run 失敗時）も flush する

> 根拠: `internal/usecase/runscenario/otel.go`, `internal/domain/notify/{projector,span}.go`, `internal/gateway/otlptrace.go`, `internal/usecase/runscenario/otel_test.go`, `internal/domain/notify/projector_test.go`, `test/acceptance/testdata/script/run_OTLPを設定する場合_トレースを送信すること.txtar`

---

## 7. HTML レポート

### 7.1 生成タイミングと出力構成

| 項目 | 仕様 |
|---|---|
| 実行中の増分生成 | run の `node_start` / process の `node_end` / run の `node_end` のたびに再生成（reporter がジャーナルイベントに連動）。生成失敗は警告ログのみで実行に影響しない |
| オンデマンド生成 | `stfw report [run_id] [--out dir]`（ジャーナルからの投影を再実行） |
| 出力先 | 既定 `.stfw/reports/`（`--out` で任意ディレクトリ） |
| 出力ファイル | `index.html`（run 一覧・新しい run が先頭 = §5.5 の順序の逆順）+ `runs/{run_id}.html`(run 詳細: サマリ + 階層ツリー表 + ステップ行) |

### 7.2 表示仕様

- run 詳細: status / mode / params / start / end / processing time（`HH:MM:SS`。24 時間超は時をそのまま加算）+ ノード表（インデント = 12 + 深さ×24 px）。未実行ステップ（Pending / Blocked）は時刻欄が空
- run 一覧: 未開始の run は `NotStarted` として表示する（§5.5。リンクなし・灰色）。それ以外でジャーナルを読めない・run 階層イベントの無い run は `Unknown` として表示
- 実行中判定: run 階層の `node_end` 未記録なら `Started`（InProgress）
- ステータスバッジの配色: Success=緑 / **Warn=黄** / Error=赤 / Blocked=橙灰。Warn の一覧性により、差分確認モード（compare `on_mismatch: warn`）ではレポートがそのまま「比較 NG の鳥瞰」ビューになる（SPEC-024-02）

### 7.3 meta refresh・自己完結・原子的書き込み

| 項目 | 仕様 |
|---|---|
| meta refresh | 実行中の run 詳細ページ、および実行中 run を含む index に `<meta http-equiv="refresh" content="5">` を挿入。終了後の再生成で外れる |
| 自己完結 | inline CSS のみの静的 HTML（外部リソース・JS なし）。テンプレートはバイナリ同梱（`assets/report/*.tmpl`） |
| 原子的書き込み | 同一ディレクトリに一時ファイルを書いてから `rename` で置き換え（nginx 等の同時配信中でも壊れたページを見せない） |
| パーミッション | 公開前に **0644 へ chmod**（別ユーザーの配信プロセスが読めるようにする） |

> 根拠: `internal/usecase/runscenario/reporter.go`, `internal/repository/report.go`, `internal/gateway/htmlwriter.go`, `assets/report/{index,run}.html.tmpl`, `internal/domain/run/duration.go`, `test/acceptance/testdata/script/report_run中とオンデマンドの場合_HTMLを生成すること.txtar`

---

## 8. 設定（stfw.yml）

### 8.1 上書きチェーン

| 対象 | 順序（後勝ち） |
|---|---|
| プロジェクト設定 | 同梱デフォルト（`assets/config/stfw.yml`）→ プロジェクト `{proj}/stfw.yml`（無ければデフォルトのみで動作） |
| プラグイン設定（プロセス実行時に追加注入） | プラグイン `{plugin}/config.yml` → プロジェクト `{proj}/config/plugins/process/{type}/config.yml` → プロセス `{process_dir}/config/config.yml` |

### 8.2 env フラット化規則（v0.2 export_yaml 互換）

- map はキーを `_` で連結: `stfw.loglevel` → `stfw_loglevel`
- list は添字を付与: `stfw.sample.list[0]` → `stfw_sample_list_0`
- 値中の `${VAR}` は **環境変数で展開**（未定義は空文字。bash の `source` と同挙動）
- null 値は空文字
- フラット化結果の全キーが実行時 env として全スクリプトへ公開される
- **`stfw run` 開始時と `stfw plugin install`（`stfw init` のプラグイン一括 install を含む）の設定読込前に、stfw.yml（+ 同梱デフォルト）のフラット化結果を stfw 自身の環境変数へ export する**（v0.2 `export_yaml` 互換。install は v1.9.0〜）。これによりプラグイン/プロセス config チェーン（§8.1 の下段）の `${...}` 展開から stfw.yml の設定値を参照できる。例: stfw.yml に `stfw.db.database: appdb` を置き、`config/plugins/process/{type}/config.yml` で `database: ${stfw_db_database}` と参照すると、接続先 DB 名をプロジェクトで 1 か所に集約できる（接続先ホスト・パスワードは §4.7 の禁止契約どおり inventory + secret で解決し、config には書かない）。

> **list 値の上書きに関する既知の制約**: 上書きチェーン（§8.1）は各レイヤーを同一マップへ後勝ちでフラット化する。list は添字キー（`_0`, `_1`, …）に展開されるため、**上位レイヤーがより短い list で上書きしても、下位レイヤーの余分な末尾添字（`_2` 以降など）は残留する**（プラグインは添字を空になるまで読むため、残留要素も有効になる）。これは list 値をとる全設定（`key_patterns` / `tables` / `targets` / invoke の `env` 等）に共通する。**list を完全に置き換えたい場合は単一レイヤーで定義するか、上書き側の要素数を同数以上にする**こと（post-flatten では「list 添字」と「数値 map キー」が区別できないため、汎用的な末尾クリアは行わない）。

### 8.3 キー一覧

同梱デフォルト（`assets/config/stfw.yml`）:

| キー | デフォルト | 実装が直接参照するか |
|---|---|---|
| `stfw.loglevel` | `info` | ○（ログレベル。`--log-level` が優先） |
| `stfw.timezone` | `Asia/Tokyo` | ×（env 公開のみ。ジャーナル・レポートの時刻はプロセスのローカルタイムゾーン） |
| `stfw.housekeep.retention_days` | `0`（無効） | ○（run 開始時の実行結果ハウスキープ。§5.6） |
| `stfw.process.parallel.max_parallel` | `0`（上限なし） | ○（組込み parallel プロセスの同時実行数の上限。§4.14） |

プロジェクトテンプレート（`stfw init` が生成する `stfw.yml`）が追加で持つキー:

| キー | テンプレート値 | 実装が直接参照するか |
|---|---|---|
| `stfw.project_version` | `0.1.0` | ×（env 公開のみ） |
| `stfw.inventory` | `staging.yml` | ○（`stfw inventory` / `ssh trust` が読む inventory ファイル名） |
| `stfw.housekeep.retention_days` | `30`（テンプレートで上書き） | ○（run 開始時の実行結果ハウスキープ。§5.6） |
| `stfw.otel.endpoint` | コメントアウト | ○（OTLP 送信先。§6.1） |
| `stfw.sample.*` | サンプル | ×（フラット化のデモ） |

上記以外の任意のキーも定義でき、フラット化されて env として公開される。

### 8.4 廃止キー警告

`stfw_server_` で始まるキー（v0.2 の `stfw.server.*`）が存在する場合、読み込み時に警告を 1 回出力する:
`stfw.server.* は v1.0 で廃止されました (実行エンジン内包化により digdag server は不要です)`。設定値は実行に影響しない。
v0.2 の `stfw.webhooks.*` は警告なしで読み飛ばされる（env としてフラット化公開はされる）。

> 根拠: `internal/repository/config.go`, `assets/config/stfw.yml`, `assets/template/stfw.yml`, `internal/repository/plugin.go`（ProcessConfigEnv）, `internal/usecase/runscenario/env.go`（exportConfigEnv）, `test/acceptance/testdata/script/{run_実行する場合_公開envが契約どおりであること,run_scripts以外の独自プラグインの場合_exec契約どおり実行すること,run_configの変数展開の場合_stfwymlの値を参照できること}.txtar`

---

## 9. secret / inventory / ssh trust

### 9.1 secret（age 形式）

| 項目 | 仕様 |
|---|---|
| 暗号方式 | age。鍵は耐量子の MLKEM768-X25519（公開鍵 `age1pq1...`、秘密鍵 `AGE-SECRET-KEY-PQ-1...`）。v1.11 以前が作った X25519 の鍵（`age1...` / `AGE-SECRET-KEY-1...`）もそのまま使え、`secret set` のときだけ `secret rotate` を勧める警告を出す。保存は ASCII armor 形式（`-----BEGIN AGE ENCRYPTED FILE-----`）+ 末尾改行 |
| キーペア | `config/encrypt/key.txt`（秘密鍵・0600・age-keygen 互換レイアウト: コメント 2 行 + 鍵 1 行）/ `config/encrypt/key.txt.pub`（受信者公開鍵・0644） |
| secret ファイル | `config/passwd/{host}-{user}`（0600）。`host` / `user` 中の `:` は `_` へ置換。空・パス区切り・`.` `..` は拒否 |
| 書き込み | 一時ファイルへ書いてから置き換える（途中で止まっても元のファイルが壊れない） |
| 同時実行 | keygen / rotate / set / migrate は `.stfw/secret.lock` の排他ロックで 1 つずつ行う（後のものは待つ。強制終了してもロックは残らない） |
| 鍵の組の確認 | `secret set` は、`key.txt.pub` に対応する秘密鍵が `key.txt` に無ければ保存せずエラー（exit 6）。`secret migrate` も変換を始める前に確かめる。`key.txt` が無い環境では確かめない |
| 再生成・上書き抑止 | keygen は既存 `key.txt` があれば `--force` 必須。set は既存エントリがあれば `--force` 必須（v0.2 互換） |
| 空パスワード | 拒否（`password must not be empty`） |

### 9.2 旧形式（v0.2）からの migrate

| 項目 | 仕様 |
|---|---|
| 旧形式判定 | ファイル先頭が `-----BEGIN PKCS7-----`（openssl `smime -encrypt -outform PEM` の出力） |
| 復号 | 旧 RSA キーペア `config/encrypt/encrypt_key`（X.509 証明書）+ `config/encrypt/decrypt_key`（PKCS#8。PKCS#1 にもフォールバック）で S/MIME CMS EnvelopedData を復号 |
| 変換 | 復号値の末尾改行を除去（v0.2 の `echo \|` 由来）→ age で再暗号化。変換元は `{name}.bak` へ退避。`.bak` は一覧・以降の処理から除外 |
| 前提 | 事前に `stfw secret keygen` 済みであること。age 形式のファイルはスキップ |
| 旧形式の直接読込 | `secret show` 等は復号せずエラー（`run \`stfw secret migrate\` first` を案内） |

### 9.3 鍵の入れ替え（rotate）

X25519 の鍵から耐量子鍵への移行と、鍵の定期的な入れ替えに使う。途中で止まっても、どの secret も復号できる状態を保つ。

| 手順 | 内容 |
|---|---|
| 1. 事前確認 | age 形式の secret をすべて復号する。1 つでも失敗したら何も変えずにエラー（exit 6）。v0.2 形式は旧 RSA キーで暗号化されていて対象外のため、警告して飛ばす |
| 2. 退避 | いまの秘密鍵を `config/encrypt/key.txt.{YYYYMMDDhhmmss}.bak`（0600。同じ秒に重なったら `-2` から連番）へ複製する。別のブランチなどに残る旧 secret を読むため。不要になったら手で消す |
| 3. 鍵の切り替え | `key.txt` を「新しい鍵 + いまの鍵」にし、`key.txt.pub` を新しい公開鍵にする |
| 4. 再暗号化 | 各 secret を新しい鍵で暗号化し直す |
| 5. 仕上げ | すべての secret が新しい鍵だけで復号できることを確かめてから、`key.txt` を新しい鍵だけにする |

- 退避した `.bak` は秘密鍵なので git に入れない。`stfw init` の `.gitignore` は `config/encrypt/*.bak` を除外する。**v1.11 以前に作ったプロジェクトは `.gitignore` へ手で足す**
- 鍵や secret がシンボリックリンクなら、リンクを残してリンク先を更新する
- Windows の 0600 は効かず、置き換えた鍵と `.bak` のアクセス権は `config/encrypt/` から継承する。利用者を絞るときはフォルダに設定する
- ロックは v1.11 以前の stfw には効かない。**同じプロジェクトで旧版の `secret set` などを同時に実行しない**（更新が失われうる）
- 途中で止まったら、もう一度 `stfw secret rotate` を実行する（`key.txt` に両方の鍵があるため続きから復号できる）
- 鍵を複数の環境で共有しているときは、新しい `key.txt`・`key.txt.pub` と `config/passwd/` を一緒に配る
- 新しい鍵の secret は v1.0.0 以降の stfw で読める（age v1.3 以降を含むため）

### 9.4 マスキング仕様

- 全ログ出力（stderr）は Masker（io.Writer ラッパ）を経由し、登録済みシークレット文字列を `[secret]` へ置換する
- 初期登録: 環境変数 `PASSWORD` / `TOKEN` の値（設定されている場合。v0.2 互換）
- 追加登録: `secret set` の入力値、`secret migrate` / `secret rotate` の復号値
- `secret show` の出力は意図的な表示のため登録しない

### 9.5 inventory

| 項目 | 仕様 |
|---|---|
| 配置 | `config/inventory/{stfw.inventory で指定したファイル名}`（テンプレート既定: `staging.yml`） |
| 形式（v0.2 互換） | `stfw_inventory:` 直下に `- {group}:` → ホストのリスト。各ホストは**文字列**（IP / ホスト名）または**構造化エントリ**（`host` + `arch`。P2 で追加・後方互換）|
| 同名グループ | ホストをマージ |
| `all` | 全グループ横断の予約グループ名 |
| 出力規則 | ホストは昇順・重複排除・空要素除外（v0.2 の `sort \| uniq` 互換） |
| exists 判定 | ホスト取得結果の有無で判定（定義済みでも空のグループは `false`） |
| arch | 構造化エントリの `arch` は `stfw inventory arch {host}` で取得。収集系プラグインの logfilter バイナリ送り分け用（§4.8。`arch` 未指定は空） |

```yaml
stfw_inventory:
  - web:
    - 127.0.0.1              # 文字列形式（v0.2 互換）
    - localhost
  - db:
    - host: db1.example      # 構造化エントリ（arch 付き）
      arch: linux_amd64
```

### 9.6 ssh trust

| 手順 | 内容 |
|---|---|
| 1. 対象解決 | 引数が inventory の存在するグループならグループ内全ホスト、そうでなければ単一ホスト（inventory が読めない場合も単一ホスト扱い） |
| 2. 登録済み判定 | `~/.ssh/known_hosts` の行にホスト文字列が **部分一致** で含まれればスキップ（正常終了・v0.2 互換） |
| 3. 旧キー削除 | `ssh-keygen -R <host>`（出力破棄） |
| 4. 再登録 | `ssh-keyscan <host>` の stdout を `~/.ssh/known_hosts` へ追記（ディレクトリ 0700 / ファイル 0600 で作成） |

> 根拠: `internal/domain/project/{secret,inventory}.go`, `internal/repository/{secret,inventory}.go`, `internal/usecase/{secret/secret.go,sshtrust/sshtrust.go}`, `internal/gateway/sshkeyscan.go`, `internal/presentation/logger/masker.go`, `test/acceptance/testdata/script/{secret_鍵生成とパスワード設定の場合_暗号化して保存すること,secret_旧形式の場合_ageへ移行できること,secret_鍵を入れ替える場合_登録済みのsecretを引き続き復号できること,sshTrust_未登録ホストの場合_knownhostsへ登録すること,inventory_グループを問い合わせる場合_ホストを解決すること}.txtar`

---

## 10. 配布と実行環境

### 10.1 バイナリ配布（GoReleaser）

| 項目 | 仕様 |
|---|---|
| 対応プラットフォーム | linux / darwin × amd64 / arm64、windows / amd64（windows/arm64 は除外） |
| ビルド | `CGO_ENABLED=0`, `-trimpath`, `-ldflags "-s -w -X ...cli.Version={{.Version}}"` |
| アーカイブ | `stfw_{version}_{os}_{arch}.tar.gz`（windows は zip）。LICENSE / README.md を同梱 |
| チェックサム | `checksums.txt` |
| リリース先 | GitHub Releases（`scenario-test-framework/stfw`） |

### 10.2 Docker image

マルチステージ 1 Dockerfile で 2 種のイメージを提供する（`--target` で選択。無指定の `docker build` は最終ステージ = full になるため、通常版は `--target runtime` を明示する）。

**stfw（通常版・target: runtime）**

| 項目 | 仕様 |
|---|---|
| ベース | ビルド: `golang:1.27` → 実行: `cgr.dev/chainguard/wolfi-base`（Wolfi。Chainguard のコンテナ専用ディストリビューションで glibc・`apk`。v1.7.0 で `debian:bookworm-slim` から変更）。無料で取れるのは `latest` だけのため **digest で固定**し、Dependabot（docker）が digest を更新する。ビルド時に `/etc/apk/world` の版の固定を外してから `apk upgrade` するため、digest が古くてもパッケージは最新になる（wolfi-base は全パッケージを `名前=版` で固定しており、外さないと `apk upgrade` は成功しても何も更新しない） |
| 再現性（意図した割り切り） | パッケージの版は固定しない（修正版を常に取り込むため）。そのため同じコミットでもビルドした日でパッケージの版が変わり、過去のリリースを同じ中身で作り直すことはできない。各リリースの中身は公開イメージ自体で確かめる（パッケージは `/lib/apk/db/installed`。必要なら `trivy image --format cyclonedx` などで公開イメージから SBOM を作る。SBOM は CI では作らない。Chrome は `/opt/chrome/VERSION`）。部品の欠けは各ビルドのスモークテスト（§10.4）で検出する |
| ベースの選定理由 | Debian 12 では修正版の無い脆弱性が通常版 456 件・full 版 1843 件残り（大半は Chromium）、取り込みようがなかった。Wolfi は部品が少なく修正版への追従が早い（通常版・full 版とも 0 件。v1.7.0 時点の Trivy 0.76.2 で測定）。Alpine は脆弱性情報が修正済みのものしか載らず未修正分が見えないこと、Google 公式の Chrome が musl では動かないことから採らない。シェルの無い distroless はプラグイン契約（任意言語のスクリプト実行）のため採らない |
| 追加パッケージ | bash, curl, openssh-client + openssh-keygen + openssh-keyscan（`stfw ssh trust` が `ssh-keygen` / `ssh-keyscan` を使う。Wolfi では別パッケージ）, ca-certificates, tzdata（`TZ` 指定を効かせる。無いと stfw も `date` も黙って UTC になる）（プラグイン契約が任意言語スクリプト実行のため distroless にしない）+ GNU 版の基本コマンド（coreutils, findutils, grep, sed, gawk, gnutar, gzip, diffutils。wolfi-base の既定は BusyBox のため、利用者のスクリプトが Debian の頃と同じ GNU 版のオプションで動くようにする。`/bin/sh` は BusyBox の ash） |
| 利用者が追加するとき | `apk add`（Wolfi のパッケージ名）。`apt-get` は使えない。Debian 版にたまたま入っていたコマンド（`perl` など）は入らない |
| ユーザー | `stfw`（uid 1000・gid 1000・シェル `/bin/bash`）。`/work/.stfw/reports` を事前作成し所有権を付与 |
| 実行 | `WORKDIR /work`, `ENTRYPOINT ["stfw"]` |
| 配布 | `ghcr.io/scenario-test-framework/stfw`（タグ: `latest` + semver。linux/amd64 + linux/arm64） |

**stfw:full（全組込みプラグインのランタイム同梱版・target: full）**

| 項目 | 仕様 |
|---|---|
| ベース | runtime ステージからの派生（上記に追加インストール） |
| 追加パッケージ | sshpass（collect 系 / sshExec / scpPut）、mariadb-13.1-client + mariadb-13.1-dump + mariadb-connector-c（`mysql` / `mysqldump`）、postgresql-18-client（`psql`）、valkey-9.1-cli（`redis-cli`。Valkey は Redis 互換の後継）、fontconfig・font-noto-cjk と Chrome の依存ライブラリ（invokeWeb。共有ライブラリ名 `so:` で指定） |
| コマンド名の用意 | Wolfi には `mysql` / `mysqldump` / `redis-cli` の名前が無いため、`/usr/local/bin/mysql` と `/usr/local/bin/mysqldump`（`mariadb` / `mariadb-dump` を呼ぶラッパー。symlink だと名前の非推奨警告が出る）と `/usr/local/bin/redis-cli`（`valkey-cli` への symlink）を置く。組込みプラグインが使うのは `mysql` だけで、`mysqldump` は Debian 版の利用者スクリプトとの互換のため。`mysqladmin` などその他の MySQL 系コマンドと `chromium` コマンドは無い（ブラウザは `K6_BROWSER_EXECUTABLE_PATH` で指す） |
| 中身の比較（v1.6.12 → v1.7.0） | MariaDB クライアント 10.11 → 13.1、`psql` 15 → 18、`redis-cli` は Redis 7 → Valkey 9.1、OpenSSH 9.2 → 10.6、ブラウザは Debian の chromium → Chrome for Testing |
| MySQL 接続の既定 | `/etc/my.cnf` の `[client]` に `ssl-verify-server-cert=0` と `plugin-dir=/usr/lib/mariadb/plugin`。MariaDB 11.4 以降のクライアントは既定でサーバー証明書を検証し、自己署名の MySQL 8 に繋がらないため、Debian の頃（MariaDB 10.11 クライアント）と同じ「検証しない」に戻す。MySQL 8 以降の認証方式（caching_sha2_password）の部品は mariadb-connector-c の置き場所を指す。**MySQL 8.4 / MariaDB 11.4 / PostgreSQL 15 / Redis 7.4・8 の平文サーバーへの接続を検証済み** |
| Chrome | Google 公式の Chrome for Testing の画面なし版（`chrome-headless-shell`）を `/opt/chrome` に置く（`/opt/chrome/VERSION` に版）。Wolfi の chromium パッケージは更新が止まっている（149 版。修正版のある脆弱性 1815 件）ため使わない。**apk のパッケージではないため Trivy には見えない**。代わりに版を Dockerfile の `ARG CHROME_VERSION` で固定し、定期チェックが Chrome for Testing の Stable と比べる（§10.4）。配布物に公式のチェックサムが無いため、版を上げるときに両 arch の zip の sha256 を取得して `CHROME_SHA256_AMD64` / `CHROME_SHA256_ARM64` に記録し、ビルド時に照合する。**版を上げるときは 3 つの ARG を同時に変える**。取得と展開は別ステージで行い、取得用の部品（zip など）を full に残さない |
| k6 / compare-files / logfilter | `/opt/stfw/bundled/{tool}/` に同梱し、ENV `stfw_plugin_bundled_dir=/opt/stfw/bundled` で公開する（プラグインは永続キャッシュが無ければ版一致の同梱版を使うため、`stfw plugin install` / ネットワークなしで実行できる。§4.8）。**取得はビルド時に各プラグインの `bin/install/install` を `stfw_plugin_cache_dir=/opt/stfw/bundled` で実行**して行い（資産名・os_arch 判定を Dockerfile に二重実装しない）、版（と logfilter の arches）は**各プラグインの既定設定 `config.yml` を正**とする（`compare_files_version` / `k6_version` / `logfilter_version` / `logfilter_arches`）。版は `{tool}/VERSION` に記録する。compare-files / k6 はイメージの arch 版 1 種、logfilter は収集先ホスト用に `logfilter_arches` の全 arch。k6 は invokeRest / invokeWeb で共有するため両者の `k6_version` が食い違うとビルド失敗。compare-files も compare / compareRegex で共有し（`compare-files/{os_arch}/` に `compare_files` と `compare_regex` を置き、`VERSION` は 1 つ）、両者の `compare_files_version` が食い違うとビルド失敗。**版を上げるときは config.yml だけを変更すればイメージも追従する** |
| Chrome 連携 | `K6_BROWSER_EXECUTABLE_PATH=/opt/chrome/chrome-headless-shell` と `K6_BROWSER_ARGS=no-sandbox` を ENV で設定（コンテナ内は seccomp で user namespace を作れず Chrome の sandbox が起動しないため。K6_BROWSER_ARGS はカンマ区切り・`--` なしの k6 形式 — k6 `browser/env/env.go` / `chromium/browser_type.go` で確認）。**k6 v2.4.0 + Chrome for Testing 159 で browser テスト（setContent + locator + check）の動作を linux/arm64・linux/amd64 で検証済み。日本語の描画はスクリーンショットを目視で確認済み**。スモークテスト（`.github/scripts/smoke-image.sh`。§10.4）は Chrome の起動と DOM の操作、fontconfig から日本語フォントが見えることを確かめる（描画そのものは自動では見ない） |
| 配布 | タグ: `full` + `{semver}-full`（linux/amd64 + linux/arm64） |

### 10.3 compose.yaml（HTML レポート配信つき）

| サービス | 役割 |
|---|---|
| `stfw` | CLI 実行用（`profiles: ["cli"]` で常駐対象外。`docker compose run --rm stfw ...`）。カレントを `/work` に、named volume `reports` を `/work/.stfw/reports` にマウント |
| `reports-init` | one-shot で `reports` volume を `chown 1000:1000`（nginx が先に起動しても stfw が書けるようにする。nginx は `service_completed_successfully` に依存） |
| `nginx` | `nginx:1-alpine`。`reports` volume を `/reports` に **読み取り専用（:ro）** マウントし 8080→80 で配信（`root /reports; index index.html; autoindex on`。設定は compose の `configs` インライン定義） |

### 10.4 GitHub Actions（4 ワークフロー。GitHub Pages 公開の `pages.yml` は除く）

| ワークフロー | トリガー | 内容 |
|---|---|---|
| `ci.yml` | pull_request | golangci-lint + `go build ./...` + `go test ./...` + `govulncheck ./...`（呼び出し経路のある依存・Go 本体の脆弱性で失敗。Go 本体は go.mod の `toolchain` で判定）+ 除外リストの検査の見本テスト（`test-check-trivyignore.sh`。実際の `.trivyignore.yaml` の検査と、すり抜けの見本を含む） |
| `build.yml` | push（master） | `go vet` + `go test` + GoReleaser snapshot（成果物を 7 日保持の artifact 化）+ Docker build（runtime / full の 2 ターゲット、push なし）+ 同梱ツールの解決の確認 + 両イメージのスモークテスト（`smoke-image.sh`。stfw と組込みプラグイン・`stfw ssh trust` が呼ぶコマンドの存在と起動、GNU 版の基本コマンド、`TZ` の反映、full は DB クライアントと MySQL の認証部品・日本語フォント・同梱の compare-files（`compare_files` と `compare_regex`）の起動・同梱 Chrome での k6 ブラウザモード。ネットワークなし。amd64 は docker ジョブ、arm64 は `docker-arm64` ジョブ（`ubuntu-24.04-arm` runner）で両 arch とも行う。Chrome の依存ライブラリが arch ごとに違うため）。リリース（release.yml）でも公開前に同じスモークテストを両 arch で行う（下の release.yml の行）+ 両イメージの Trivy スキャン（下の合否の基準。公式イメージ `aquasec/trivy` を digest 固定で実行し、runner のアーキテクチャのみ検査） |
| `scheduled-scan.yml` | schedule（毎週月曜 00:17 UTC）/ workflow_dispatch | 取り込み漏れの定期チェック。① キャッシュを使わずに両イメージを作り（ベースは digest 固定のため同じものを使い、ベースの更新は Dependabot の PR で行う。パッケージはビルド時の `apk upgrade` で最新になる）、build.yml と同じスモークテストと、同じ基準の Trivy スキャン（Wolfi の新しい修正版を検出。ビルド時の `apk upgrade` / `apk add` が最新を取るため、取り込みは再ビルド＝次のリリースで行う）+ 除外リストのうち、もうどのイメージでも見つからなくなった行（対応版を取り込んだ後の消し忘れ）を警告のみ（ジョブを失敗させない）② 同梱ツールの既定版（各プラグインの `config.yml`）が各ツールの最新リリースか、stfw:full の Chrome（Dockerfile の `CHROME_VERSION`）が Chrome for Testing の Stable か（新しい版があれば失敗。Chrome は Trivy に見えないため、この版の確認が脆弱性の取り込み漏れの検知を兼ねる。あわせて**公開済みの `:full`（amd64・arm64）の `/opt/chrome/VERSION`** も Stable と比べ、古ければ失敗する。master の版を上げてもリリースするまで利用者のイメージは古いままのため、「リリースが要る」を知らせる。中身は実行せずファイルだけ取り出す）③ `govulncheck ./...`。見つかったらジョブを失敗させ、リリースは止めない。schedule は既定ブランチの最新コミットで動く。**通知の条件**: schedule の通知はワークフローを作成した（cron を最後に変更した・無効化後に再度有効にした）ユーザーに届き、そのユーザーが GitHub Actions の Web またはメール通知を有効にしている必要がある。**自動停止**: 公開リポジトリは 60 日間活動が無いと schedule が自動で無効になり、その旨の通知は無い。Actions 画面で無効になっていないかを確認し、無効なら「Enable workflow」または `gh workflow enable scheduled-scan.yml` で戻す |
| `release.yml` | tag `v*` | `go test` + GoReleaser release（GitHub Releases）+ Docker イメージの公開（ghcr.io へ runtime: semver + `latest` / full: `{semver}-full` + `full`。full 側は `flavor: latest=false` で plain latest の自動生成を抑止）。**公開前に両 arch でスモークテストを行う**: Wolfi のパッケージは常に最新へ更新されるため、リリース時のビルドは master で確かめたものと中身がずれうる。そのため arch ごとの専用ランナー（amd64: `ubuntu-latest`、arm64: `ubuntu-24.04-arm`）で ① 確認用にビルドしてローカルへ読み込み ② `smoke-image.sh` を runtime・full にかけ ③ 同じビルダーのキャッシュで作り直してタグなしの digest で push し ④ push したものと ① のレイヤー（diff_id の並び）が一致するかを `verify-pushed-image.sh` で確かめる（キャッシュが外れて作り直されたら失敗）。タグは両 arch の ①〜④ がすべて通ったあとに `docker-publish` ジョブが `docker buildx imagetools create` で付ける。①〜④ のどれかが失敗するとタグは動かず、利用者が取得するイメージは前のリリースのまま（push 済みのタグなし digest は ghcr.io に残る）。タグの付け替えは 1 つずつ行われ原子的ではないため、先に runtime・full とも dry-run で組み立ててから付け替える。付け替えの途中で失敗した（runtime だけ新しくなった）ときは `docker-publish` ジョブを再実行する（同じ digest を付け直すだけ）。Trivy スキャンはリリースでは行わない |

Trivy の合否の基準（`.github/scripts/scan-images.sh`。build.yml と scheduled-scan.yml が共有）:

| 対象 | 扱い | 理由 |
|---|---|---|
| 修正版のある脆弱性（すべての部品・深刻度に関係なく） | 失敗 | 作り直し・版上げで取り込める |
| 除外リスト `.trivyignore.yaml` にある脆弱性 | 合否から外す（結果には `--show-suppressed` で毎回表示） | 修正版があっても自分たちでは取り込めない「対応版待ち」（例: 他社製の同梱 k6 の部品。k6 の新しい版が出るまで直せない） |
| 修正版の無い脆弱性 | 失敗にしない（`--ignore-unfixed`） | 直しようがない |

除外リストの決まり（`.github/scripts/check-trivyignore.sh` が判定の前に検査し、違反なら失敗。yq の読み取りに失敗した場合も失敗）:

| 項目 | 決まり | 理由 |
|---|---|---|
| `paths` | 必須（一覧）。対象の場所（イメージ内のパス）。3 階層以上で、先頭 2 階層とファイル名は具体名。途中の階層だけ階層全体を `*` にできる（例 `opt/stfw/bundled/k6/*/k6`。`*` は 1 階層だけに一致）。`**`・`?`・`[ ]`・`{ }`・`\`、文字と `*` を混ぜた階層、絶対パスは不可 | 書かない・広く書くと全体の除外になり、同じ脆弱性を別の部品でも見逃す（Trivy の照合は `**` や `{a,b}` も解釈するため、書き方を限定する） |
| `expired_at` | 必須。引用符なしの `yyyy-mm-dd` で、明日以降かつ今日から 60 日以内（日付は UTC） | 期限が来たら失敗に戻り、見直しになる（k6 のリリース間隔 6〜7 週間を 1 回待てる長さ）。Trivy は期限日の 0 時（UTC）に除外をやめるため、期限日当日はもう効かない |
| `statement` | 必須。何を待っているか | レビューと後からの見直しのため |
| その他 | YAML の文書は 1 つだけ。最上位は `vulnerabilities` だけ、各行のキーは `id`・`paths`・`expired_at`・`statement` だけ（`purls` なども書かない） | Trivy は最初の文書しか読まないため、2 つ目の文書で検査をすり抜けさせない。使わない書き方で誤った除外を見落とさない |

運用: 新しい指摘で失敗したら、取り込めるものは直す PR、取り込めないものは除外リストに行を足す PR を作る。対応版を取り込んだら該当の行を消す（定期チェックが消し忘れを警告する）。期限切れで失敗したら、取り込むか、理由を更新して延長する。除外リストの形式は Trivy の試験的な機能のため、Trivy の版を上げるときは「場所の限定」「期限切れで効かなくなる」「`*` の照合」が変わっていないかを確かめ直す。

> 根拠: `.goreleaser.yaml`, `Dockerfile`, `compose.yaml`, `.github/workflows/{ci,build,release,scheduled-scan}.yml`, `.github/scripts/{scan-images,check-trivyignore,check-trivyignore-stale,trivyignore-lib,test-check-trivyignore,check-bundled-versions,smoke-image}.sh`, `.github/scripts/smoke-browser.js`, `.trivyignore.yaml`

---

## 11. v0.2 からの主な変更

v0.2（Bash + digdag）系にユーザーはおらず移行ガイドは廃止した。設計判断の背景として要点のみ残す:

- **全面再実装**（Bash + digdag → Go 単一バイナリ）。維持される互換境界は (1) ディレクトリ規約（§3）、(2) プラグイン実行契約（env + リターンコード 0/3/6、§4）、(3) エビデンスディレクトリ規約（§4.7）
- **webhook 通知の廃止** → OTLP トレースエクスポートへ置換（§6）
- **dig 生成の廃止** → `stfw validate` の静的検証へ昇格。`stfw server` / digdag 系コマンドの廃止
- コマンド体系の整理（`scenario -i` → `new scenario` 等）
- secret の保存形式を openssl S/MIME → age へ変更（`stfw secret migrate` で一括変換、§9.2）
- `STFW_HOME` の廃止、bizdate の実在日付検証の追加、run_id の形式は互換維持（同一秒の連続実行時の採番時刻の繰り上げは v1 で追加。§5.2）

> 根拠: `README.md`

---

## 12. シナリオ reverse/scaffold 投影と往復（scenario reverse/scaffold）

`stfw new scenario`（対話・単一ノード生成）とは別に、tree（ディレクトリ構造）を
構造化 YAML (spec) + Markdown ドキュメントへ投影し（`reverse`）、spec からディレクトリ骨格を
再生成できる（`scaffold`）。方式は「**tree が真実の源**・spec は tree と可逆な媒体・doc は
tree からの読み取り専用の投影」。

### 12.1 コマンド契約

| コマンド | 方向 | 動作 |
|---|---|---|
| `stfw scenario reverse <name> [-o, --out-dir <dir>]` | tree → spec + doc | シナリオから spec (`<name>.yml`) と doc (`<name>.md`) を**セット生成**する。出力先ディレクトリは `-o`（既定: `docs/`）。ファイル名はシナリオ名固定・stdout は使わない |
| `stfw scenario scaffold <spec.yml> [--sync]` | spec → tree | spec からディレクトリ骨格（`metadata.yml` + `config/config.yml`）を生成（往復の入口）。`--sync` で spec との差分同期 |

- `<name>` は `scenario/{name}`。いずれもプロジェクトルート（`stfw.yml` のある dir）で実行する。
- `scenario scaffold` は新規シナリオを生成する。シナリオディレクトリが既に存在すると既定でエラーにし
  （誤上書き防止）、`--sync` 指定時のみ spec との差分同期を行う。差分同期の挙動は次のとおり
  （bizdate / process の各ディレクトリ単位）:

  | spec | disk | 挙動 |
  |---|---|---|
  | あり | なし | **追加** |
  | あり | あり | **維持**（`metadata.yml` / `config/config.yml` は spec で上書き、`data/`・`scripts/`・`expect/` 等の葉は温存） |
  | なし | あり | **削除**（実装済みの葉ごと。破壊的） |

  - `--sync` は既存シナリオを spec に合わせて更新する。spec に無い bizdate/process ディレクトリを
    実装済みの葉ごと削除する。削除対象は命名規約（`ParseBizdateDirName` / `ParseProcessDirName`）に
    合致するディレクトリのみで、規約外のファイル・ディレクトリ（README 等）には触れない。削除した
    ディレクトリは `removed: {path}` 行で標準出力に列挙する（`internal/repository/scaffoldprune.go`）。
- `doc` / `spec` の出力は決定論的（同一 tree → 同一バイト列）。`spec` の YAML は
  `gopkg.in/yaml.v3` の map マーシャルがキーを昇順で確定するため、`config` サブツリーの
  キー順も安定する。

### 12.2 往復の境界

| 対象 | 往復可否 |
|---|---|
| シナリオ名 | ✅ 往復可能（骨格） |
| 各業務日付の seq・bizdate 値・description・requirement_specifications | ✅ 往復可能（骨格） |
| 各プロセスの seq・group・type・description・requirement_specifications・`config/config.yml` の `stfw.process.{type}` サブツリー | ✅ 往復可能（骨格） |
| `data/**`・`scripts/**`・`expect/**`（CSV・実行可能ファイル・期待値）、secret、階層フック `plugins/**` | ❌ 往復対象外（人が書く葉） |

`scenario scaffold` は葉を空ディレクトリ・生成せずにとどめ、`metadata.yml` と
`config/config.yml` のみを生成する。`stfw new process` は逆にプラグインの `template/` を
展開する（scripts タイプの `scripts/100_1st_step` 等）ため、両者は棲み分ける
（`scenario scaffold` は往復用の骨格生成、`new process` は対話的な単一ノード生成）。

### 12.3 spec スキーマ（`scenario.spec.yml`）

```yaml
scenario: daily-balance                 # = scenario/{name}
description: |                          # scenario/metadata.yml の description
  日次残高バッチのシナリオテスト...
requirement_specifications:             # scenario/metadata.yml の requirement_specifications（任意）
  - SPEC-000
bizdates:
  - seq: "10"                           # ディレクトリ _{seq}_{bizdate} の seq
    bizdate: "20240101"                 # 8 桁 YYYYMMDD（NewBizdate で検証）
    description: Day1 ...
    processes:
      - seq: "10"                       # _{seq}_{group}_{type} の seq
        group: arrange                  # NewGroup で検証（"_" 禁止）
        type: clearPostgres             # プラグイン type（解決可否は validate で担保）
        description: 全行削除
        requirement_specifications:
          - SPEC-013-01
        config:                         # config/config.yml の stfw.process.{type} 配下
          host_group: db
          database: appdb
          tables: [transactions, accounts]
```

- **ディレクトリ名との対応**: bizdate dir = `_{seq}_{bizdate}`、process dir = `_{seq}_{group}_{type}`
  （`internal/domain/scenario/dirname.go` の `BizdateDirName` / `ProcessDirName` をそのまま使う）。
- **parallel の子プロセス（§4.14）**: `type: parallel` のプロセスエントリは、任意で `processes:`
  （ProcessSpec と同スキーマの子プロセスリスト）を持てる。`reverse` は子を含めて出力し、
  `scaffold` は子ディレクトリ（`metadata.yml` + `config/config.yml`）も生成・同期（`--sync` の
  追加/維持/削除）する。parallel 以外のプロセスに `processes:` を書くとエラー。子への入れ子
  （子の `processes:`）もエラー。
- **seq は文字列**。先頭ゼロ（`"010"`）を保持する `Seq` 値オブジェクトの規則（§3.2）に合わせるため、
  spec の `seq` は YAML 上も文字列として扱う（`yaml.v3` は数字に見える文字列を自動的にクォートする）。
  ゼロパディングは必須ではない（既存の `_10_` 慣例と同じく、無くてもよい）。
- **config が空/未指定**の場合、`scenario scaffold` は `stfw.process.{type}: {}` の空スタブを書く
  （プラグイン同梱の既定値での穴埋めはしない）。往復の決定性（spec の空 config → tree → spec' も
  空 config）を優先した設計判断で、プラグイン既定値を写す方式だと「未指定」と「プラグイン既定値と
  一致する値を指定」を区別できず spec ↔ spec' が一致しなくなるため採らなかった。
- `description` / `requirement_specifications` が空の階層は spec 側で `omitempty` により省略される。

### 12.4 doc（Markdown）フォーマット

シナリオ 1 つにつき Markdown 1 枚。`## 要求トレーサビリティ`（`requirement_specifications` を
全 process から集約。空なら節ごと省略）→ 業務日付ごとの `## {dir} — {description 先頭行}`
（process 一覧表 + process ごとの `### {dir}` 詳細節）の順で構成する。

process 一覧表・詳細節の「グループ」列は、ディレクトリ名 `_{seq}_{group}_{type}` の
**group 部をそのまま**表示する（作者が宣言した確定値であり推定を含まない）。aaca 規約
（GUIDE.md §2）で group をフェーズ名に揃えると、この列がそのままフェーズ表になる。設定
(`config/config.yml` の該当サブツリー) がある process のみ「- 設定:」の YAML コードブロックを持つ。

### 12.5 metadata.yml consumer

`metadata.yml` は `stfw new`（scenario/bizdate/process の scaffold）が空スタブ
（`description:` / `requirement_specifications:` とも空）を生成するのみで、v1.0 は
これまで読み取り側を持たなかった（生成専用）。`stfw scenario reverse` が
`internal/repository/metadata.go` の `ReadNodeMetadata` を介して読む最初の consumer になる
（ファイル不在・空値はゼロ値として許容し、既存の空スタブと後方互換）。

> 根拠: `internal/presentation/cli/scenario.go`, `internal/usecase/scaffold/scaffold.go`
> (`ScaffoldFromSpec`), `internal/usecase/scenariodoc/scenariodoc.go` (`Reverse`),
> `internal/repository/{metadata,processconfig,scenariospec,scenariodoc,scaffoldprune}.go`,
> `internal/gateway/mdwriter.go`, `internal/domain/scenario/docview.go`,
> `test/acceptance/testdata/script/{reverse_treeを入力する場合_specとdocを生成すること,scaffold_specを入力する場合_treeを生成すること,roundtrip_specを往復する場合_同一に戻ること}.txtar`
