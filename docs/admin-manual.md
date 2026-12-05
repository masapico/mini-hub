# minihub 管理者向け操作マニュアル

プライベート・メッセージハブ `minihub` の導入、日常管理、および外部連携（Incoming Webhook）やAI連携の設定手順です。一般利用者の基本操作は[ユーザー向け操作マニュアル](user-manual.md)を参照してください。

## 初期設定と起動

1. `minihub.sample.json`を実際に使う`minihub.json`へコピーし、`initialAdmin.password`を8文字以上・UTF-8で72バイト以下の値に変更します。実設定ファイルには管理者だけがアクセスできるようにしてください。
2. `minihub -config minihub.json`で起動し、設定した管理者IDとパスワードでログインします。
3. 初期管理者の作成を確認したら、実設定ファイルから`initialAdmin`ブロックを削除します。

HTTP／HTTPSは設定で一方を選びます。`server.tls.enabled`を省略するか`false`にするとHTTPです。HTTPSでは`true`にし、`server.tls.certFile`と`server.tls.keyFile`へPEM形式の証明書と秘密鍵のパスを指定します。相対パスは設定ファイルの所在ディレクトリが基準です。ポートは`server.listenAddress`で指定します。HTTPSではSecure Cookieが自動で有効になります。リバースプロキシでHTTPSを終端する場合はSecure Cookieを明示的に有効にします。証明書の信頼設定、秘密鍵のアクセス権、証明書更新の手順は[HTTP／HTTPSの選択](#httphttpsの選択)を参照してください。証明書や秘密鍵が不正なら起動を中止します。

`notifications.osNotificationsEnabled`は省略時`true`です。`false`ではOS通知ボタンが無効になり、管理者設定による利用不可を表示します。利用者が以前ONにしていてもOS通知を停止します。アプリ内通知と未読表示は継続します。`true`でも利用者自身のON操作とブラウザの許可が必要です。OS通知の接続元と管理対象Edgeの設定は[ブラウザAPIを使ったOS通知の設定](browser-notifications.md)を参照してください。設定変更と証明書更新後はサービスを再起動し、開いている画面を再読み込みします。

## ビルドと初回起動

Go 1.27以降が必要です。macOS／Linuxでは次のようにビルドします。

```bash
go build -o minihub ./cmd/minihub
```

Windows PowerShellでは次のように準備します。

```powershell
go build -o minihub.exe ./cmd/minihub
Copy-Item minihub.sample.json minihub.json
```

`minihub.json`の`initialAdmin.password`を変更してから、`./minihub.exe -config minihub.json`で起動します。実設定はGit管理せず、管理者と実行アカウントだけが読み取れる権限にしてください。

### macOS／Linuxの初期設定

推奨セットアップはサンプル設定のコピーです。初期パスワードを記入した実設定はGit管理せず、所有者だけが読めるようにしてください。

```bash
cp minihub.sample.json minihub.json
chmod 600 minihub.json
```

`initialAdmin.password` を8文字以上・UTF-8で72バイト以下に変更して初回起動します。管理者作成後は `initialAdmin` ブロックを `minihub.json` から削除してください。

## 起動オプション・表示設定

設定ファイルを明示して起動する方法を推奨します。ビルド済みファイルから起動する場合:

```bash
./minihub -config minihub.json
```

ソースから起動する場合:

```bash
go run ./cmd/minihub -config minihub.json
```

`-config` には使用する設定ファイルのパスを指定します。設定ファイル内の相対的な `dataDir` は、設定ファイルの所在ディレクトリを基準に解決されます。設定変更後はサービスを再起動してください。

通常起動時のサーバーログは `server.dataDir/server.log` に JSON 形式で追記します。`-data` を指定した場合は、そのディレクトリの `server.log` に出力します。再起動時に既存のログは消去されず、ローテーションも行いません。設定を読み込めない場合やログファイルを開けない場合のエラーは、標準エラーに表示します。

接続数の推移記録は `server.dataDir/connection_counts.log` に JSON Lines 形式で定期追記します（デフォルト10分間隔）。`logging.connectionCounts.enabled` および `logging.connectionCounts.interval`（例: `"10m"`）で記録の有無や間隔を設定できます。また、Web画面上（左サイドバーのステータス付近）には現在チャットに接続中のユーザー数がリアルタイムに表示されます。

`-config` を省略した場合は、カレントディレクトリの `minihub.json` があれば自動的に読み込みます。明示した設定ファイルがない場合や、読み込んだ設定が不正な場合はエラーになります。

閉域内の他のパソコンから接続させる場合は、すべてのIPv4ネットワークインターフェースで待ち受ける`0.0.0.0:8080`を指定します。起動中の場合は一度停止してから実行してください。

```powershell
# Windows（PowerShell）
./minihub.exe -config minihub.json -addr 0.0.0.0:8080
```

```bash
# macOS／Linux
./minihub -config minihub.json -addr 0.0.0.0:8080
```

設定ファイルの`server.listenAddress`を`"0.0.0.0:8080"`と設定する方法がおすすめです。
コマンドで明示した`-addr`は設定ファイルの値より優先されます。ファイアウォールでは必要な閉域内の接続元からTCP 8080へのアクセスを許可します。他のパソコンからは、サーバー機のIPアドレスが`192.168.1.10`の場合、`http://192.168.1.10:8080/login`を開きます。

画面に表示するワークスペース名とログインフォームの案内文は、`minihub.json` の `ui` で設定できます。`workspaceTitle` は通常画面左上、ログイン画面のブランド名、ブラウザタイトルに反映されます。設定変更後はサービスを再起動してください。

```json
"ui": {
  "workspaceTitle": "xxチャット",
  "loginMessage": "社員idでログインしてください。"
}
```

共有フォルダーやファイルの案内方法は `features.networkPathMode` で設定します。既定の `copy` では、UNCパスをアイコン付きの共有場所として表示し、利用者がパスをコピーできます。

```json
"features": {
  "selfPasswordChange": true,
  "networkPathMode": "copy"
}
```

- `disabled`: 新しい共有パスの挿入を無効化します。過去の共有パスは読み取り可能な状態で表示します。
- `copy`: 共有パスを挿入でき、パスのコピーボタンを表示します。
- `open-and-copy`: コピーに加えて `file://` の「開く」を表示します。管理されたブラウザ環境でだけ使用してください。

通常のHTTP/HTTPSリンクはどのモードでも利用できます。設定変更後はサービスを再起動してください。

明示した `-addr`、`-data`、`-base-path`、`-secure-cookie` は設定ファイルの値より優先されます。ただし、minihub自身のHTTPS待ち受けではSecure Cookieを必ず有効にします。設定を指定しない場合の既定値は、待受アドレスが `127.0.0.1:8080`、データディレクトリが `./data` です。別端末から接続させる場合は、ファイアウォールやリバースプロキシを適切に設定したうえで待受アドレスを変更してください。

## リバースプロキシとベースパス

既存のWebサーバーに相乗りし、`https://myhost.com/hub/` で公開する場合は、`minihub.json` の `server` に `basePath` を指定します。HTTPSをnginxで終端する例です。

```json
"server": {
  "listenAddress": "127.0.0.1:8080",
  "basePath": "/hub",
  "dataDir": "data",
  "secureCookie": true,
  "sessionTTL": "12h"
}
```

`basePath` の省略、空文字列、`"/"` はドメイン直下での公開です。`"/hub/"` は `"/hub"` に正規化します。`"/apps/chat"` のような複数階層も使用できます。各階層には半角英数字と `.`、`_`、`~`、`-` を使用でき、空の階層、`.` と `..` だけの階層、クエリ、フラグメント、パーセントエンコードは指定できません。不正な値は起動時にエラーになります。

CLIでは `./minihub -config minihub.json -base-path /hub` と指定できます。明示した `-base-path` は設定ファイルより優先され、`-base-path=""` でドメイン直下へ戻せます。変更後はサービスを再起動し、画面を再読み込みしてください。

nginxの `http` コンテキストに次の `map` を追加します。

```nginx
map $http_upgrade $minihub_connection_upgrade {
    default upgrade;
    ''      close;
}
```

証明書を設定済みの `myhost.com` のHTTPS `server` ブロックに、次の `location` を追加します。

```nginx
location = /hub {
    return 308 /hub/$is_args$args;
}

location ^~ /hub/ {
    proxy_pass http://127.0.0.1:8080;
    proxy_http_version 1.1;
    proxy_set_header Host $http_host;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_set_header Upgrade $http_upgrade;
    proxy_set_header Connection $minihub_connection_upgrade;
    proxy_read_timeout 180s;
    client_max_body_size 70m;
}
```

`proxy_read_timeout` は、AIキャンバスがAIの回答を待つ時間（AIアカウントの `timeout`、省略時は120秒）に30秒を加えた値以上にします。既定値の60秒のままだと、回答に時間がかかるAI（RAGなど）への問い合わせが、minihubやAI側でエラーにならないまま `504 Gateway Time-out` になります。`timeout` を延ばす場合は、この値も合わせて延ばしてください。WebSocket接続には、サーバーから定期的に送る通信があるため、この値の影響はありません。

`proxy_pass` の宛先には末尾の `/` を付けず、`/hub/` を保ったまま転送します。例えば `/hub/api/me` はminihubにも `/hub/api/me` として届く必要があります。ベースパスは設定値を使用し、`X-Forwarded-Prefix` からは推測しません。`Host` は外部のホスト名・ポートを保持し、`Upgrade` と `Connection` はWebSocket接続のために転送します。nginxの仕様は [proxy_pass](https://nginx.org/en/docs/http/ngx_http_proxy_module.html#proxy_pass) と [WebSocket転送](https://nginx.org/en/docs/http/websocket.html) を参照してください。

AIへの添付ファイルは、テキストを抽出せずファイル本体のまま送信します（1ファイル20 MB・合計50 MBまで）。チャンネルとスレッドでは添付時に1ファイルずつアップロードし、AIキャンバスでは送信時にBase64で埋め込んだJSONとして送るため、元のサイズの約1.34倍（合計50 MBなら約67 MB）になります。nginxの `client_max_body_size` は既定値が1 MBで、これを超えるリクエストはminihubに届く前に `413 Request Entity Too Large` になります。文字数が少ない資料でも、画像を含むPDFやOffice文書は数MBになることがあるため、添付を使う場合は `70m` 以上を指定します。nginx以外のリバースプロキシやWAFを経由する場合も、同様にリクエスト本文のサイズ上限を確認してください。nginxの仕様は [client_max_body_size](https://nginx.org/en/docs/http/ngx_http_core_module.html#client_max_body_size) を参照してください。

利用者は `https://myhost.com/hub/` または `/hub/login` へアクセスします。予定調整一覧は `/hub/schedules`、詳細は `/hub/schedules/<ID>`、APIは `/hub/api/...`、WebSocketは `/hub/api/realtime` です。ローカルの待受先へ直接接続する場合も `http://127.0.0.1:8080/hub/` のようにベースパスを付けます。ベースパス外のURLは404になります。

セッションCookieの送信範囲は `/hub/` に限定します。ブラウザの表示設定・通知履歴・通知用Web Locksもベースパスごとに分けます。ドメイン直下では従来の保存キーを維持します。ベースパスを変更した場合は、新しいURLで再ログインし、表示設定やOS通知のON/OFFを設定し直してください。チャットデータの移行は不要です。

## ログインとセッション

起動後、ブラウザで次のURLを開きます。

```text
http://127.0.0.1:8080/login
```

未認証で `/` を開いた場合も `/login` へ移動します。初回起動で登録したユーザーIDとパスワードを入力してください。ログイン後の通常画面にはログイン用パスワード欄を含めず、画面左上のログアウトアイコンから別ユーザーへ切り替えられます。

ログインセッションの有効期間は12時間です。セッションはデータディレクトリの `sessions/` に保存されるため、有効期間内であればサーバーを再起動してもログイン状態が維持されます。ブラウザへ渡す生のセッショントークンはファイルへ保存しません。

起動時、HTTP受付前に期限切れセッションを削除し、削除件数をログへ記録します。破損・期限欠落ファイルは保持し、読み込み・削除失敗は警告として記録して起動を継続します。定期掃除は行わないため、連続稼働中に期限切れになったファイルは、ログアウトなどの個別削除または次回起動時に整理されます。

## HTTP／HTTPSの選択

minihub自身でHTTPSを待ち受ける場合は、設定ファイルの `server` に次の項目を設定します。

```json
"listenAddress": ":8443",
"tls": {
  "enabled": true,
  "certFile": "certs/server.crt",
  "keyFile": "certs/server.key"
}
```

`server.tls` の省略、または `enabled: false` では従来どおりHTTPで待ち受けます。HTTPとHTTPSのどちらか一方を選択し、同時待ち受けやHTTPからの自動リダイレクトは行いません。ポートは `listenAddress`（または `-addr`）で明示します。HTTPS例のURLは `https://<サーバー名>:8443/login` です。最低TLSバージョンは1.2です。

証明書と秘密鍵はPEM形式で用意します。証明書ファイルには必要な中間証明書も含めてください。相対パスは設定ファイルの所在ディレクトリを基準に解決されます。証明書の名前が利用するサーバー名と一致し、有効期間内であり、組織のCAが利用者端末で信頼されていることを確認してください。秘密鍵はサービスの実行アカウントと管理者だけが読めるように権限を制限します。

証明書・秘密鍵の欠落、読み取り失敗、形式不正、組み合わせ不一致では起動を中止し、HTTPには切り替えません。証明書を自動発行・自動更新する機能はありません。設定変更や証明書更新後はサービスを再起動し、開いている画面を再読み込みしてください。証明書が利用できなくても停止・保存期間の管理コマンドは実行できます。

minihub自身がHTTPSで待ち受ける場合は、セッションCookieの `Secure` 属性を必ず有効にします。`secureCookie: false` や `-secure-cookie=false` でも無効にはできません。リバースプロキシでHTTPSを終端し、minihubがHTTPで待ち受ける場合は、従来どおり `server.secureCookie: true` または `-secure-cookie` を指定します。

## 管理画面

管理機能はチャット画面とは別のページ `/admin`（ベースパス配備では `/hub/admin`）にまとめています。チャット画面左下の「管理画面」リンク（管理者だけに表示）から、管理画面を別のタブで開きます。管理画面の左のメニューで「ユーザー」「グループ」「アプリ権限」「チャンネル」「AI連携」「Webhook」「連携アプリ」を切り替えます。

選んだ項目はURL（例: `/admin#groups/sales`）に残るため、再読み込みやブラウザの「戻る」でも同じ画面に戻れます。URLを共有すれば、別の管理者も同じ項目を開けます。管理者以外が `/admin` を開くとチャット画面へ移動します。

チャンネルのメンバー編集を保存せずに別の画面へ移るとき、また作成直後のWebhook URLを表示したまま移るときは、確認が表示されます。

ユーザー・グループ・管理設定の変更、ログインの成功・失敗、ログアウト、連携アプリへのトークン発行は、`audit: ` で始まる行としてサーバーログに記録されます。記録されるのは操作者ID・対象のID・結果などで、パスワードやメッセージ本文は記録されません。

## グループ管理とアプリ権限

グループには2つの種別があり、管理画面では別のメニューで管理します。データとしてはどちらも同じグループで、APIでは `kind` で区別します。

- **グループ（所属グループ・課・係）**: 左メニューの「グループ」で管理します。チャンネルの参加グループに指定でき、`@group:` メンションの宛先になります。
- **アプリ権限（ロール・役割グループ）**: 左メニューの「アプリ権限」で管理します。連携アプリへのログインを許可する対象（`allowedGroups`）や、連携アプリ内の権限に使います。チャンネルの参加グループやメンションの宛先には使えません。

1. 「グループ」の「新規作成」、または「アプリ権限」の「ロールを作成」で、IDと表示名を登録します。種別は、作成したメニューで決まります。
2. 一覧から選び、「ユーザーを追加」から所属ユーザーを選択します。所属の解除や表示名の変更もこの画面で行います。
3. グループの詳細では「割当チャンネル」を、ロールの詳細では「このロールでログインできる連携アプリ」を確認します。

グループIDには半角英数字、表示名には日本語を使えます。IDは変更できません。削除すると、ユーザーの所属とチャンネルへの割当も解除されます。確認画面の影響件数を見てから実行してください。

種別は、詳細画面の「ロールに変更」／「所属グループに変更」で切り替えます。所属ユーザーはそのまま引き継ぎます。チャンネルに割り当て中のグループはロールに変更できないため、先にチャンネルの参加グループから外してください。別のメニューのURL（例: ロールを `/admin#groups/hrns-admin` で開いた場合）は、種別に合うメニューに切り替えて表示します。

## ユーザー管理

1. 管理画面の「ユーザー」で「新規登録」または「一括登録」を選びます。初期パスワード、権限、初期所属グループ、アプリ権限（ロール）、メールアドレス（任意）を指定します。一括登録は1行に「ID ⇥ 表示名 ⇥ パスワード ⇥ 権限 ⇥ グループ ⇥ メール」をタブ区切りで書きます。グループ列には所属グループとロールのIDを区別せずに書けます。4列目以降は省略できます。
2. 登録済みユーザーを選ぶと、表示名・メールアドレス・パスワード・権限・所属グループ・アプリ権限（ロール）・ログインの有効／無効を変更できます。パスワードを変えないときは新しいパスワード欄を空欄にします。所属グループとロールはそれぞれ複数選択の一覧で選び、保存すると各グループ・ロールのメンバーに反映されます。

ユーザーIDは変更できません。最後の有効な全体管理者を無効化・一般ユーザーへ変更する操作は拒否されます。

メールアドレスは任意です。持っていない利用者は空欄のままで構いません。連携アプリには参考情報として渡し、利用者の識別にはユーザーIDを使います。

## チャンネル管理

1. 管理画面の「チャンネル」→「新しいチャンネル」で表示名・ID・公開範囲を指定します。公開チャンネルにはユーザーが自由に参加でき、非公開チャンネルは設定された参加者だけが利用できます。
2. 作成後、一覧から対象を選び、「個別参加メンバー」「参加グループ」「チャンネル管理者」を設定します。追加や解除を行ったら、最後に「変更を保存」を押します。
3. 「基本設定」で表示名・公開範囲を変更できます。使わなくなったチャンネルは「アーカイブ」、再開時は「復元」を選びます。

グループ経由の参加者は、個別参加を解除しても利用を続けられます。チャンネル管理者を交代するときは後任を追加してから前任を外してください。アーカイブでは履歴は削除されません。

全体管理者以外にも、委任されたチャンネル管理者は担当チャンネルの参加者を管理できます。投稿・アンケート・公開済み予定調整の「取り消す」は保存データの物理削除ではありません。

チャンネル管理画面では「個別参加メンバー」「参加グループ」「チャンネル管理者」のタブで設定済み一覧を切り替え、名前・IDで検索、昇順で並べ替えできます。「追加」から候補を複数選択し、最後に「変更を保存」で反映します。個別参加メンバーには公開チャンネルへ自分で参加したユーザーも含みます。個別参加を解除しても、参加グループ経由の参加は継続します。

アーカイブしたチャネルは通常一覧から消え、履歴・投稿・既読・リアクション・予定調整へアクセスできなくなります。関連データは削除されず、復元すると再び利用できます。アーカイブ中も同じチャネルIDは再利用できません。

## バックアップと復元

SQLite の `VACUUM INTO` を利用し、**サーバーを停止することなく、稼働中のまま安全にトランザクション整合性のあるバックアップスナップショットを取得**できます。

### 1. ホットバックアップコマンド (`minihub backup`)

minihub には稼働中バックアップ専用のサブコマンドが備わっています。

```powershell
./minihub.exe backup -config minihub.json -out C:\backup\temp\minuhub.db
```

- `-config`：設定ファイルパス（既定値: `minihub.json`）。設定内の `server.dataDir` からソースDBを特定します。
- `-data`：データディレクトリを明示する場合に指定します（`-config` より優先）。
- `-out`：出力先SQLiteファイルパス（**必須**）。出力先の親ディレクトリが存在しない場合は自動作成されます。

稼働中の WAL ログに記録された未チェックポイントの書き込みデータも含め、単一の完全な `minuhub.db` として抽出されます。

### 2. S3 バックアップスクリプト ([scripts/backup.ps1](../scripts/backup.ps1))

稼働中バックアップの取得から、マーカー `storage.json` の同封、ZIP 圧縮、AWS S3 への暗号化アップロード、一時ファイルのクリーンアップまでを自動化する PowerShell スクリプトを提供しています。

```powershell
powershell.exe -ExecutionPolicy Bypass -NoProfile -File "C:\minihub\scripts\backup.ps1" `
    -AppDir "C:\minihub" `
    -ConfigFile "minihub.json" `
    -BucketName "my-backup-bucket" `
    -S3Prefix "minihub" `
    -Region "ap-northeast-1" `
    -SSE "AES256"
```

- `-AppDir`：minihub の配置ディレクトリ（既定値: `C:\minihub`）。
- `-ConfigFile`：設定ファイル名（既定値: `minihub.json`）。
- `-BucketName`：アップロード先の AWS S3 バケット名。
- `-S3Prefix`：S3 オブジェクトキーのプレフィックス（既定値: `minihub`）。
- `-Region`：AWS リージョン（既定値: `ap-northeast-1`）。
- `-SSE`：暗号化方式。S3 マネージドキーは `AES256`、KMS は `aws:kms`。

処理の進捗と結果はコンソールおよび `logs/backup.log` に追記されます。

#### タスクスケジューラへの登録
Windows タスクスケジューラで定期自動実行する場合の設定：
- **全般タブ**:
  - 「ユーザーがログオンしているかどうかにかかわらず実行する」
  - **「最上位の特権で実行する」にチェック**
- **操作タブ**:
  - プログラム/スクリプト: `powershell.exe`
  - 引数の追加: `-ExecutionPolicy Bypass -NoProfile -File "C:\minihub\scripts\backup.ps1" -AppDir "C:\minihub" -BucketName "my-backup-bucket"`
  - 開始: `C:\minihub`

### 3. バックアップからの復元（リストア）手順

バックアップ ZIP アーカイブ内には、整合性スナップショット `minuhub.db` と保存方式マーカー `storage.json` が格納されています。

1. **サーバーの停止**:
   実行中のターミナルで `Ctrl+C`、または以下のコマンドで停止します。
   ```powershell
   ./minihub.exe stop -config minihub.json -wait 60s
   ```
2. **既存データの退避**:
   `server.dataDir`（例: `C:\minihub\data`）の中身を別の場所（例: `C:\minihub\data.bak`）へ退避し、データディレクトリを空にします。
3. **バックアップアーカイブの展開**:
   S3 からダウンロードしたバックアップ ZIP（`minihub_YYYYMMDD_HHMMSS.zip`）を展開し、その中の `minuhub.db` と `storage.json` をデータディレクトリへ配置します。
4. **サーバーの起動**:
   ```powershell
   ./minihub.exe -config minihub.json
   ```
5. **動作確認**:
   ブラウザからアクセスし、ユーザーやチャンネル履歴、添付・リアクション等のデータが正しく復元されていることを確認します。

古い投稿の物理削除は、サービス停止中に `minihub retention -config minihub.json -policy` または `-before YYYY-MM-DD` で対象件数を確認し、`-apply` を付けて実行します。実行前にバックアップスクリプト等でスナップショットを必ず取得してください。境界と中断時の再実行方法は[投稿の物理削除](retention-proposal.md)を参照してください。

## AI連携設定

管理画面の「AI連携」から、OpenAI互換Chat Completions APIの接続先を登録・管理できます。llama.cppやOpenAIなどへ接続でき、サーバー再起動不要で即時反映されます。

1. 管理画面の「AI連携」→「新規登録」を押します。
2. **ID**（英数字・`_`・`-`、1〜61文字）、**表示名**、**エンドポイントURL**（完全なURL）、**モデル名**を入力します。
3. 必要に応じて**APIトークン・APIキー**（Bearerトークン）または**環境変数名**、**タイムアウト**（省略時120秒）、**システムプロンプト**を設定します。
4. **OpenAI互換パラメータ**: 任意で**Temperature**（0.0〜2.0）、**Top P**（0.0〜1.0）、**最大トークン数**（Max Tokens）を設定できます。空欄の場合は接続先モデルの既定値を使用します。
5. **利用許可グループ**: 未選択の場合はすべてのユーザーが利用できます。特定のグループを選択すると、そのグループに所属するユーザーおよび管理者のみが利用可能になります。
6. 「保存」を押して登録します。

登録済みAIを選択すると、表示名・有効状態・接続先URL・モデル名・利用許可グループ・OpenAIパラメータ・システムプロンプトの編集や、AIの削除が行えます。APIトークンは既存設定を変更しない場合は空欄のまま保持されます（ブラウザには平文で返されません）。

全チャンネルで投稿権限およびAI利用権限を持つユーザーが利用でき、非公開チャンネルの内容も設定先へ送信されます。通常投稿からはその投稿のみ、スレッドからは親投稿と呼び出しまでの返信を送信します。取り消された本文とAIのエラー通知は除外します。呼び出し先AIの回答は`assistant`、人と別AIは投稿者情報付きの`user`として送信します。上限は親投稿込み1,000件・指示文を含む依頼JSON 1 MiB（添付ファイル付き依頼時は70 MiB）です。回答本文は16 KiB以内です。

同時実行4件・待機32件で、自動再送と再起動後の再開はありません。非ストリーミングのテキスト回答を取得し、空の回答や不正な応答は定型エラーとして通知します。推論（thinking）モデルでは、思考過程だけで最大トークン数に達して回答が空になることがあるため、最大トークン数は思考過程と回答を合わせて足りる値にしてください。回答が空になる場合の確認手順は[AI連携](ai.md#回答が空になる場合の接続先での確認事項)を参照してください。タイムアウトでも外部で回答生成済みの場合があります。AI用の`ai_`接頭辞は人ユーザーに使用できず、AI有効化時に既存ユーザーとの衝突を検査します。

AI設定はSQLiteスキーマv6（`ai_accounts`テーブルおよび`ai_account_groups`ビュー）に保存されます。事前に停止してデータディレクトリ全体をバックアップし、旧バイナリへ戻す場合は更新前バックアップを使用してください。llama.cppの起動例とHTTP契約は[AI連携](ai.md)を参照してください。

## Webhook設定（Incoming Webhook）

管理画面の「Webhook」から、外部システムや監視ツールから特定チャンネルへ自動投稿するためのIncoming Webhookを管理できます。

1. 管理画面の「Webhook」を開きます。
2. 「新規作成」を選び、**表示名**（チャット上の送信者名、100文字以内）、**投稿先チャンネル**（必須）、任意の**説明**を入力します。
3. 「作成する」を押すとWebhookが登録され、専用のWebhook URLと、即座に実行できる `cURL` および `PowerShell` のサンプルコードが表示されます。「URLをコピー」「cURLをコピー」「PowerShellをコピー」ボタンでクリップボードへ保存できます。
4. 登録済みWebhookを選択すると、表示名・投稿先チャンネル・説明・有効状態の変更や、「トークン再生成」「削除」が行えます。トークン再生成を行うと旧トークンは即時失効します。

WebhookメッセージはSlack互換ペイロード（`{"text": "...", "attachments": [...]}`）やプレーンテキストを受け付けます。リクエストに `threadRootSeq` を含めるとスレッドへの返信として投稿されます。過負荷防止のため、1秒あたり5件・1分あたり60件のレート制限が適用されます。

## 業務アプリのログイン連携（OpenID Connect）

minihubをOpenID Connectプロバイダー（OP）にすると、同じホストに置いた業務アプリ（mini-aigw、duckhrnsなど）がminihubのユーザーIDとパスワードでログインできます。minihubにログイン済みなら、業務アプリを開いてもパスワードを再入力しません。

### 前提

- minihubと業務アプリを同じホスト名で公開します（例: `https://portal.example.lg.jp/hub` と `https://portal.example.lg.jp/hrns`）。別のホスト名に置いた業務アプリには対応しません。
- `issuer` はminihubの公開URLで、パスは `server.basePath` と同じにします。httpsが必要です（開発用に `127.0.0.1`／`localhost` のhttpは使えます）。

### 手順

1. 業務アプリごとにクライアントシークレットを作ります。表示された平文のシークレットは業務アプリの設定に、`secretHash` はminihubの設定に使います。平文は再表示できません。

   ```bash
   ./minihub oidc-client-secret
   ```

2. `minihub.json` に `auth` を追加します。

   ```json
   "auth": {
     "mode": "provider",
     "provider": {
       "issuer": "https://portal.example.lg.jp/hub",
       "idTokenTTL": "5m",
       "clients": [{
         "id": "hrns",
         "name": "duckhrns",
         "secretHash": "$2a$10$...",
         "redirectUris": ["https://portal.example.lg.jp/hrns/auth/callback"],
         "postLogoutRedirectUris": ["https://portal.example.lg.jp/hrns/"],
         "launchUrl": "/hrns/",
         "description": "SOP に沿った業務データ処理",
         "allowedGroups": ["shuno", "hrns-admin"]
       }]
     }
   }
   ```

   | 項目 | 内容 |
   | --- | --- |
   | `mode` | `local`（既定。連携しない）または `provider` |
   | `issuer` | minihubの公開URL（末尾の `/` なし） |
   | `idTokenTTL` | IDトークン・アクセストークンの有効期間。1分〜1時間、既定5分 |
   | `clients[].id` | クライアントID。半角英数字で始め、半角英数字・`_`・`-` の1〜64文字 |
   | `clients[].name` | ログイン画面と「アプリ」メニューに出す名前 |
   | `clients[].secretHash` | `oidc-client-secret` が表示したbcryptハッシュ |
   | `clients[].redirectUris` | 業務アプリのコールバックURL。完全一致で照合します |
   | `clients[].postLogoutRedirectUris` | ログアウト後に戻るURL（省略可） |
   | `clients[].launchUrl` | 「アプリ」メニューから開くURL。`/` で始まるパスかhttpsのURL。省略するとメニューに出しません |
   | `clients[].description` | メニューのツールチップ（省略可） |
   | `clients[].allowedGroups` | ログインを許可するグループ・ロールのID（どちらでも可。通常は「アプリ権限」のロール）。省略すると全員 |

3. minihubを再起動します。設定に誤りがあると、項目名を示して起動を中止します。起動時にOPの署名鍵が自動で作られ、データベースに保存されます。
4. 業務アプリに次を設定します。

   | 業務アプリ側の項目 | 値 |
   | --- | --- |
   | Issuer／Discovery URL | `issuer`（`<issuer>/.well-known/openid-configuration`） |
   | クライアントID／シークレット | 手順1・2の値 |
   | スコープ | `openid profile groups`（メールアドレスも使う場合は `email` を追加） |
   | PKCE | `S256`（必須） |
   | 利用者の識別 | `sub`（minihubのユーザーID）。`email` は持たない利用者がいるため、識別に使わない |

5. 管理画面の「連携アプリ」で、登録内容（シークレットを除く）を確認します。

### 利用者から見た動き

- `launchUrl` を設定し、`allowedGroups` を満たす利用者のチャット画面には、サイドバーに「アプリ」が表示されます。リンクは新しいタブで開きます。
- 業務アプリのURLを直接開いた場合や、チャンネルに投稿された業務アプリのリンクを開いた場合は、未ログインならminihubのログイン画面（「ログイン後、duckhrns に移動します」）を経て業務アプリに戻ります。
- `allowedGroups` を満たさない利用者は、業務アプリに `access_denied` が返ります。
- 業務アプリからログアウトすると、minihubのセッションも終了します。

### 注意事項

- ユーザーの無効化やパスワード変更は、minihubのセッションに直ちに反映されます。発行済みのIDトークンと業務アプリ側のセッションは、それぞれの期限まで残ります。
- 署名鍵（秘密鍵）はデータベースに保存されるため、バックアップにも含まれます。バックアップファイルは機密情報として保管してください。
- クライアントの追加・変更は設定ファイルで行い、再起動で反映します。
