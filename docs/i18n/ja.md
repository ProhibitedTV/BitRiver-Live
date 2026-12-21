# BitRiver Live — クイックスタート

[English](../../README.md) · [Languages](README.md)

このガイドは入門部分の翻訳であり、マニュアル全体や UI の翻訳ではありません。英語版のドキュメントを正とします。

BitRiver Live は、運用者が管理する単一のサーバーでセルフホストするライブ配信プラットフォームです。配信者は OBS から RTMP で配信し、視聴者はチャンネルの検索、低遅延の動画視聴、チャット、フォロー、公開済み録画の視聴ができます。

![BitRiver Live — 日本語](../assets/screenshots/viewer-home.png)

## 準備

Git、Go 1.26 以降、Compose V2 対応の Docker、および十分なディスク容量が必要です。Windows 11 では WSL 2 と Linux コンテナを使用する Docker Desktop を利用してください。このガイドはローカル評価用です。インターネットへの公開前に Ubuntu ガイドを確認してください。

論理 CPU 4 個、メモリ 8 GiB、空き容量 20 GiB 以上を確保し、[プロジェクト指定の Go](../../.go-version) を使用してください。

## サーバーの選び方と上り回線の目安

最小要件は動作確認のための目安です。まずは 1 チャンネルで配信し、サーバーの**上り速度**を確認してください。既定の設定でローカルテストを行ったところ、安定時の 1080p 配信では視聴者 1 人あたり平均 6.20 Mbps を使用しました。視聴者が 10 人なら、上り 100 Mbps 以上を継続して使える回線で試してください。ピーク時でも帯域幅、CPU、メモリにそれぞれ 30% の余裕を持たせ、録画とバックアップ用の空き容量も別途確保します。

この結果は毎秒 15 フレームでの短時間の測定です。一般公開の前に、実際に使う回線とフレームレートで検証してください。詳しくは英語の[測定結果](../capacity.md)と[単一サーバーの運用ガイド](../production-single-host.md)をご覧ください。

## ソースから起動する（Linux、macOS、Git Bash）

```bash
git clone https://github.com/ProhibitedTV/BitRiver-Live.git
cd BitRiver-Live
go run ./cmd/bitriver env init --env-file ./.env
BITRIVER_LIVE_MODE=development ./scripts/quickstart.sh --image-source build
```

## PowerShell（Windows）

```powershell
git clone https://github.com/ProhibitedTV/BitRiver-Live.git
Set-Location BitRiver-Live
go run ./cmd/bitriver env init --env-file .\.env
.\scripts\verify-windows-docker.ps1 -Start
```

## 動作確認と配信

メールアドレスを入力するか、Enter キーでローカルの既定値を選択し、生成された `.env` を保管します。以下は他人から見えない端末で実行してください。2 番目のコマンドで管理者の初期パスワードが表示されます。

```sh
go run ./cmd/bitriver smoke --env-file ./.env
go run ./cmd/bitriver env admin --env-file ./.env --show-password
```

7 項目すべての成功 (7/7) を確認し、端末の認証情報で http://localhost:8080/admin にサインインします。認証アプリにシークレットを登録し、復旧コードを安全な場所に保管します。現在のコードを入力して **Verify** を選択します。

http://localhost:8080/viewer/creator/getting-started でチャンネルを作成します。OBS の **設定 → 配信** でカスタムサービスを選択し、RTMP URL と非公開のストリームキーを別々の欄に入力して配信を開始します。別のブラウザーセッションで http://localhost:8080/viewer からチャンネルを開き、映像、音声、チャット、配信停止後のオフライン表示を確認します。

データを残して停止するには次のコマンドを実行します。再起動時は同じ `.env` を使用し、最後の起動コマンドだけを再実行します。

```sh
docker compose --env-file .env -f deploy/docker-compose.yml down
```

## セキュリティと対応範囲

`.env`、パスワード、ストリームキーを公開しないでください。リリース候補は安定版ではありません。パッケージによる本番環境の対象は Ubuntu Server 24.04 amd64 です。高可用性やマネージドサービスは保証されません。署名済みリリース一式を検証し、実際のサーバーで動作確認してください。

## 原文ドキュメント（英語）

[README](../../README.md) · [Quickstart](../quickstart.md) · [Ubuntu](../installing-on-ubuntu.md) · [Release verification](../release-promotion.md) · [Security](../security.md) · [Operations](../operations.md)
