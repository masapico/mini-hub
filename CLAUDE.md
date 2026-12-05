# CLAUDE.md

`minihub` は組織内イントラネット向けのプライベート・メッセージングハブ（単一Goサービス＋埋め込みWeb UI＋組み込みSQLite）。最優先の設計目標は**運用の簡潔さ**：外部DBサーバーを使わず、`minihub backup` やデータディレクトリのコピーでバックアップできること。想定規模は最大500ユーザー／500 WebSocket接続、Core i5・16 GB RAM・SSD程度のマシン。

## コマンド

```sh
go build -o minihub ./cmd/minihub   # ビルド（Goバージョンは go.mod を参照）
go test ./...                       # 変更後は必ず実行
go vet ./...                        # 変更後は必ず実行
go test -race ./...                 # 並行処理に関わる変更で実行（CGOとCコンパイラーが必要）
node --test tests/urls.test.mjs     # URL生成・ログイン戻り先（追加ライブラリ不要）
node --test tests/ai-canvas.test.mjs # AIキャンバスの送信会話（追加ライブラリ不要）
node --test tests/id-validation.test.mjs # 管理画面のID入力チェック（追加ライブラリ不要）
go run ./cmd/minihub oidc-client-secret  # OpenID Connectクライアントのシークレットとハッシュを生成
```

ブラウザ検証（`tests/*.cjs`／`*.mjs`、Playwright＋Chromium系ブラウザ）、AI連携テスト、README画像の再撮影の手順は [tests/README.md](tests/README.md) を参照。UIを変更したら該当するブラウザ検証を実行する。

## 必要に応じて読む資料

- [README.md](README.md) — ビルド・設定・起動手順
- [DESIGN.md](DESIGN.md) — 設計理由、保存形式、認可・並行処理の保証。保存形式や並行処理に触れる前に読む
- [docs/README.md](docs/README.md) — アーキテクチャ、[データモデル](docs/data-model.md)、[API](docs/api.md)、処理フロー
- [tests/README.md](tests/README.md) — SQLite・ブラウザ・負荷の検証手順

## コードの配置

| パス | 責務 |
| --- | --- |
| `cmd/minihub/` | 起動、設定適用、停止・保存期間による削除・無停止バックアップコマンド |
| `internal/domain/` | 永続データと業務モデル |
| `internal/service/` | 認可と業務ルール、AI通信、Webhook処理 |
| `internal/storage/` | `Storage` 契約とSQLite実装（`sqlitestore/`、`backend/`） |
| `internal/httpapi/` | HTTP API、Webhookエンドポイント、リクエスト検証 |
| `internal/realtime/` | WebSocket接続とイベント配信 |
| `internal/auth/`、`internal/bootstrap/`、`internal/config/` | 認証、初期管理者、設定 |
| `internal/oidcop/` | OpenID Provider（`zitadel/oidc` の `op.Storage` 実装、ログイン画面との接続、アプリメニュー） |
| `web/` | 埋め込みWeb UI（HTML/CSS/JS＋同梱Bootstrap、ビルド工程なし）。チャット `index.html`、管理画面 `admin.html`（`/admin`）、共有のチャンネル管理 `js/channel-management.js` |
| `tests/` | ブラウザ検証スクリプトと検証手順 |

主な機能：チャンネル（公開／非公開）・グループ・スレッド・リアクション・メンション・アンケート・予定調整、Incoming Webhook（Slack互換・スレッド返信・トークン認証・レート制限）、AIメンション（`@ai:`）と個人用AIキャンバス（OpenAI互換API／ローカルLLM）、投稿の取り消し・復元、チャンネルのアーカイブ、停止中の保存期間による物理削除、OpenID Provider（`auth.mode: "provider"`、同じホストの業務アプリへのSSOと「アプリ」メニュー）、別ページの管理画面 `/admin`。

## 守るべき制約

### アーキテクチャ

- バックエンドは単一のGoサービスのまま保つ。分割や外部DB導入は明示的な設計判断なしに行わない。
- 永続データへのアクセスは必ず `Storage` 抽象化を経由する。`service` などの業務ロジックにSQLを書かない。
- 履歴と既読状態はSQLiteの行として保存し、索引で引く。全履歴をメモリに読み込まない。
- 依存追加より Go 標準ライブラリを優先する。抽象化のための抽象化はしない。
- エラーは明示的に返す。ファイルシステムのエラーを握りつぶさない。

### 保存形式と後方互換性

- **IMPORTANT:** DBファイル名 `minuhub.db`（`internal/storage/backend/backend.go` の `DBName`）は既存データとの互換のための名前。typoに見えても変更しない。
- データディレクトリ構成：`minuhub.db`（WAL）、`-wal`／`-shm`、`storage.json`（保存方式 `"sqlite"` のマーカー）、`.minihub.lock`（プロセスロック）。
- リアクションキーは `ack`、`done`、`eyes`、`thanks`。`eyes` はUI上「確認中」（砂時計）だが、キー名を変えるには永続データの移行が必要。
- 起動時にメタデータを検証し、スキーマを最新へ適用する。DB破損時は黙って続行せず明確に失敗させる。
- 永続化形式・配置・並行処理の保証を変えるときは、後方互換性を検討し、理由と影響を [DESIGN.md](DESIGN.md) に書く。永続化する構造はバージョンを付けられる形にする。

### メッセージと既読

- メッセージは128ビット暗号学的乱数の16進 `id` と、チャンネル内で単調増加する `seq` を持つ。並び順・ページング・未読計算には `seq` を使う。
- メッセージの永続化は追記専用を優先する。
- 既読はメッセージ×ユーザーで記録せず、ユーザー×チャンネルの `lastReadSeq` で持つ。スレッドの既読はチャンネルとは別に持つ。
- 既読位置は単調に前進させ、古いクライアントからの後退を拒否する。
- 返信と物理削除で欠番が出るため、未読件数を `seq` の差で計算しない。

### 並行処理

- SQLiteの書き込み接続はDB全体で1つ、トランザクションは短く保つ。チャンネルへの書き込みは直列化する。
- `seq` の採番とメッセージのコミットは同一トランザクションで行う。採番の到達位置はカウンターテーブルに永続化し、物理削除後も `seq` を再利用しない。
- データディレクトリのプロセスロック（`.minihub.lock`）を維持する。WALのためローカルディスク前提。

### リアルタイム

- 処理順は必ず「永続化 → メモリ内の状態・索引の更新 → WebSocketで軽量イベント配信」。
- イベントには識別子と `seq` だけを載せ、履歴を複製しない。クライアントは取り逃した分をHTTP APIから取得する。

### API・セキュリティ

- APIは小さく予測しやすく保つ（`/api/users`、`/api/groups`、`/api/channels`、`/api/channels/{id}/messages`、`/api/channels/{id}/read`、`/api/realtime` など）。
- 非公開チャンネルの読み書きはリクエストごとにサーバー側で認可する。UIでの非表示に頼らない。
- IDを検証し、ユーザー入力がファイルシステムパスにならないようにする。メッセージ長とリクエストサイズを制限する。
- 表示するメッセージ内容はエスケープ・サニタイズする（XSS対策）。
- ファイル添付はAIメンション宛てのみ。サーバーにファイルを保存せず、OpenAI互換リクエストのBase64送信時にメモリ上で処理して即時破棄する。
- 認証方式は業務ロジックから分離する（ローカル認証、リバースプロキシ／SSO、AD連携などに差し替え可能に）。OpenID Providerは `internal/oidcop` に閉じ、`service` に依存させない。
- OpenID Providerはプロトコル処理を手書きせず `zitadel/oidc` の `op` に任せる。PKCE `S256` 必須、`redirect_uri` 完全一致、認可コード1回限り60秒、リフレッシュトークンなし、`sub` はユーザーID。`email` は任意項目で、どの機能も依存させない。
- 重要な管理操作はログに残す。秘密情報・認証情報・メッセージ本文はログに出さない（チャンネルID・ユーザーIDは可）。

## テストで確認すべき保証

変更内容に応じて、以下をテストで担保する：

- 公開・非公開チャンネルの認可、参加・退出
- 並行投稿時の `seq` 割り当て、既読位置の単調性、未読件数
- 追記・再起動・クラッシュ復旧、プロセスロック、バックアップからの復元、メタデータのアトミックな更新
- WebSocket再接続と接続中に取り逃したメッセージの取得
- 保存期間による削除：基準日の境界、スレッドと関連レコード、未読件数、再起動・復旧、バックアップからの復元、`seq` の非再利用

## ドキュメントとコミット

- ドキュメント（日本語）は変更後の仕様だけを書く。作業日付や会話の経緯は書かず、設定名・パス・コマンドを実装と一致させる。
- 実際の設定（`minihub.json` など。サンプルは `minihub.sample.json`）、`data/`、認証情報、ビルドした実行ファイルはコミットしない。
- コミットメッセージは `feat: ...`／`fix: ...` などの Conventional Commits 形式に合わせる。
