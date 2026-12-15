# minihub APIリファレンス

[開発・保守資料一覧](README.md) / [設計仕様](../DESIGN.md)

`minihub` は、メッセージハブとして4種類のインターフェースを提供します。
1. **ブラウザクライアント向けAPI**: CookieセッションおよびCSRFトークンによる認証を伴う、チャンネル・メッセージ・スレッド・投票等の操作API
2. **外部システム連携用 Incoming Webhook API**: トークン認証とレート制限を備えた、外部システム（監視・CI/CD・バッチ）からのメッセージ投稿API
3. **リアルタイム通知 WebSocket API**: 接続クライアントへ軽量な更新通知イベントを即時配信するAPI
4. **OpenID Connect**: `auth.mode` が `provider` のとき、業務アプリがminihubのユーザーでログインするためのエンドポイント

本書のAPIパスはドメイン直下での公開を基準に記載します。`server.basePath: "/hub"` の場合は各パスの先頭に `/hub` を付け、以下の `base_url` は `https://myhost.com/hub` のように指定します。WebSocketも `/hub/api/realtime` です。

## 認証と使用例

```bash
base_url=http://127.0.0.1:8080
cookie_jar=$(mktemp)
read -rsp '管理者パスワード: ' password; echo
login=$(curl --silent --show-error --fail-with-body -c "$cookie_jar" \
  -H 'Content-Type: application/json' \
  -d "$(jq -n --arg password "$password" '{userId:"admin",password:$password}')" \
  "$base_url/api/auth/login")
unset password
csrf_token=$(printf '%s' "$login" | jq -r '.csrfToken')

curl --silent --show-error --fail-with-body -b "$cookie_jar" \
  -H "X-CSRF-Token: $csrf_token" \
  -H 'Content-Type: application/json' \
  -d '{"id":"general","name":"全社連絡","type":"public"}' \
  "$base_url/api/channels"

rm -f "$cookie_jar"
```

この例は `curl` と `jq` を使います。Cookieを一時ファイルへ保存し、ログイン応答の `csrfToken` を更新系APIへ送ります。`general` が既にある場合、作成APIは失敗します。Windows PowerShell では `curl.exe` を使用してください。

## エンドポイント一覧

| メソッド | パス | 用途 |
|---|---|---|
| `POST` | `/api/auth/login` | ログインとセッション開始 |
| `POST` | `/api/auth/logout` | ログアウト |
| `GET` | `/api/me` | ログインユーザー取得 |
| `PUT` | `/api/me/password` | ログインユーザーのパスワード変更 |
| `GET` | `/api/mentions?cursor={cursor}&limit=50` | メンション一覧 |
| `PUT` | `/api/mentions/{messageId}/read` | メンションを個別確認 |
| `GET` | `/api/users` | ユーザー一覧（管理者のみ） |
| `POST` | `/api/users` | ユーザー登録（管理者のみ） |
| `PUT` | `/api/users/{id}` | ユーザー設定変更（管理者のみ） |
| `GET` | `/api/users/directory` | ユーザーの表示名一覧 |
| `GET` | `/api/groups` | グループ一覧 |
| `POST` | `/api/groups` | グループ作成（管理者のみ） |
| `GET` | `/api/groups/{id}` | グループ詳細（所属ユーザーと割当チャンネル、管理者のみ） |
| `PUT` | `/api/groups/{id}` | 表示名・種別の変更（管理者のみ） |
| `DELETE` | `/api/groups/{id}` | グループ削除（管理者のみ） |
| `PATCH` | `/api/groups/{id}/members` | 所属ユーザーの差分更新（管理者のみ） |
| `GET` | `/api/groups/directory` | チャンネル割当用グループ一覧 |
| `GET` | `/api/channels` | 閲覧可能チャネル一覧 |
| `GET` | `/api/channels/read-statuses` | 閲覧可能な全チャネルの既読・未読状態 |
| `POST` | `/api/channels` | チャネル作成（管理者のみ）。`id` は半角英数字で始め、半角英数字・`_`・`-` のみの1〜64文字。それ以外は `400` |
| `GET` | `/api/channels/{id}` | チャネル取得 |
| `GET` | `/api/channels?management=true&includeArchived=true` | 管理可能なチャネル一覧 |
| `GET` | `/api/channels/{id}/management` | チャネル管理情報 |
| `PATCH` | `/api/channels/{id}` | 表示名・種別変更（全体管理者のみ） |
| `PATCH` | `/api/channels/{id}/members` | メンバー・グループ・チャネル管理者の差分更新 |
| `POST` | `/api/channels/{id}/archive` | アーカイブ（全体管理者のみ） |
| `POST` | `/api/channels/{id}/restore` | 復元（全体管理者のみ） |
| `POST` | `/api/channels/{id}/join` | 公開チャネルへ参加 |
| `POST` | `/api/channels/{id}/leave` | 公開チャネルから退出 |
| `GET` | `/api/channels/{id}/messages?limit=100` | 最新メッセージ取得 |
| `GET` | `/api/channels/{id}/messages?before={seq}&limit=100` | 過去方向のメッセージ取得 |
| `GET` | `/api/channels/{id}/messages?after={seq}&limit=100` | 前方向のメッセージ取得 |
| `GET` | `/api/channels/{id}/messages?around={seq}&limit=100` | 指定メッセージ周辺の取得 |
| `POST` | `/api/channels/{id}/messages` | メッセージ投稿 |
| `POST` | `/api/channels/{id}/messages/{seq}/withdraw` | メッセージの取り消し |
| `POST` | `/api/channels/{id}/messages/{seq}/restore` | メッセージの取り消しを戻す |
| `GET` | `/api/channels/{id}/reactions?afterMessageSeq=0` | リアクション状態取得 |
| `GET` | `/api/channels/{id}/reactions?messageSeqs=12,15` | 指定したメッセージのリアクション状態取得（最大101件、`afterMessageSeq` と併用不可） |
| `GET` | `/api/channels/{id}/messages/{seq}/reactions/{key}/users` | リアクションしたユーザーの取得 |
| `PUT` | `/api/channels/{id}/messages/{seq}/reactions/{key}` | リアクション追加 |
| `DELETE` | `/api/channels/{id}/messages/{seq}/reactions/{key}` | リアクション解除 |
| `PUT` | `/api/channels/{id}/read` | 既読位置更新 |
| `GET` | `/api/polls?channelId={id}&active=true` | 閲覧可能なアンケートと集計の一覧 |
| `POST` | `/api/polls` | アンケートの作成・公開。同一 `requestId` の再送は同じアンケートを返す。作成者の既読位置は告知の `seq` まで進む |
| `GET` | `/api/polls/{id}` | 集計と自分の回答の取得（記名式は選択肢ごとの回答者IDを含む） |
| `POST` | `/api/polls/{id}/withdraw` | アンケートの取り消し |
| `POST` | `/api/polls/{id}/restore` | アンケートの取り消しを戻す |
| `PUT` | `/api/polls/{id}/vote` | 自分の回答の作成・変更・取り消し（`revision` は前回回答の連番、初回は0、`optionIds: []` で回答取り消し） |
| `POST` | `/api/polls/{id}/close` | 作成者または管理者による締切 |
| `GET` | `/api/admin/webhooks` | Webhook一覧（管理者のみ） |
| `POST` | `/api/admin/webhooks` | Webhook作成（管理者のみ） |
| `GET` | `/api/admin/webhooks/{id}` | Webhook詳細（管理者のみ） |
| `PUT` | `/api/admin/webhooks/{id}` | Webhook更新（管理者のみ） |
| `POST` | `/api/admin/webhooks/{id}/regenerate` | Webhookトークン再生成（管理者のみ） |
| `DELETE` | `/api/admin/webhooks/{id}` | Webhook削除（管理者のみ） |
| `GET` | `/api/admin/oidc-clients` | 連携アプリ（OpenID Connectクライアント）一覧（管理者のみ。`local` モードでは空配列） |
| `POST` | `/api/admin/oidc-clients` | 連携アプリ登録。クライアントシークレットを発行（管理者のみ。`provider` モードのみ） |
| `GET` | `/api/admin/oidc-clients/{id}` | 連携アプリ詳細（管理者のみ。`provider` モードのみ） |
| `PUT` | `/api/admin/oidc-clients/{id}` | 連携アプリ更新（管理者のみ。`provider` モードのみ） |
| `POST` | `/api/admin/oidc-clients/{id}/regenerate-secret` | クライアントシークレット再発行（管理者のみ。`provider` モードのみ） |
| `DELETE` | `/api/admin/oidc-clients/{id}` | 連携アプリ削除（管理者のみ。`provider` モードのみ） |
| `POST` | `/api/webhooks/{id}/{token}` | Webhookメッセージ投稿（URL認証） |
| `POST` | `/api/webhooks/{id}` | Webhookメッセージ投稿（ヘッダー認証） |
| `GET` | `/api/realtime` | WebSocketリアルタイム通知 |

## ユーザーとグループ

ユーザーの登録（`POST /api/users` の `users[]`）と変更（`PUT /api/users/{id}`）は任意の `email` を受け付けます。空文字列で未設定にでき、変更時に省略すると現在の値を保ちます。形式はメールアドレスのみ（表示名付きは不可）、254バイト以内です。

グループの作成と変更は任意の `kind` を受け付けます。省略または `""` は所属グループ、`"role"` は役割グループ（管理画面の「アプリ権限」のロール）です。役割グループはチャンネルの参加グループに指定できず（`400`）、`@group:` メンションの宛先にもなりません。チャンネルに割り当て中のグループを `"role"` に変更することはできません。

役割グループには所属グループを割り当てられます（`PATCH /api/groups/{id}/groups`、管理者のみ、本文 `{"add":["sales"],"remove":[]}`）。割り当てた所属グループのメンバーは、個別に追加しなくてもその役割を持ちます。役割グループ以外への割り当て、役割グループや存在しないグループの割り当ては `400` です。所属グループに割り当て中のグループを `"role"` に、割り当てを持つ役割グループを `""` に変更することもできません（`400`）。

`GET /api/groups/{id}` の応答には、役割グループなら `groups`（割り当てたグループのID）と `assignedGroups`（`[{id,name}]`）が付き、`members` にはグループ経由のメンバーも含まれます。各メンバーの `via` は持ち方を表し、`"direct"`（個別付与）と経由した所属グループのIDの組み合わせです。所属グループの応答には、そのグループを割り当てている役割グループが `roles`（`[{id,name}]`）として付きます。

```json
{"id":"crm","name":"CRM利用者","kind":"role","groups":["sales"],"assignedGroups":[{"id":"sales","name":"営業"}],"members":[{"id":"u0012","name":"山田太郎","role":"user","enabled":true,"via":["sales"]}],"channels":[]}
```

`GET /api/users/{id}/access`（管理者のみ）は、ユーザーの所属グループ、持っている役割とその経路、ログインできる連携アプリを返します。`effectiveGroups` はOpenID Providerの判定に使う実効グループです。連携アプリは有効なものだけを返し、`everyone` は `allowedGroups` のないクライアント、`via` は許可の根拠になった実効グループです。`local` モードでは `apps` は空配列です。

```json
{"userId":"u0012","groups":[{"id":"sales","name":"営業"}],"roles":[{"id":"crm","name":"CRM利用者","via":["sales"]}],"effectiveGroups":["sales","crm"],"apps":[{"id":"crm","name":"CRM","via":["crm"]},{"id":"portal","name":"ポータル","everyone":true}]}
```

`GET /api/me` は、OpenID Provider が有効なとき、ログインユーザーが使える連携アプリを `apps` に返します。対象は有効で `launchUrl` を持ち、グループ経由の役割を含めて `allowedGroups` を満たすクライアントで、表示名の順に並びます。0件のときは `apps` を省略します。

```json
{"id":"u0012","name":"山田太郎","groups":["shuno"],"role":"user","apps":[{"id":"hrns","name":"duckhrns","description":"SOP に沿った業務データ処理","url":"/hrns/"}]}
```

## 連携アプリ（OpenID Connectクライアント）

`auth.mode` が `provider` のとき、管理者は `/api/admin/oidc-clients` で連携アプリを登録・変更・削除できます。変更は保存した時点で反映され、再起動は不要です。`local` モードでは一覧が空配列、そのほかは `404` です。`GET /api/me` の `capabilities.oidcProvider` は `provider` モードのとき `true` です。

登録（`POST`）と更新（`PUT`）の本文は次のとおりです。`id` は登録時だけ指定し、変更できません。`name` を空にするとクライアントIDを使います。`enabled` は登録時の既定が `true`、更新時に省略すると現在の値を保ちます。

```json
{"id":"hrns","name":"人事システム","description":"SOP に沿った業務データ処理","redirectUris":["https://portal.intra.example.co.jp/hrns/auth/callback"],"postLogoutRedirectUris":["https://portal.intra.example.co.jp/hrns/"],"launchUrl":"/hrns/","allowedGroups":["hrns-admin"],"enabled":true}
```

| 項目 | 制約 |
| --- | --- |
| `id` | 必須。`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`。重複は `409` |
| `name` | 100文字以内 |
| `description` | 500文字以内 |
| `redirectUris` | 必須、1〜20個。httpsの絶対URL（ループバックのみhttp可）、フラグメント・認証情報なし、2048バイト以内。前後の空白と重複は除く |
| `postLogoutRedirectUris` | 0〜20個。`redirectUris` と同じ形式 |
| `launchUrl` | 空、`/` で始まるパス（`//` と `\` を含むものを除く）、またはhttpsのURL |
| `allowedGroups` | 存在するグループ（所属・役割のどちらも可）のID。最大100個。空なら全員 |

登録と再発行（`POST .../regenerate-secret`）の応答は、平文のシークレットを一度だけ含みます（`Cache-Control: no-store`）。minihubはbcryptハッシュだけを保存するため、あとから取得する方法はありません。再発行すると旧シークレットは直ちに無効になります。

```json
{"client":{"version":1,"id":"hrns","name":"人事システム","redirectUris":["https://portal.intra.example.co.jp/hrns/auth/callback"],"launchUrl":"/hrns/","allowedGroups":["hrns-admin"],"enabled":true,"createdBy":"admin","createdAt":"2026-12-06T09:00:00Z","updatedAt":"2026-12-06T09:00:00Z"},"secret":"<43文字のBase64URL>"}
```

一覧・詳細・更新の応答は上の `client` と同じ形で、シークレットのハッシュは含みません。`enabled` が `false` の連携アプリは、ログイン・トークン・`userinfo`・`introspect` の要求を拒否し、`apps` にも出ません。

## 認可とチャンネル管理

チャネル作成者は最初のチャネル管理者になります。チャネル管理者は参加ユーザー・参加グループを変更し、別の有効ユーザーへ管理権限を移譲できます。管理者は必ず個別参加メンバーでもあり、最後のチャネル管理者は解任できません。表示名・公開種別の変更とアーカイブ・復元は全体管理者に限定されます。

## リアクション

リアクションキーは `ack`（了解・親指）、`done`（完了・チェック）、`eyes`（確認中・砂時計）、`thanks`（感謝・ハート）の4種類です。`eyes` は既存のAPI／保存データのキーであり、画面上の「確認中」ボタンは砂時計アイコンです。通常投稿とスレッド返信で同じ操作を使います。公開チャネルでも、追加・解除にはチャネルへの参加が必要です。

## 履歴のページング

メッセージ取得結果はseq昇順で、次のページ形式です。`before` と `after` は排他的な境界であり、継続先がないカーソルは `null` になります。

```json
{"messages":[{"seq":42,"id":"...","ts":"2026-09-09T10:00:00+09:00","userId":"alice","text":"hello"}],"nextBefore":42,"nextAfter":null}
```

## リアルタイムイベント

WebSocketはメッセージ本文ではなく、次のような軽量な更新通知を送ります。画面は通知を受信するとHTTP APIから不足メッセージを取得します。

```json
{"type":"new_message","channelId":"general","seq":42}
{"type":"message_changed","channelId":"general","seq":42}
{"type":"reaction_changed","channelId":"general","messageSeq":42}
{"type":"poll_changed","channelId":"general","pollId":"...","revision":3}
{"type":"channels_changed"}
```

接続状態は、クライアントが `presence_watch` とチャンネルIDを送ると購読でき、`presence_unwatch` で購読をやめます。購読できるのはそのチャンネルに投稿できる参加者だけで、それ以外は `presence_unavailable` が返ります。購読を始めると、まず接続中の参加者（本人を除く）が全量で届きます。その後は、状態が変わった参加者だけが約5秒ごとにまとめて届きます。`online` / `offline` の各IDはその時点の状態を表し、空の側は省略されます。`channels_changed` の後は購読が破棄されるため、送り直します。

```json
{"type":"presence_watch","channelId":"general"}
{"type":"presence_snapshot","channelId":"general","onlineUserIds":["alice","bob"]}
{"type":"presence_changed","channelId":"general","online":["carol"],"offline":["bob"]}
{"type":"presence_unavailable","channelId":"secret"}
{"type":"presence_unwatch","channelId":"general"}
```

入力中表示では、クライアントから `typing_start` / `typing_stop` とチャンネルIDを送り、返信入力の場合は対象の `threadRootSeq` も付けます。サーバーは認証済みユーザーIDと接続単位の識別子を付け、同じチャンネルを閲覧できる他ユーザーへ配信します。通常投稿と返信はそれぞれの入力欄に分けて表示され、返信は同じスレッドを開いている場合だけ見えます。入力本文は送信・保存されず、通知が途切れた場合も画面側で約5秒後に表示を消します。

接続が切れた場合、画面は2秒後に再接続し、現在表示しているチャネルの最終取得シーケンス以降を `nextAfter` がなくなるまで取得します。

## アンケートAPI

`POST /api/polls` の本文は次のとおりです。`options` は2〜10件、`deadline` は任意（未来の日時）です。`showVoters` を `true` にすると記名式になり、省略または `false` なら匿名です。この設定は作成後に変更できず、同じ `requestId` で異なる値を送ると競合（409）になります。

```json
{"requestId":"<英数字ID>","channelId":"general","question":"昼食は？","description":"","options":["和食","洋食"],"multiple":false,"showVoters":true,"deadline":null}
```

`GET /api/polls/{id}` などは次の形を返します。`counts[].voters` は記名式のときだけ含まれる回答者のユーザーIDの一覧です。匿名のアンケートでは、組織管理者を含め誰にも返しません。

```json
{"poll":{"id":"...","channelId":"general","question":"昼食は？","options":[{"id":"o1","text":"和食"},{"id":"o2","text":"洋食"}],"multiple":false,"showVoters":true,"status":"open","announcementSeq":42,"revision":2},
 "counts":[{"optionId":"o1","votes":2,"percent":66.7,"voters":["alice","bob"]},{"optionId":"o2","votes":1,"percent":33.3,"voters":["carol"]}],
 "respondents":3,"totalVotes":3,"myResponse":{"seq":1,"userId":"alice","optionIds":["o1"]},"canVote":true,"acceptingResponses":true}
```

## AI連携API

認証済みの`GET /api/ai-accounts`は有効なAIの`[{"id":"assistant","name":"社内アシスタント"}]`を返します。URLや認証情報は含みません。AIメンションは既存の通常投稿・スレッド投稿APIの`text`へ`@ai:<設定ID>`として指定します。投稿APIはAIの完了を待ちません。

外部APIへの依頼・応答形式は[AI連携のHTTP契約](ai.md#openai互換のhttp契約)を参照してください。回答は既存のスレッドAPIから取得でき、投稿の任意項目`ai`でAIのID・表示名、依頼ID、呼び出し投稿ID、依頼者ID、回答／エラーの種別を確認できます。

## Incoming Webhook API

外部システムや監視ツールからの通知を受け付けるエンドポイントです。URLパスにトークンを埋め込む形式（`/api/webhooks/{id}/{token}`）、またはHTTPヘッダー（`Authorization: Bearer <token>` や `X-Webhook-Token: <token>`）で認証します。

### リクエスト形式

- **JSON (`application/json`)**:
  ```json
  {
    "text": "通知メッセージ本文",
    "threadRootSeq": 42
  }
  ```
  Slack互換の `attachments: [{"text": "..."}]` 形式も解釈されます。`threadRootSeq`（起点の連番）を指定すると対象メッセージへのスレッド返信として投稿されます。
- **プレーンテキスト (`text/plain`)**:
  リクエスト本文の文字列がそのままメッセージ本文として投稿されます。

### レスポンス

成功時は `201 Created` と共に投稿されたメッセージ情報が返されます。

```json
{
  "id": "...",
  "seq": 105,
  "threadRootSeq": 0,
  "channelId": "..."
}
```

Webhookごとに1秒あたり5リクエスト、1分あたり60リクエストのレート制限が適用され、超過時は `429 Too Many Requests` を返します。

## OpenID Connect

`auth.mode` が `provider` のときだけ登録されます。`local` では404です。パスはベースパス配下で、`issuer` を起点とします。

| メソッド | パス | 用途 |
|---|---|---|
| `GET` | `/.well-known/openid-configuration` | Discovery |
| `GET` | `/oidc/keys` | 署名鍵（JWKS、ES256） |
| `GET`／`POST` | `/oidc/authorize` | 認可（`response_type=code`、PKCE `S256` 必須） |
| `POST` | `/oidc/token` | トークン（`grant_type=authorization_code` のみ、`client_secret_basic`／`client_secret_post`） |
| `GET`／`POST` | `/oidc/userinfo` | UserInfo（Bearerアクセストークン） |
| `POST` | `/oidc/introspect` | トークンの検査（クライアント認証） |
| `POST` | `/oidc/revoke` | アクセストークンの失効 |
| `GET`／`POST` | `/oidc/end_session` | RP-Initiated Logout（`id_token_hint` 必須） |
| `GET` | `/oidc/login?authRequestID={id}` | ログイン画面との接続（ブラウザ専用。RPが直接呼ぶものではない） |

スコープは `openid`、`profile`、`email`、`groups` です。クレームと動作の詳細は[設計仕様](../DESIGN.md#27-認証モードとopenid-provider)を参照してください。エラーは仕様どおりRPの `redirect_uri` へ返します（`login_required`、`access_denied` など）。登録されていない `redirect_uri` の場合は転送せず、minihubのエラー画面を表示します。業務アプリ側の実装手順は[OpenID Connect 連携アプリ実装ガイド](oidc-rp-guide.md)を参照してください。
