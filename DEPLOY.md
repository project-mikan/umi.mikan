# 本番への自動デプロイ

`main` にマージすると `.github/workflows/900_build.yml` がイメージをビルドし、続けて本番サーバー（`192.168.37.112`、LAN 内のみ）にデプロイする。

```
GitHub Actions ─(Tailscale / OIDC)→ サブネットルーター ie-docker ─(LAN)→ 本番サーバーで infra/prod/deploy.sh
```

| 項目 | 内容 |
|---|---|
| Tailscale の認証 | OIDC（Workload identity federation）。長期間有効なキーを GitHub に置かない |
| 接続経路 | `ie-docker` が広告する `192.168.37.0/24`。本番サーバーに Tailscale は不要 |
| SSH 鍵の権限 | `authorized_keys` の `restrict,command=` により `infra/prod/deploy.sh` の実行だけ |
| デプロイの処理 | `git pull` → `docker compose pull` → `docker compose up -d --remove-orphans` |

## 初回設定

### 1. Tailscale のアクセス制御

[Access controls](https://console.tailscale.com/admin/acls) に次を足す。

```json
"tagOwners": { "tag:ci-web": ["autogroup:admin"] },
"grants": [
  { "src": ["autogroup:member"], "dst": ["*"], "ip": ["*"] },
  { "src": ["tag:ci-web"], "dst": ["192.168.37.112"], "ip": ["tcp:22"] }
],
"tests": [
  {
    "src": "tag:ci-web",
    "accept": ["192.168.37.112:22"],
    "deny": ["192.168.37.112:2008", "192.168.37.1:80", "192.168.37.1:443"]
  }
]
```

`tests` は、GitHub Actions から本番サーバーの SSH 以外に届くルールになっていると、保存時にエラーにするためのもの。

初期設定の `"src": ["*"]` のルールが残っていると GitHub Actions から tailnet の全端末と、`ie-docker` が中継する家の LAN 全体に届くため、上の `autogroup:member` のルールに置き換える。タグを付けた端末が他にある場合は、その端末用のルールも足す。

### 2. Tailscale の OIDC 認証情報

[Trust credentials](https://console.tailscale.com/admin/settings/trust-credentials) で Credential → OpenID Connect を選んで作る。

| 項目 | 値 |
|---|---|
| Issuer | GitHub（`https://token.actions.githubusercontent.com`） |
| Subject | `repo:project-mikan/umi.mikan:environment:production` |
| Scope | Auth Keys の書き込み（`auth_keys`） |
| Tags | `tag:ci-web` |

表示された Client ID と Audience を 4 で使う。

### 3. デプロイ用の SSH 鍵

手元で鍵を作る。

```bash
ssh-keygen -t ed25519 -N "" -C umi-mikan-deploy -f ~/.ssh/umi_mikan_deploy
```

本番サーバーで `git pull` して `infra/prod/deploy.sh` を取り込み、`/root/.ssh/authorized_keys` に次の1行を足す（末尾は `umi_mikan_deploy.pub` の中身）。

```
restrict,command="/root/umi.mikan/infra/prod/deploy.sh" ssh-ed25519 AAAA... umi-mikan-deploy
```

`compose-prod.yml` の `${TUNNEL_TOKEN}` などをシェルの環境変数で渡している場合は、`/root/umi.mikan/.env` に移す。SSH 経由では対話シェルの設定が読み込まれないため、未設定の変数があると `deploy.sh` はコンテナに触れずに失敗する。

LAN 内の手元の端末から実行し、デプロイが最後まで通ることを確かめる（実際にデプロイされる）。

```bash
ssh -T -o IdentitiesOnly=yes -i ~/.ssh/umi_mikan_deploy root@192.168.37.112
```

### 4. GitHub の environment と secrets

`production` environment を作り、`main` からしか使えないようにする。

```bash
echo '{"deployment_branch_policy":{"protected_branches":false,"custom_branch_policies":true}}' | gh api -X PUT repos/project-mikan/umi.mikan/environments/production --input -
gh api -X POST repos/project-mikan/umi.mikan/environments/production/deployment-branch-policies -f name=main
```

```bash
gh secret set TS_OAUTH_CLIENT_ID --env production
gh secret set TS_AUDIENCE --env production
gh secret set DEPLOY_SSH_KEY --env production < ~/.ssh/umi_mikan_deploy
ssh-keyscan -t ed25519 192.168.37.112 | gh secret set DEPLOY_KNOWN_HOSTS --env production
```

## 自動では行われないこと

| 変更 | 必要な作業 |
|---|---|
| `schema/` | DB への適用。新しいコードが新しいスキーマを前提にする場合は、マージ前に適用する |
| `compose-prod.example.yml` | git 管理外の `compose-prod.yml` への反映 |
| `monitoring/` の設定 | 該当コンテナの再起動。マウントしたファイルの中身が変わっても `up -d` では再起動されない |

## 失敗したとき

Actions の画面で失敗したジョブを再実行するか、本番サーバーで `/root/umi.mikan/infra/prod/deploy.sh` を直接実行する。
