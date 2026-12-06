# データモデル

[設計図の目次](README.md) / [アーキテクチャ](architecture.md) / [処理フロー](workflows.md)

## 論理ER図

```mermaid
erDiagram
    USER {
        string id PK
        string name
        string email
        string role
        bool enabled
        json groups
    }
    GROUP {
        string id PK
        string name
        string kind
    }
    CHANNEL {
        string id PK
        string type
        json members
        json groups
        json managers
        datetime archivedAt
    }
    MESSAGE {
        string channelId PK
        int64 seq PK
        string id UK
        string userId
        datetime ts
        int64 threadRootSeq
        string text
        json attachments
        json ai
        json webhook
    }
    READ_STATE {
        string userId PK
        string channelId PK
        int64 threadRootSeq PK
        int64 lastReadSeq
    }
    REACTION {
        string channelId
        int64 messageSeq
        string userId
        string key
        bool active
    }
    POLL {
        string id PK
        string channelId
        string status
        int64 announcementSeq
    }
    POLL_RESPONSE {
        string pollId
        int64 seq
        string userId
        json optionIds
    }
    SCHEDULE {
        string id PK
        string channelId
        string status
        int64 announcementSeq
    }
    SCHEDULE_RESPONSE {
        string scheduleId
        int64 seq
        string userId
        string choices
    }
    WITHDRAWAL {
        string kind PK
        string channelId PK
        string targetId PK
        string events
    }
    AI_ACCOUNT {
        string id PK
        string name
        string model
        json groups
        json parameters
    }
    WEBHOOK {
        string id PK
        string channelId
        string name
        string tokenHash
        bool enabled
    }

    USER }o--o{ GROUP : "所属"
    USER }o--o{ CHANNEL : "直接参加・管理"
    GROUP }o--o{ CHANNEL : "割当"
    CHANNEL ||--o{ MESSAGE : "保持"
    USER ||--o{ MESSAGE : "投稿"
    WEBHOOK ||--o{ MESSAGE : "外部自動投稿"
    AI_ACCOUNT ||--o{ MESSAGE : "AI回答"
    MESSAGE ||--o{ MESSAGE : "起点と返信"
    USER ||--o{ READ_STATE : "既読位置"
    CHANNEL ||--o{ READ_STATE : "対象"
    CHANNEL ||--o{ WEBHOOK : "送信先"
    MESSAGE ||--o{ REACTION : "反応"
    CHANNEL ||--o{ POLL : "公開先"
    POLL ||--o{ POLL_RESPONSE : "回答履歴"
    CHANNEL ||--o{ SCHEDULE : "公開先"
    SCHEDULE ||--o{ SCHEDULE_RESPONSE : "回答履歴"
    CHANNEL ||--o{ WITHDRAWAL : "取消記録"
```

これは**概念上の関係**です。`User.Groups` がグループ所属の正本で、チャンネルの直接参加者・割当グループ・管理者は `Channel` の配列にあります。独立した所属レコードを両方式で保存するわけではありません。グループ所属者とチャンネル割当グループから実効メンバーを判定します。公開チャンネルの閲覧は非参加者にも許可されますが、投稿は参加が必要です。非公開チャンネルは実効メンバーのみ閲覧・投稿できます。

メッセージの `seq` はチャンネル内で単調増加し、返信も同じ連番を使います。`threadRootSeq=0` は本流、正の値は起点メッセージの連番です。人間による投稿、Incoming Webhook による外部通知、AI による自動回答はいずれも共通の `MESSAGE` レコードとして連番採番・永続化されます。既読位置はユーザー×チャンネルと、閲覧したスレッドごとに保持し、後戻りさせません。`POLL` と `SCHEDULE` は告知メッセージへの参照を持ちます。`WITHDRAWAL` はメッセージ・投票・予定調整の取消と復元の履歴で、元データの物理削除ではありません。

## SQLiteの物理ER図

```mermaid
erDiagram
    users {
        text id PK
        json data
    }
    groups {
        text id PK
        json data
    }
    channels {
        text id PK
        json data
    }
    sessions {
        text id PK
        json data
    }
    oidc_keys {
        text id PK
        json data
    }
    oidc_clients {
        text id PK
        json data
    }
    schedules {
        text id PK
        json data
    }
    polls {
        text id PK
        json data
    }
    ai_accounts {
        text id PK
        json data
    }
    ai_daily_usage {
        text user_id PK
        text date PK
        int count
    }
    webhooks {
        text id PK
        text channel_id
        text token_hash UK
        json data
    }
    counters {
        text kind PK
        text id PK
        int last_seq
    }
    messages {
        text channel_id PK
        int seq PK
        text id UK
        text ts
        int ts_ns
        text user_id
        text text
        int root
        text mention_ids
        text schedule_id
        text schedule_event
        text poll_id
        text ai
        text attachments
        text webhook
    }
    mention_refs {
        text message_id PK
        text kind PK
        text target PK
    }
    mention_reads {
        text user_id PK
        text message_id PK
        text read_at
    }
    read_state {
        text user_id PK
        text channel_id PK
        int root PK
        int last_seq
    }
    reaction_events {
        int event_id PK
        text channel_id
        int seq
        text user_id
        text key
        int active
        text ts
        int version
    }
    reactions {
        text channel_id PK
        int seq PK
        text key PK
        text user_id PK
        int active
    }
    response_events {
        text schedule_id PK
        int seq PK
        text user_id
        json data
    }
    poll_response_events {
        text poll_id PK
        int seq PK
        text user_id
        json data
    }
    withdrawals {
        text kind PK
        text channel_id PK
        text target_id PK
        json data
    }
    migration_complete {
        int id PK
        text manifest
    }

    channels ||--o{ messages : "channel_id"
    channels ||--o{ webhooks : "channel_id"
    messages ||--o{ mention_refs : "message_id FK"
    messages ||--o{ reaction_events : "channel_id seq"
    messages ||--o{ reactions : "channel_id seq"
    users ||--o{ read_state : "user_id"
    channels ||--o{ read_state : "channel_id"
    schedules ||--o{ response_events : "schedule_id"
    polls ||--o{ poll_response_events : "poll_id"
    channels ||--o{ withdrawals : "channel_id"
```

図の線は参照関係を示します。DB制約として宣言された外部キーは `mention_refs.message_id → messages.id` です。その他の参照はサービス層とストレージ処理で検証し、SQLの外部キー制約を示すものではありません。`users`・`groups`・`channels`・`sessions`・`schedules`・`polls`・`ai_accounts`・`webhooks`・`oidc_keys`・`oidc_clients` はバージョン付きJSONを1件ずつ保持します。`user_groups`、`channel_members`、`channel_groups`、`channel_managers`、`ai_account_groups` はそのJSONから作る**ビュー**であり、別の保存テーブルではありません。

`messages` は `(channel_id, seq)` が主キーで `id` は全体で一意です。`messages` にはスレッド・時刻・投稿者・投票の索引があります。`counters` は採番の正本で、将来履歴を消しても連番を再利用しないための表です。`reaction_events` と回答イベント表は履歴、`reactions` はリアクションの現在状態を持ちます。SQLiteスキーマは現行の `PRAGMA user_version=10` です。

## 保存構成（SQLite）

永続化は組み込みSQLite（`dataDir/minuhub.db`）に一本化されています。`storage.json` に `"sqlite"` を記録し、`.minihub.lock` でプロセス排他制御を行います。メッセージ、既読状態、リアクション、アンケート、予定調整、AIアカウント設定、Incoming Webhook設定、OpenID Providerの署名鍵の全データがSQLiteのリレーショナルテーブルに保持されます。

## ユーザー・グループ・セッションの任意項目

- **`users.data.email`**（任意）: メールアドレス。持たない利用者は省略します。OpenID Providerの `email` クレームに使い、一意性は求めません。
- **`groups.data.kind`**（任意）: 省略は所属グループ、`"role"` は役割グループ（管理画面の「アプリ権限」のロール）。役割グループはチャンネル割当とメンションの対象外です。
- **`groups.data.groups`**（任意・役割グループのみ）: 役割を割り当てる所属グループのID。そのメンバーは個別に追加しなくても役割を持ち、OpenID Providerのログイン可否と `groups` クレームに反映されます。割り当ては1段のみです。
- **`sessions.data.createdAt`**（任意）: ログイン時刻。OpenID Providerの `auth_time`、`prompt=login`、`max_age` の判定に使います。省略された既存セッションは有効期限から推定します。

いずれも省略可能なJSON項目のため、既存データの移行は不要です。

## OpenID Providerの署名鍵（`oidc_keys`）

スキーマv9で追加したテーブルで、1行が1つの署名鍵です。`id` は鍵ID（`kid`）、`data` は次のJSONです。

```json
{"version":1,"id":"<kid>","alg":"ES256","privateKeyPkcs8":"<Base64>","createdAt":"<RFC3339日時>"}
```

引退した鍵は `retiredAt` を持ち、引退後24時間はJWKSに残ります。秘密鍵を含むため、DBとそのバックアップは機密情報として扱います。

## OpenID Providerの連携アプリ（`oidc_clients`）

スキーマv10で追加したテーブルで、1行が管理画面で登録した1つの連携アプリ（RP）です。`id` はクライアントID、`data` は次のJSONです。

```json
{"version":1,"id":"hrns","name":"人事システム","description":"…","secretHash":"$2a$10$…","redirectUris":["https://portal.intra.example.co.jp/hrns/auth/callback"],"postLogoutRedirectUris":["https://portal.intra.example.co.jp/hrns/"],"launchUrl":"/hrns/","allowedGroups":["hrns-admin"],"enabled":true,"createdBy":"admin","createdAt":"<RFC3339日時>","updatedAt":"<RFC3339日時>"}
```

`secretHash` はクライアントシークレットのbcryptハッシュで、APIの応答には含めません。`description`、`postLogoutRedirectUris`、`launchUrl`、`allowedGroups` は省略可能です。`enabled` が `false` の連携アプリは、ログイン・トークン・ユーザー情報の要求をすべて拒否し、「アプリ」メニューにも出ません。

メッセージの添付ファイルメタデータ（`messages.attachments` 列）には、ファイルID・ファイル名・サイズのみがJSON配列として保存され、サーバーホスト内には実体ファイルは保持されません。

## AIアカウントと外部連携（Incoming Webhook）

- **AIアカウント設定**: 組み込みSQLiteのスキーマv6（`ai_accounts`テーブル）にJSONデータとして永続化され、設定されたグループ情報は`ai_account_groups`ビューで展開されます。利用制限カウンターは`ai_daily_usage`テーブル（スキーマv7）で日次管理されます。
- **Incoming Webhook設定**: スキーマv8で追加された`webhooks`テーブルにJSONデータとして永続化され、SHA-256ハッシュ化したトークンで認証されます。メッセージ投稿時は`messages.webhook`列に発信元Webhookのメタデータが記録されます。

AI回答・エラーは通常のスレッド返信として保存します。`userId`は`ai_<設定ID>`、任意項目`ai`は`id`、`name`、`requestId`、`triggerMessageId`、`requestedBy`、`kind`（`answer`または`error`）です。名前は保存時点の値を保持し、設定削除後も表示できます。人へのメンション通知先は空配列です。

永続化はSQLiteスキーマv4以降のnullableなJSON文字列列`messages.ai`に保存します。旧データは`ai`なしで読み込み、依頼中の状態は永続化しません。詳細は[AI連携](ai.md)を参照してください。
