# BitRiver Live — 快速入门

[English](../../README.md) · [Languages](README.md)

本指南仅为入门部分的译文，并非完整手册或界面翻译。以英文文档为准。

BitRiver Live 是一个由运营者管理、在单台服务器上自托管的直播平台。创作者通过 OBS 和 RTMP 推流；观众可以发现频道、观看低延迟视频、聊天、关注创作者以及观看已发布的录像。

![BitRiver Live — 简体中文](../assets/screenshots/viewer-home.png)

## 开始之前

需要 Git、Go 1.26 或更高版本、支持 Compose V2 的 Docker，以及充足的磁盘空间。Windows 11 请使用基于 WSL 2 和 Linux 容器的 Docker Desktop。本指南仅用于本地评估；对互联网开放服务前请阅读 Ubuntu 安装指南。

## 从源代码启动（Linux、macOS 或 Git Bash）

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

## 验证与直播

访问 http://localhost:8080/viewer 打开观看页面，访问 http://localhost:8080/admin 打开控制中心。登录后，在 Creator setup 中创建频道，将 RTMP 地址与推流密钥分别填入 OBS 对应字段。使用另一个浏览器会话打开频道，检查视频、音频、聊天以及停止推流后的离线状态。

## 安全与支持范围

切勿公开 `.env`、密码或推流密钥。候选版本不等于稳定版本。生产环境安装包的目标平台为 Ubuntu Server 24.04 amd64；不承诺高可用性或托管服务。请验证签名发布集，并在自己的服务器上完成验收。

## 英文原始文档

[README](../../README.md) · [Quickstart](../quickstart.md) · [Ubuntu](../installing-on-ubuntu.md) · [Release verification](../release-promotion.md) · [Security](../security.md) · [Operations](../operations.md)
