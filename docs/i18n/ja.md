# BitRiver Live — クイックスタート

[English](../../README.md) · [Languages](README.md)

このガイドは入門部分の翻訳であり、マニュアル全体や UI の翻訳ではありません。英語版のドキュメントを正とします。

BitRiver Live は、運用者が管理する単一のサーバーでセルフホストするライブ配信プラットフォームです。配信者は OBS から RTMP で配信し、視聴者はチャンネルの検索、低遅延の動画視聴、チャット、フォロー、公開済み録画の視聴ができます。

![BitRiver Live — 日本語](../assets/screenshots/viewer-home.png)

## 準備

Git、Go 1.26 以降、Compose V2 対応の Docker、および十分なディスク容量が必要です。Windows 11 では WSL 2 と Linux コンテナを使用する Docker Desktop を利用してください。このガイドはローカル評価用です。インターネットへの公開前に Ubuntu ガイドを確認してください。

## ソースから起動する（Linux、macOS、Git Bash）

```bash
git clone https://github.com/ProhibitedTV/BitRiver-Live.git
cd BitRiver-Live
cp deploy/.env.example .env
go run ./cmd/bitriver env init --env-file ./.env
BITRIVER_LIVE_MODE=development ./scripts/quickstart.sh --image-source build
go run ./cmd/bitriver smoke --env-file ./.env
```

## PowerShell（Windows）

```powershell
git clone https://github.com/ProhibitedTV/BitRiver-Live.git
Set-Location BitRiver-Live
Copy-Item deploy\.env.example .env
go run ./cmd/bitriver env init --env-file .\.env
.\scripts\verify-windows-docker.ps1 -Start
```

## 動作確認と配信

http://localhost:8080/viewer で視聴画面を、http://localhost:8080/admin で管理画面を開きます。ログイン後、Creator setup でチャンネルを作成し、OBS の別々の欄に RTMP URL とストリームキーを入力します。別のブラウザーセッションでチャンネルを開き、映像、音声、チャット、配信停止後のオフライン状態を確認します。

## セキュリティと対応範囲

`.env`、パスワード、ストリームキーを公開しないでください。リリース候補は安定版ではありません。パッケージによる本番環境の対象は Ubuntu Server 24.04 amd64 です。高可用性やマネージドサービスは保証されません。署名済みリリース一式を検証し、実際のサーバーで動作確認してください。

## 原文ドキュメント（英語）

[README](../../README.md) · [Quickstart](../quickstart.md) · [Ubuntu](../installing-on-ubuntu.md) · [Release verification](../release-promotion.md) · [Security](../security.md) · [Operations](../operations.md)
