# minihub OpenID Connect 連携アプリ実装ガイド

この資料は、minihubをOpenID Connectプロバイダー（OP）として使う業務アプリ（RP）の開発者向けに、RP側で実装すべきこと・依存してはいけないことをまとめたものです。minihub側の設定手順は[管理者向け操作マニュアル](admin-manual.md#業務アプリのログイン連携openid-connect)、エンドポイント一覧は[APIリファレンス](api.md#openid-connect)、設計理由は[設計仕様](../DESIGN.md#27-認証モードとopenid-provider)を参照してください。

---

## 1. 対応範囲と前提

| 項目 | minihubの仕様 |
| --- | --- |
| フロー | 認可コードフローのみ（`response_type=code`） |
| PKCE | `S256` 必須。`plain` と省略は拒否 |
| クライアント種別 | 機密クライアント（サーバー側でシークレットを保持できるWebアプリ）のみ |
| クライアント認証 | `client_secret_basic`（推奨）、`client_secret_post` |
| 署名 | IDトークンはES256（P-256） |
| アクセストークン | 不透明なBearerトークン（JWTではない） |
| リフレッシュトークン | 発行しない |
| 同意画面・動的クライアント登録・暗黙フロー・公開クライアント | なし |
| IdP-initiatedログイン | なし（「アプリ」メニューは `launchUrl` を開くだけ） |

### 配置の前提

- **RPはminihubと同じサイトで公開します。** 同じサイトとは、スキームがどちらも `https` で、登録可能ドメイン（公開サフィックスの1つ下まで。例: `co.jp` は公開サフィックスなので、`portal.intra.example.co.jp` の登録可能ドメインは `example.co.jp`）が同じことです。ホスト名は違ってもかまいません。

  | minihub | RP | 判定 |
  | --- | --- | --- |
  | `https://portal.intra.example.co.jp/hub` | `https://portal.intra.example.co.jp/hrns` | 同じサイト（同じホストのパス違い） |
  | `https://hub.intra.example.co.jp` | `https://hrns.intra.example.co.jp` | 同じサイト（同じ登録可能ドメインのサブドメイン） |
  | `https://hub.intra.example.co.jp` | `https://hrns.example-partner.co.jp` | 別サイト（対象外） |

  minihubのセッションCookieは `SameSite=Strict` です。別サイトのRPからの遷移ではCookieが送られないため、minihubにログイン済みでも毎回ログイン画面が出る、`prompt=none` が常に `login_required` になる、ログアウトがminihubに伝わらない、といった形でシングルサインオンが働きません。
- サブドメインで分けると、RPとminihubのオリジンが分かれ、RP側の不具合（XSSなど）がminihubの画面やAPIに及びにくくなります。新しく配置するRPは、同じ登録可能ドメインのサブドメインに置くことを推奨します。その場合、`launchUrl` はパスではなく `https://` で始まるURLで登録します。
- `issuer` はminihubの公開URL（ベースパスを含み、末尾 `/` なし）です。httpsが前提で、httpは開発用のループバック（`127.0.0.1`／`localhost`）だけ使えます。
- RPのサーバー時刻をNTPで同期してください。minihubはIDトークンの時刻クレームに許容誤差を設けていません（後述）。

## 2. minihub管理者とやり取りする情報

クライアントの登録・変更はminihubの管理者が管理画面（「連携アプリ」）で行い、保存した時点で反映されます。minihubの再起動は不要です。

### RP開発者から管理者へ渡すもの

| 項目 | 内容 |
| --- | --- |
| クライアントID の希望 | 半角英数字で始まり、半角英数字・`_`・`-` の1〜64文字 |
| 表示名 | ログイン画面（「ログイン後、<表示名> に移動します」）と「アプリ」メニューに出る名前 |
| リダイレクトURI（`redirectUris`） | コールバックURL。**文字列の完全一致**で照合されるため、スキーム・ポート・末尾 `/`・クエリまでRPの送信値と一致させる |
| ログアウト後のリダイレクトURI（`postLogoutRedirectUris`） | ログアウト後に戻るURL（任意。完全一致） |
| 「アプリ」メニューのURL（`launchUrl`） | 「アプリ」メニューから開くURL（任意。`/` で始まるパスかhttpsのURL） |
| ログインできるロール・グループ（`allowedGroups`） | ログインを許可するグループ・ロールのID（任意。省略すると全員） |

### 管理者から受け取るもの

| 項目 | 内容 |
| --- | --- |
| Issuer | 例: `https://portal.intra.example.co.jp/hub` |
| クライアントID | 上記で決めたID |
| クライアントシークレット | 管理画面で登録・再発行したときに一度だけ表示される平文。minihubでも再表示できないため、RPの秘密情報として安全に保管する |
| RPで使うロールのID | 権限判定に使う役割グループのID（例: `hrns-admin`） |

## 3. エンドポイント

エンドポイントは Discovery（`<issuer>/.well-known/openid-configuration`）から取得してください。パスはすべて `issuer` 配下です。

| 用途 | パス |
| --- | --- |
| Discovery | `<issuer>/.well-known/openid-configuration` |
| 認可 | `<issuer>/oidc/authorize` |
| トークン | `<issuer>/oidc/token` |
| UserInfo | `<issuer>/oidc/userinfo` |
| JWKS | `<issuer>/oidc/keys` |
| トークンの検査 | `<issuer>/oidc/introspect` |
| アクセストークンの失効 | `<issuer>/oidc/revoke` |
| ログアウト | `<issuer>/oidc/end_session` |

> **注意**: Discoveryの `response_types_supported`、`grant_types_supported`、`token_endpoint_auth_methods_supported` などには、利用するライブラリの既定値として `id_token`、`implicit`、`none`、`device_authorization_endpoint` なども載りますが、minihubが受け付けるのは上表「対応範囲」の方式だけです。RPのライブラリ設定ではDiscoveryの列挙から自動選択させず、`code`＋`S256`＋`client_secret_basic`（または `client_secret_post`）を明示してください。トークンの検査（introspect）のクライアント認証は `client_secret_basic` だけです。

## 4. ログインの実装

### 4.1 認可リクエスト

ブラウザを認可エンドポイントへリダイレクトします。

```http
GET /hub/oidc/authorize?response_type=code
    &client_id=hrns
    &redirect_uri=https%3A%2F%2Fportal.intra.example.co.jp%2Fhrns%2Fauth%2Fcallback
    &scope=openid%20profile%20groups
    &state=<推測できない乱数>
    &nonce=<推測できない乱数>
    &code_challenge=<BASE64URL(SHA256(code_verifier))>
    &code_challenge_method=S256 HTTP/1.1
Host: portal.intra.example.co.jp
```

| パラメーター | 要否 | 内容 |
| --- | --- | --- |
| `response_type` | 必須 | `code` のみ |
| `client_id` | 必須 | 登録済みのクライアントID |
| `redirect_uri` | 必須 | 登録値と完全一致 |
| `scope` | 必須 | `openid` を含める。`profile`（`name`・`preferred_username`）、`email`、`groups` を必要に応じて追加 |
| `code_challenge`／`code_challenge_method` | 必須 | `S256` のみ |
| `state` | RPで必須扱い | CSRF対策。コールバックで照合する |
| `nonce` | RPで必須扱い | リプレイ対策。IDトークンの `nonce` と照合する |
| `prompt` | 任意 | `none`（未ログインなら画面を出さず `login_required`）、`login`（再ログインを要求） |
| `max_age` | 任意 | 秒数。minihubでのログインからの経過がこれを超えていれば再ログインさせる |

`state`、`nonce`、`code_verifier` はRPのサーバー側セッション（またはHttpOnlyで署名付きのCookie）に保存し、コールバックで1回だけ使います。

### 4.2 minihub側の動き（RPからは見えない部分）

- minihubに未ログインなら、minihubのログイン画面（「ログイン後、<表示名> に移動します」）を経て戻ります。ログイン済みならパスワード入力なしで即座に戻ります。
- `allowedGroups` を満たさない利用者には `access_denied` が返ります。
- 認可リクエストは10分で期限切れになります。ログイン画面で10分以上放置した利用者は、RPの画面からやり直しになります。

### 4.3 コールバックとトークン要求

コールバック（`redirect_uri`）には `code` と `state`、またはエラー（第8章）が付きます。`state` を照合したら、**すぐに**トークン要求を送ります。認可コードは**1回限り・60秒有効**で、検証に失敗した交換（`code_verifier` の誤りなど）でも消費されます。

```http
POST /hub/oidc/token HTTP/1.1
Host: portal.intra.example.co.jp
Authorization: Basic BASE64(client_id:client_secret)
Content-Type: application/x-www-form-urlencoded

grant_type=authorization_code&code=<code>&redirect_uri=<認可リクエストと同じ値>&code_verifier=<code_verifier>
```

`client_id` と `client_secret` は、Basic認証ではURLエンコードしてから `:` で連結します（RFC 6749 2.3.1）。`client_secret_post` の場合はBasicヘッダーの代わりに本文へ `client_id` と `client_secret` を入れます。

成功時の応答（主な項目）:

```json
{
  "access_token": "<不透明な文字列>",
  "token_type": "Bearer",
  "expires_in": 299,
  "id_token": "<JWT>"
}
```

`refresh_token` は含まれません。無効化されたユーザーの場合、この段階でエラーになります。

### 4.4 IDトークンの検証

| 検証項目 | 期待値 |
| --- | --- |
| 署名 | ES256。ヘッダーの `kid` に一致する鍵をJWKSから選ぶ |
| `iss` | `issuer` と完全一致 |
| `aud` | 自分のクライアントID を含む |
| `azp` | 存在する場合は自分のクライアントID |
| `exp`／`iat` | 現在時刻で有効。有効期間は `idTokenTTL`（既定5分、1分〜1時間） |
| `nonce` | 認可リクエストで送った値と一致 |
| `auth_time` | `max_age` を送った場合は経過時間を確認 |

- JWKSはキャッシュしてかまいませんが、**未知の `kid` が来たらJWKSを取り直して**から判断してください。鍵が入れ替わると、旧鍵は24時間だけJWKSに残ります。
- minihubは時刻の許容誤差を0としています。RP側のライブラリの許容誤差（leeway）は数十秒程度にとどめ、サーバー時刻を同期してください。
- 認証方式を示す `amr` は常に `["pwd"]` です。

## 5. クレームと利用者の識別

IDトークンにもクレームが入るため、ログイン時にUserInfoを呼ぶ必要はありません。

| クレーム | 値 | 条件 |
| --- | --- | --- |
| `sub` | ユーザーID | 常に |
| `preferred_username` | ユーザーID | `profile` スコープ |
| `name` | 表示名 | `profile` スコープ |
| `email` | メールアドレス | `email` スコープかつ値がある場合だけ |
| `email_verified` | 常に `false` | `email` を返す場合 |
| `groups` | 所属グループと役割グループ（ロール）のID配列 | **スコープに関係なく常に**（空なら `[]`） |
| `auth_time` | minihubでログインした時刻 | 常に |

### 識別とアカウントの紐付け

- **利用者は `sub` で識別してください。** `sub` はminihubのユーザーID（`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`、最大64文字）で、変更も削除もできないため、RPのユーザー表の主キー・外部キーにそのまま使えます。
- `email` は持たない利用者がいるうえ、管理者の手入力で検証されていません（`email_verified` は常に `false`）。識別やアカウントの突合には使わず、表示用の参考情報として扱ってください。
- `name` は管理者が変更できます。ログインのたびにRP側の表示名を更新してください。
- RPのユーザーは、初回ログイン時に `sub` で自動作成する（JIT作成）か、事前登録した `sub` と照合するかをRPの要件で選びます。

### `groups` と権限判定

- `groups` には直接の所属に加え、所属グループ経由で割り当てられたロールも含まれます（実効グループ）。RPは直接付与かグループ経由かを区別する必要はありません。
- RP内の権限は、管理者と取り決めた**ロール（役割グループ）のID**で判定してください。所属グループ（課・係）のIDは組織変更で変わり得ます。
- ログインできるかどうかは `allowedGroups` でminihubが判定済みです。RP内の細かな権限（閲覧のみ／管理者など）はRPが `groups` で判定します。

## 6. アクセストークンとRPのセッション

- アクセストークンは不透明な文字列で、RPはローカルで検証できません。中身を確認するときは `/oidc/userinfo`（`Authorization: Bearer <token>`）か、`/oidc/introspect`（Basic認証で `token=<token>` を送る）を呼びます。どちらも**その時点の**ユーザー状態（無効化、`groups`）を返します。
- アクセストークンの有効期間はIDトークンと同じ `idTokenTTL` です。minihubはトークンをメモリだけに持つため、minihubの再起動でも失効します。
- リフレッシュトークンはありません。**RPはログイン成功時に自前のセッションを作り**、以降はそのセッションで動作してください。アクセストークンを毎リクエスト使う設計にはしないでください。
- RPのセッションが切れたら、もう一度認可リクエストを送ります。minihubにログイン済みならパスワード入力なしで戻るため、利用者の手間は増えません。
- ログアウト用に、**IDトークン（生のJWT）をRPのセッションに保存しておいてください**（第7章）。

### 権限変更・無効化の反映タイミング

| minihubでの操作 | minihubのセッション | RPのセッション |
| --- | --- | --- |
| ユーザーの無効化、パスワード変更 | 即時に失効 | RPのセッションの期限まで残る |
| グループ・ロールの変更 | — | RPが次にログインさせるまで `groups` は古いまま |
| 連携アプリの一時停止・削除、シークレットの再発行 | — | 新しいログインは即時に拒否。一時停止・削除では、発行済みアクセストークンでの `userinfo`／`introspect` も即時に拒否。RPのセッションは期限まで残る |

即時性が必要なRPは、次のいずれかで対応してください。

- RPのセッションの有効期間を短くする（例: 業務時間内で数十分〜数時間）。
- 重要な操作の前に、保存しているアクセストークンでUserInfoまたはintrospectを呼ぶ。ただしアクセストークンは `idTokenTTL` で切れるため、切れていれば再度認可リクエストを送って確認する（`prompt=none` を使うと画面遷移なしで判定できる）。

## 7. ログアウト

RPのログアウト処理では、RPのセッションを削除したうえでブラウザを `end_session` へリダイレクトします。

```http
GET /hub/oidc/end_session?id_token_hint=<保存しておいたIDトークン>
    &post_logout_redirect_uri=https%3A%2F%2Fportal.intra.example.co.jp%2Fhrns%2F
    &state=<任意> HTTP/1.1
Host: portal.intra.example.co.jp
```

- `id_token_hint` は**必須**です。期限切れのIDトークンでも、minihubの署名であれば使えます。
- `post_logout_redirect_uri` は登録値と完全一致させます。省略するとminihubのログイン画面に戻ります。`state` を付けると戻り先にそのまま付きます。
- ブラウザのminihubセッションがIDトークンと**同じユーザーのものなら**、minihubからもログアウトします。別ユーザーのセッションは削除しません。
- 他のRPのセッションは、それぞれの期限まで残ります（フロントチャネル／バックチャネルログアウトはありません）。
- 必要なら、ログアウト時に `/oidc/revoke` でアクセストークンを失効させます。

## 8. エラー処理

| 状況 | RPに届くもの | RPの対応 |
| --- | --- | --- |
| PKCEなし・`plain`、`response_type` が `code` 以外 | コールバックに `error=invalid_request` | RPの実装を修正する |
| 認可リクエストの期限切れ（10分） | minihubのエラー画面、またはコールバックに `invalid_request` | 「もう一度ログインしてください」と案内し、認可リクエストを作り直す |
| `prompt=none` で未ログイン | コールバックに `error=login_required` | `prompt` なしで認可リクエストを送り直す |
| `allowedGroups` を満たさない、ユーザーが無効 | コールバックに `error=access_denied` | 「このアプリを使う権限がありません」と表示する。**自動で再試行しない**（リダイレクトのループになる） |
| 認可コードの再使用・期限切れ（60秒）・`code_verifier` の誤り | トークン要求が `400` `invalid_grant` | 認可リクエストからやり直す |
| クライアント認証の失敗 | トークン要求が `401` `invalid_client` | クライアントID・シークレットの設定を確認する |
| 未登録の `redirect_uri`、未知・一時停止中の `client_id` | RPへ戻らず、minihubのエラー画面 | 管理者と登録値・有効状態を照合する |
| 未完了の認可リクエストが上限（10,000件）に達した | コールバックに `server_error` | 時間をおいて再試行する |

コールバックで受け取った `error` も、`state` を照合してから処理してください。

## 9. 運用上の注意

- **再起動の影響**: minihubの再起動で、進行中の認可リクエスト・認可コード・アクセストークンは消えます。RPのセッションは影響を受けません。ログイン途中だった利用者はやり直しになります。
- **署名鍵**: 鍵はminihubのデータベースにあり、バックアップから復元しても同じ `kid` で署名が続きます。鍵が入れ替わった場合に備え、JWKSは未知の `kid` で取り直す実装にしてください。
- **「アプリ」メニュー**: minihubは `launchUrl` を名前付きのタブ（`minihub-app-<クライアントID>`）で、`rel="noopener"` を付けて開きます。RPは `window.opener` に依存せず、`launchUrl` にアクセスされたら通常どおり（未ログインなら認可リクエストへ）処理してください。
- **シークレットの扱い**: クライアントシークレット、認可コード、アクセストークン、IDトークンをRPのログに出さないでください。シークレットが再発行されると旧シークレットは直ちに無効になるため、RPの設定を新しいシークレットに差し替えます（minihubの再起動は不要です）。
- **minihubの監査ログ**: minihubはトークン発行・ログイン拒否・ログアウトを、クライアントIDとユーザーIDで記録します。障害調査ではRP側のログと時刻・ユーザーIDで突き合わせられます。

## 10. 実装チェックリスト

- [ ] Discoveryからエンドポイントを取得し、方式は `code`＋`S256`＋`client_secret_basic`（または `client_secret_post`）を明示している
- [ ] `redirect_uri` を登録値と1文字も違わずに送っている
- [ ] `state`・`nonce`・`code_verifier` を毎回乱数で作り、サーバー側で1回だけ使っている
- [ ] コールバックで `state` を照合し、認可コードを60秒以内に1回だけ交換している
- [ ] IDトークンの署名（ES256、`kid`）、`iss`、`aud`、`exp`、`nonce` を検証している
- [ ] 未知の `kid` でJWKSを取り直す
- [ ] RPサーバーの時刻をNTPで同期している
- [ ] 利用者を `sub` で識別し、`email` で識別・突合していない
- [ ] 権限をロール（役割グループ）のIDで判定し、`groups` をログインのたびに更新している
- [ ] リフレッシュトークンに頼らず、RP自身のセッションを持っている
- [ ] IDトークンを保存し、ログアウトで `id_token_hint` 付きの `end_session` へ遷移している
- [ ] `access_denied` でエラー画面を出し、自動で再試行しない
- [ ] シークレット・トークンをログに出していない
