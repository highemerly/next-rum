# 開発の進め方

## ブランチと PR

- **main へは直接コミット・push しない**。変更は必ずブランチを切り、PR → CI 緑 → squash マージで取り込む（依存更新を Renovate の PR で回すため、人の変更も同じ経路に揃える）。
- PR のタイトルは英語で、中身が分かるように付ける。squash のコミットメッセージにそのまま使われる。
- PR は自分に assign する（`gh pr create --assignee @me`）。Renovate の PR とマニフェストのリポジトリへのデプロイ PR も自動で assign される。どのリポジトリの PR も github.com/pulls の「Assigned to you」にまとまるので、見落とさない。
- 手元：[.githooks/pre-commit](../.githooks/pre-commit) が main 上のコミットを拒否する。clone ごとに1回有効化する。
  あわせてコミットの作者のメールを GitHub の noreply にする（公開リポジトリなので、ブランチのコミットの作者は PR の画面で誰でも見られる。
  squash のコミットは GitHub の設定のメールになるが、ブランチのコミットは手元の設定のまま残る）：
  ```bash
  git config core.hooksPath .githooks
  git config user.email 3039555+highemerly@users.noreply.github.com
  ```
- サーバー側：GitHub の ruleset（定義は [.github/rulesets/main.json](../.github/rulesets/main.json)）が main への push を拒否する。タグは ruleset の対象外なので、リリースのタグは手元から push できる。

### ruleset の中身と理由

| ルール | 設定 | 理由 |
|---|---|---|
| PR 必須 | 承認数 0 | 一人運用で、自分の PR は自分で承認できないため |
| アカウントに紐づかない作者のコミット | 追加の承認を求めない（`require_extra_approval_for_unattributed_changes: false`） | 省略すると true が入り、そうしたコミットを含む PR を自分では承認できず、マージできなくなるため |
| マージ方式 | squash のみ＋linear history | 「1 PR＝1 コミット」の履歴にする |
| 必須チェック | `ci-result` だけ | ジョブは差分で間引く（下の「CI」）ので、個別に必須にするとスキップされたジョブに結果が付かずマージできなくなる |
| 最新化の強制 | しない（strict=false） | Renovate の PR が複数並んだとき、1件マージするたびに全件を rebase・再 CI させないため |
| force push・削除 | 禁止 | |
| バイパス | なし（管理者も対象） | |

ruleset を変えたら JSON を直して反映する（作成時は POST、以降は `gh api repos/highemerly/next-rum/rulesets` で id を引いて PUT）：
```bash
gh api -X POST repos/highemerly/next-rum/rulesets --input .github/rulesets/main.json
gh api -X PUT repos/highemerly/next-rum/rulesets/<id> --input .github/rulesets/main.json
```

### リポジトリの設定

| 設定 | 値 | 理由 |
|---|---|---|
| マージ方式 | squash だけ有効 | ruleset と揃える（ほかの方式のボタンを出さない） |
| squash のコミット | タイトル＝PR タイトル、本文は空 | ブランチ上の途中のコミットメッセージを main に持ち込まない |
| マージ後のブランチ | 自動で削除 | |
| auto-merge | 有効 | Renovate の PR などを、CI が緑になったら取り込めるように |

```bash
gh api -X PATCH repos/highemerly/next-rum \
  -F allow_merge_commit=false -F allow_rebase_merge=false -F allow_squash_merge=true \
  -F allow_auto_merge=true -F delete_branch_on_merge=true \
  -f squash_merge_commit_title=PR_TITLE -f squash_merge_commit_message=BLANK
```

## 依存更新（Renovate）

依存は Renovate（GitHub App）が出す PR で上げる。設定は [.github/renovate.json5](../.github/renovate.json5)（各ルールの理由はコメント参照）。

- **毎週月曜・木曜の 9時前（JST）** にまとめて PR が来る（Go の間接依存の一括更新は月曜のみ）。PR は自分に assign される。
- **マイナー・パッチ・digest は CI（`ci-result`）が緑なら自動でマージされる。** 除くのは、Go のマイナー（1.27 → 1.28）、0.x の `client_model`・`prometheus/common`（common は間接依存なので、
  それを含む Go indirect dependencies の PR も）、lockfile の一括更新、タグ時にしか動かないワークフロー（docker-build.yml・tag-release.yml）。
  PR に1つでも除外の更新が入っていれば手でマージする。自動でマージされる PR は assign されない（「Assigned to you」に残るのは手で見るものだけ）。
- 自動でマージされても main に入るだけ。本番へはリリース（タグ）とデプロイの PR のマージを経る。
- **メジャー更新**は PR が自動では来ず、Issue「Dependency Dashboard」の Pending Approval に並ぶ（コード側の対応が要るため）。
- 1つの PR にまとまるもの：
  - **Go**：go.mod の `go` ディレクティブ・Dockerfile の `golang:X.Y.Z`・`.tool-versions`（CI の setup-go は go.mod を読むので、揃えないと CI とイメージで版がずれる）
  - **Go indirect dependencies**：go.mod の `// indirect`（`golang.org/x/sys` など。gomod は lockFileMaintenance に対応していないので、その代わり）
  - **Lock file maintenance**（週1）：`e2e/browser/package-lock.json` の作り直し（Playwright の間接依存）
- Go モジュールと npm は公開から3日待ってから PR になる（乗っ取られて公開された版は数日以内に取り下げられることが多いため）。
- ベースイメージ（`golang`・`distroless`）と Dockerfile の syntax は digest で固定。中身の更新は digest 更新の PR として来る。
- **Debian のリリース（`static-debian12` → `13`）は Renovate が提案しない**（イメージ名が変わるため）。distroless のサポート状況を見て手で上げる。
- 対象外：`deploy/cloudflare-worker`（lockfile も CI も無く、wrangler で手でデプロイしている）と `assets/web-vitals.js`・`assets/web-vitals.attribution.js`（手で同梱している。npm の web-vitals の `dist/` から、同じ版の2つを揃えて入れる）。上げるときは手で。

### PR が来たら

自動でマージされなかったもの（assign されて残っているもの）を見る。

1. CI（`ci-result`）が緑か見る。赤なら ruleset でマージできない。go.mod と Go のソースの変更は checks と e2e が両方走り、Dockerfile だけの変更は e2e だけが走る。
2. PR 本文の変更履歴（Renovate が載せる）を読む。go.mod / go.sum の差分で、実際に入る版が変わっているかを見る（`go mod tidy` で間接依存も動くことがある）。
3. 種類に応じて確認を足す。CI が見ているのは gofmt・`go vet`・unit テスト（`go test -race`）と、本番イメージを本番と同じ設定・権限で起動しての API スモーク（`e2e/smoke.sh`：配信物・CORS・`/collect` から `/metrics` のテキスト出力まで）：

   | 種類 | 例 | マージ前の確認 |
   |---|---|---|
   | メトリクス | `prometheus/client_golang`・`prometheus/common`・`client_model` | client_golang は、e2e が `/metrics` のテキスト出力で主な系列の名前・ラベル・値を見ているので、緑ならマージ（自動）。client_model・common は 0.x で、マイナーでも出力（名前のエスケープ・Content-Type の交渉）を変え得るのに Renovate はメジャー扱いしない。e2e が見ていない系列もあるので手動で変更履歴を読む（common を含む Go indirect dependencies の PR も手動になる） |
   | Go の版 | Go グループ | パッチと digest は自動。マイナー（1.27 → 1.28）は手動で、リリースノートで net/http の挙動の変更を見る |
   | ベースイメージ | `distroless` の digest | e2e が本番と同じ権限（非 root・読み取り専用のルート）で起動して確かめるので、緑ならマージ（自動） |
   | テスト用イメージ | compose.yaml の `python`（偽の Loki） | 本番には入らない。e2e が緑ならマージ（自動。lockfile の一括更新は手動） |
   | テストの道具 | `@playwright/test`・e2e.yml の Node（setup-node の `node-version`） | 本番には入らない。e2e が緑ならマージ（自動。lockfile の一括更新は手動） |
   | リンクされているが使っていないもの | `prometheus/procfs`・`golang.org/x/sys`（プロセスや Go ランタイムのメトリクスは登録していない） | CI 緑ならマージ（自動） |
   | タグ時にしか動かない Actions | docker/login-action・docker/metadata-action・peter-evans/create-pull-request | 手動。PR の CI では実行されない。マージ後、次のリリースの docker-build.yml で初めて動く |
4. squash マージする。**CI の構成（ワークフロー・e2e）を変えた PR のあとは、開いている Renovate の PR を Dashboard の「rebase all open PRs」で rebase し、新しい CI を通してからマージする**（ruleset は main への追従を求めていないので、古い CI の結果のままでもマージできてしまう）。
5. 手元で取り込む（自動でマージされたものも、作業を始める前に）：
   ```bash
   git switch main && git pull
   go mod download
   ```
   `.tool-versions` の golang が上がったときは `asdf install` も行う。

### 承認待ち（メジャー）の片付け方

- 着手するときに Dashboard のチェックを入れる → PR が作られる。一度に多く承認せず1つずつ。
- CI が落ちたら、その Renovate のブランチ（`renovate/...`）に直接コミットを足して直す。人のコミットが入ったブランチは Renovate が以後書き換えない。

### その他

- 今は要らない更新：PR を閉じる（その版は作り直されない。次の版が出れば再び PR になる）。恒久的に止めるなら renovate.json5 にルールを足す。
- 脆弱性の修正：Dependabot alerts を有効にしてあり（Dependabot 自身の PR は無効のまま）、Renovate がスケジュールと公開からの3日待ちを待たずに PR を作る（題名の末尾に `[SECURITY]`）。自動マージの対象かどうかは通常と同じ。**マージしても本番には入らないので、マージしたらパッチ版をリリースする**。
- その他の急ぐ更新：Dashboard の Awaiting Schedule でチェックを入れると、スケジュールを待たずに PR が作られる。
- 手元で `go get -u` はしない（Renovate の PR とぶつかる）。依存の追加はブランチを切って PR で。
- 設定を変えたら検証する（ファイルを引数に渡すとグローバル設定として検証されるので、引数なしで）：
  ```bash
  npx -p renovate renovate-config-validator --strict
  # どの PR に分かれるかの模擬実行（未コミットの設定も読ませる）
  GITHUB_COM_TOKEN=$(gh auth token) RENOVATE_CONFIG_FILE=.github/renovate.json5 \
    npx -p renovate renovate --platform=local --dry-run=lookup
  ```

## CI

### ワークフロー

| ファイル | いつ | 何を |
|---|---|---|
| [ci.yml](../.github/workflows/ci.yml) | main 以外のブランチへの push | 差分を見て、下の2つのうち必要なものだけ呼ぶ。結果は `ci-result` にまとめる |
| [checks.yml](../.github/workflows/checks.yml) | ci.yml とタグから呼ばれる | gofmt / go vet / `go test -race` |
| [e2e.yml](../.github/workflows/e2e.yml) | ci.yml とタグから呼ばれる | 本番イメージを [compose.yaml](../compose.yaml) で起動し、API スモーク（[e2e/smoke.sh](../e2e/smoke.sh)）とブラウザでの確認（[e2e/browser](../e2e/browser)）を回す。ブランチではビルド（push しない）から、タグでは push 済みのイメージで |
| [docker-build.yml](../.github/workflows/docker-build.yml) | `v*` タグ | checks とイメージのビルド・push を並走させ、push したイメージで e2e を回し、全部緑ならマニフェストのリポジトリへ PR（README「Release / deploy」） |

ジョブの定義は checks.yml・e2e.yml の1か所に置き、ブランチ用とタグ用の両方から呼ぶ。

main への push では CI を回さない。マージ前に同じ中身をブランチで通しているので、main でも回すとほぼ二重実行になる（しかも続けてマージすると、concurrency のキャンセルで途中の実行が捨てられる）。

### ブランチでは差分が影響しうるジョブだけ回す

[.github/scripts/ci-targets.sh](../.github/scripts/ci-targets.sh) が main との merge-base からの差分ファイルを見て決める。手元でも `.github/scripts/ci-targets.sh` で試せる（標準出力に出る）。

| 変更したファイル | checks | e2e |
|---|---|---|
| Go のソース・go.mod / go.sum・assets・ci.yml・ci-targets.sh | 回す | 回す |
| checks.yml | 回す | |
| Dockerfile・`.dockerignore`・compose.yaml・`e2e/`・e2e.yml | | 回す |
| ドキュメント・`.claude/`・`.githooks/`・ruleset・Renovate の設定・リリースノートの分類（`.github/release.yml`）・`.gitignore`・`.tool-versions` | | |
| `deploy/` のその他・`testdata/`（手で反映するもの・手元の動作確認用） | | |
| docker-build.yml（タグでしか動かず、ブランチでは確かめようがない） | | |
| 上のどれにも当たらないもの | 回す | 回す |

新しい種類のファイルを足したら、この表とスクリプトを見直す。一覧に無いものは全部回るので、漏れても検査が抜けることはない（遅くなるだけ）。

タグ（リリース）ではブランチで省いた検査も全部回り、全部緑のときだけマニフェストのリポジトリへ PR が出る。

### 必須チェックは `ci-result` の1つだけ

ジョブを個別に必須にすると、差分でスキップされたジョブに結果が付かず、PR がマージできなくなる。`ci-result` は全ジョブを `needs` に持ち、成功とスキップは通し、失敗とキャンセルは落とす。

必須でないチェックは auto-merge も ruleset も待たない。マージ前に見たい検査は全部 `ci-result` の `needs` に入れる。

### E2E スモーク

本番イメージを [compose.yaml](../compose.yaml) で、本番のマニフェストと同じ環境変数・設定ファイル（`assets/rum-config.json`＝本番の ConfigMap と同じ中身）・権限（非 root・読み取り専用のルート・capabilities なし）で起動し、[e2e/smoke.sh](../e2e/smoke.sh) が curl で叩く。

- 見ているもの：`/healthz`、配信物（beacon.js・web-vitals.js・web-vitals.attribution.js・rum-config.json の中身・Content-Type・CORS・Cache-Control）、`/collect` の CORS、`/collect` に送ったイベントが `/metrics` のテキスト出力に出ること（主な系列の名前・ラベル・値）と、Loki へ push されること（ストリームのラベル・タイムスタンプ・本文の JSON。path が無いこと）、`Sec-GPC: 1` 付きの送りが（gpc_counts の無いサービスでは）どのカウンタにも Loki にも入らないこと。
- Loki は compose 内の偽サーバー（[e2e/fake-loki/server.py](../e2e/fake-loki/server.py)。標準ライブラリだけ）に置き換えている。受けた push を記録するだけで、判定は smoke.sh が行う。本番のコードは変えておらず、`LOKI_URL` を向けているだけ。
- コレクタは Loki へ5秒ごとにまとめて送る。それを待たずに確かめるため、smoke.sh は最後にコレクタを止める（本番の rollout と同じ SIGTERM。止まる前に溜まったログを送り切る）。rollout でログを落とさないことも、これで見ている。
- 送るものは beacon.js が実際に送るものと同じ形にしている（`sendBeacon` に text/plain の Blob、`Origin` 付き、読み込み時は配列・離脱時の1件はオブジェクト）。beacon.js の送り方を変えたら smoke.sh も合わせる。
- ブラウザでの確認は [e2e/browser](../e2e/browser/tests/beacon.spec.ts)（Playwright・Chromium）。計測対象のサイトに `<script async src=".../beacon.js">` を1行入れたページを作り、beacon.js・rum-config.json・web-vitals.js が 200 で読めること、未捕捉の JS 例外と CSP 違反が無いこと（サイト側の CSP はコレクタのオリジンだけを許す厳しいもの）、読み込み時のビーコンが `/collect` に届くこと、SPA の画面遷移（`history.pushState` など）で `soft_navigation` が送られること、ブラウザから出る項目が features と GPC に従っていること（有効にしていない信号を送らない、GPC のブラウザは gpc_counts が無ければ何も送らず、あれば許した項目だけを送る、パスとページの開き方を送らない、再読み込みでは参照元を送らない）を見る。コレクタ側での記録の検証は smoke.sh と unit テストに任せる。
  - features は、コレクタが配る rum-config.json をテストの中で差し替えて切り替える（コレクタの設定は変えない）。GPC は `navigator.globalPrivacyControl` を差し替えて再現する。タブが隠れたことは、ヘッドレスでは実際には起きないので `visibilityState` を差し替えて `visibilitychange` を出す。
  - ページは Playwright が route で返す（サーバーは要らない）。そのページは Chrome の Local Network Access で公開サイト扱いになり、127.0.0.1 のコレクタへの通信を止められるので、テストでは `local-network-access` の許可を与えている（本番は公開サイトから公開の rum.piyo.me を読むので当たらない）。
  - ブラウザのビーコンも smoke.sh が差で見ているカウンタに数えられるので、smoke.sh の後に、コレクタを起こし直してから回す。
- 画面操作やリトライは入れない。起動待ちだけは、distroless にシェルが無くコンテナ内の healthcheck が書けないので、外から `/healthz` を curl で待つ。

手元で回す（ポート 18480 が塞がっていれば `E2E_PORT` で変える）：

```bash
docker compose up -d --build
curl -fsS --retry 30 --retry-all-errors --retry-delay 1 -o /dev/null http://127.0.0.1:18480/healthz
bash e2e/smoke.sh

# ブラウザ（初回だけ npm ci と playwright install）
docker compose start collector
curl -fsS --retry 30 --retry-all-errors --retry-delay 1 -o /dev/null http://127.0.0.1:18480/healthz
(cd e2e/browser && npm ci && npx playwright install --only-shell chromium && npx playwright test)

docker compose down
```

smoke.sh は最後にコレクタを止めるので、もう一度流すときは `docker compose up -d` から。カウンタは実行前後の差で、Loki はその実行で送った path で見るので、偽の Loki に前の実行の記録が残っていてもよい。

## リリース

変更は PR で main に入れておき、Actions の **Tag a release**（[tag-release.yml](../.github/workflows/tag-release.yml)）を main で手で実行する。
前回のタグから版を上げて main の先頭にタグを打ち、[docker-build.yml](../.github/workflows/docker-build.yml) を呼ぶ。

| 上げ方 | いつ |
|---|---|
| patch | 修正と依存の更新だけ |
| minor | 新しい機能がある（利用者・運用者から見て、できることが増えた） |
| major | 互換性を崩す（beacon.js の送る形・設定ファイルの形・メトリクスの名前やラベルを変えた） |

- 前回のタグから変更が無ければ、何もせずに赤で止まる。
- 手元でタグを打って push しても同じことが起きる（タグは ruleset の対象外）：
  ```bash
  git switch main && git pull && git tag v0.1.6 && git push origin v0.1.6
  ```
- tag-release.yml は docker-build.yml を直接呼ぶ。GITHUB_TOKEN で push したタグでは docker-build.yml の `on: push` が起動しないため（二重にも走らない）。
- 作り直しは、失敗した実行を Actions の画面で Re-run する。

タグで起きること（検査・イメージの push・GitHub Release・マニフェストのリポジトリへの PR）は [README の Release / deploy](../README.md#release--deploy) を参照。

### GitHub Release とリリースノート

全部の検査が緑のときだけ、タグごと（パッチも含む）に GitHub Release を作る。Release がある版＝デプロイしてよい版。
ノートは GitHub の自動生成（前回のタグからマージされた PR の一覧と Full Changelog・英語）。分類は
[.github/release.yml](../.github/release.yml) で、Renovate の PR（`dependencies` ラベル）を `Dependencies` に、
それ以外を `Changes` に分ける。同じノートをデプロイの PR 本文にも使う（ラベル `app-update`・オーナーに assign）。

- **前回のタグを明示している**（`previous_tag_name`）。省くと GitHub は前回の「Release」を起点にするので、
  Release を作っていない範囲（v0.1.5 まで）があると起点がずれる
- v0.1.5 までの Release は無い（作り直さない）

### うまくいかないとき

- **デプロイの PR が出ない**: `create-k8s-pr` のログを見る。マニフェストの `image:` の行が書き換わらなかった
  （マニフェストの書式が変わった）ときは、わざと赤で止めている。検査が赤なら、そもそも `release` と
  `create-k8s-pr` は動かない
