# ローカルのリバースプロキシでログイン連携を検証する（Mac）

Appleの `container` でnginxを動かし、minihub（OpenID Provider）と業務アプリを同じオリジン `http://127.0.0.1:8088` の配下で配信して、ログイン連携（OpenID Connect）をローカルで検証する手順です。設定値の意味は [管理者マニュアル](../../docs/admin-manual.md) の「リバースプロキシとベースパス」「業務アプリのログイン連携（OpenID Connect）」、業務アプリ側の実装は [OpenID Connect連携アプリ実装ガイド](../../docs/oidc-rp-guide.md) を参照してください。

## 構成

```
ブラウザ ── http://127.0.0.1:8088 ──▶ [container: nginx :80]
                                       ├ /hub/ → host.container.internal:8080（minihub）
                                       └ /app/ → host.container.internal:3000（業務アプリ）
```

| ファイル | 内容 |
| --- | --- |
| `nginx.conf` | nginxの設定。公式イメージの `/etc/nginx/conf.d/` にマウントする |
| `minihub.oidc-local.sample.json` | minihubの設定のサンプル。コピーして `minihub.oidc-local.json` を作る（コミットしない） |

- minihubと業務アプリはホスト上で `127.0.0.1` に待ち受けます。LANには公開しません。
- コンテナ内の `host.container.internal` は、`container system dns create --localhost` でホストの `127.0.0.1` へ転送します。
- issuerにhttpを使えるのはループバック（`127.0.0.1`／`localhost`）だけです。ブラウザはコンテナのIP（`192.168.64.x`）ではなく、`127.0.0.1` に公開したポートからアクセスします。
- セッションCookieは `SameSite=Strict` なので、minihubと業務アプリは同じサイトに置きます。この手順では両方を `127.0.0.1:8088` の配下にまとめ、`localhost` は使いません。

## 準備（初回のみ）

```sh
container system start
sudo container system dns create host.container.internal --localhost 203.0.113.113
container system dns ls
```

`203.0.113.113` はコンテナ内で使う転送用のアドレスです（文書用に予約されたアドレスなので実在のホストと衝突しません）。

## 1. minihubを起動する

```sh
cp dev/local-proxy/minihub.oidc-local.sample.json dev/local-proxy/minihub.oidc-local.json
chmod 600 dev/local-proxy/minihub.oidc-local.json
go build -o minihub ./cmd/minihub
./minihub -config dev/local-proxy/minihub.oidc-local.json
```

- `initialAdmin.password` を含む設定ファイルは権限が `0600` でないと起動しません。
- 主な設定値：`server.basePath` は `/hub`、`auth.provider.issuer` は `http://127.0.0.1:8088/hub`（issuerのパスは `basePath` と一致させる）、`secureCookie` は `false`（httpのため）です。
- データは `.tmp/oidc-local-data` に作られます。初期管理者は `admin`／`Password1234` です。

## 2. nginxを起動する

```sh
container run -d --rm --name minihub-nginx \
  -p 127.0.0.1:8088:80 \
  -v "$PWD/dev/local-proxy:/etc/nginx/conf.d:ro" \
  docker.io/library/nginx:stable-alpine
container logs -f minihub-nginx
```

`dev/local-proxy` ディレクトリを `conf.d` にマウントします。読み込まれるのは `*.conf` だけなので、JSONやREADMEは影響しません。`nginx.conf` を変更したら次のコマンドで再読み込みします。

```sh
container exec minihub-nginx nginx -t
container exec minihub-nginx nginx -s reload
```

## 3. 連携アプリを登録する

ブラウザで `http://127.0.0.1:8088/hub/admin#apps` を開き、`admin` でログインして「新規登録」から次の値で登録します。

| 項目 | 値 |
| --- | --- |
| クライアントID | `localapp` |
| 表示名 | `ローカル業務アプリ` |
| リダイレクトURI | `http://127.0.0.1:8088/app/auth/callback` |
| ログアウト後のリダイレクトURI | `http://127.0.0.1:8088/app/` |
| 「アプリ」メニューのURL | `/app/` |

保存すると表示されるクライアントシークレットを控えます。再表示できないため、なくした場合は「クライアントシークレットを再発行」を使います。シークレットはコミットやログ出力をしないでください。登録はデータディレクトリのDBに保存され、minihubを再起動しても残ります。

## 4. 業務アプリを起動する

業務アプリは `127.0.0.1:3000` で待ち受け、`/app/` 配下で動くようにします（nginxはパスを変えずに転送します）。

| 項目 | 値 |
| --- | --- |
| issuer | `http://127.0.0.1:8088/hub` |
| client_id | `localapp` |
| client_secret | 手順3のシークレット |
| redirect_uri | `http://127.0.0.1:8088/app/auth/callback` |
| post_logout_redirect_uri | `http://127.0.0.1:8088/app/` |

業務アプリはホスト上で動くので、トークンエンドポイントなどへのサーバー間通信も `http://127.0.0.1:8088/hub/...` でnginxに届きます。業務アプリをコンテナで動かす場合は、そのコンテナから見た `127.0.0.1` はコンテナ自身になるため、ホスト上で動かしてください。

## 5. 確認する

```sh
curl -s http://127.0.0.1:8088/hub/.well-known/openid-configuration
```

1. `issuer` が `http://127.0.0.1:8088/hub`、各エンドポイントが `http://127.0.0.1:8088/hub/oidc/...` になっていること。
2. ブラウザで `http://127.0.0.1:8088/hub/` にログインし、開発者ツールで `/hub/api/realtime` が `101 Switching Protocols` になること。
3. 「アプリ」メニューから `/app/` を開き、認可とコールバックを経てログインできること。2回目以降はminihubのログイン画面が出ないこと（シングルサインオン）。
4. 業務アプリのログアウト（`end_session` に `id_token_hint` を付ける）で `/app/` に戻ること。

## 停止

```sh
container stop minihub-nginx
```

minihubは `Ctrl+C` で停止します。転送用のDNS設定が不要になったら `sudo container system dns delete host.container.internal` で削除します。

## うまくいかないとき

| 症状 | 確認すること |
| --- | --- |
| `502 Bad Gateway` | minihub・業務アプリが起動しているか。DNS設定があるか（`container system dns ls`）。コンテナ内から `container exec minihub-nginx wget -qO- http://host.container.internal:8080/hub/login` で届くか |
| nginxが `host not found in upstream` で起動しない | `host.container.internal` のDNS設定。作成後に `container system stop` と `container system start` が必要な場合がある |
| 毎回ログイン画面になる、`login_required` が返る | `localhost` と `127.0.0.1` が混在していないか |
| `redirect_uri` のエラー | 管理画面の登録値と1文字単位で一致しているか（ポート、末尾の `/` を含む） |
| `invalid_client` | クライアントシークレットが最新か（再発行すると旧シークレットは即時に無効）。管理画面で「ログインを有効にする」がオンか |
| リアルタイム更新が届かない | nginxが `Host`、`Upgrade`、`Connection` を転送しているか |
| IDトークンの検証に失敗する | 時刻のずれは許容しないため、ホストの時刻同期 |
| 業務アプリのログイン状態が消える | Cookieはポートが違っても同じホストなら共有されるため、業務アプリのCookie名がminihubと衝突していないか |

minihubは `X-Forwarded-*` を読まないため、監査ログやログイン試行の制限ではクライアントがプロキシのアドレスとして記録されます。
