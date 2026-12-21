# BitRiver Live — 快速入门

[English](../../README.md) · [Languages](README.md)

本指南仅为入门部分的译文，并非完整手册或界面翻译。以英文文档为准。

BitRiver Live 是一个由运营者管理、在单台服务器上自托管的直播平台。创作者通过 OBS 和 RTMP 推流；观众可以发现频道、观看低延迟视频、聊天、关注创作者以及观看已发布的录像。

![BitRiver Live — 简体中文](../assets/screenshots/viewer-home.png)

## 开始之前

需要 Git、Go 1.26 或更高版本、支持 Compose V2 的 Docker，以及充足的磁盘空间。Windows 11 请使用基于 WSL 2 和 Linux 容器的 Docker Desktop。本指南仅用于本地评估；对互联网开放服务前请阅读 Ubuntu 安装指南。

请至少准备 4 个逻辑 CPU、8 GiB 内存和 20 GiB 可用空间。使用[项目指定的 Go 版本](../../.go-version)。

## 选择服务器并估算上行带宽

最低配置用于初次试运行。先开一个频道，检查服务器的**上行速度**。在使用默认设置的本地测试中，稳定阶段每位观看 1080p 直播的观众平均占用 6.20 Mbps 带宽。预计有 10 人同时观看时，建议使用能持续提供至少 100 Mbps 上行带宽的线路进行测试。在高峰期也要为带宽、CPU 和内存各预留 30% 的余量，并为录像和备份单独预留磁盘空间。

这次短时测试采用每秒 15 帧的画面。公开上线前，请使用实际线路和计划采用的帧率进行测试。详情请参阅英文版[实测数据](../capacity.md)和[单机部署指南](../production-single-host.md)。

## 从源代码启动（Linux、macOS 或 Git Bash）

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

## 验证与直播

按提示输入邮箱地址，或按回车键使用本地默认值。请保留生成的 `.env`。以下命令应在私密终端中运行，第二条命令会显示管理员初始密码。

```sh
go run ./cmd/bitriver smoke --env-file ./.env
go run ./cmd/bitriver env admin --env-file ./.env --show-password
```

确认全部七项检查通过 (7/7)，使用终端显示的凭据登录 http://localhost:8080/admin 。将密钥添加到身份验证器应用，妥善保管恢复码，输入当前验证码，然后选择 **Verify**。

在 http://localhost:8080/viewer/creator/getting-started 创建频道。在 OBS 的 **设置 → 直播** 中选择自定义服务，在不同字段分别填写 RTMP 地址和私密推流密钥，开始直播。在另一个浏览器会话中通过 http://localhost:8080/viewer 打开频道，检查画面、声音和聊天功能。停止推流后确认频道显示为离线。

使用以下命令停止服务并保留数据。重新启动时，保留同一个 `.env`，只需再次运行最后一条启动命令。

```sh
docker compose --env-file .env -f deploy/docker-compose.yml down
```

## 安全与支持范围

切勿公开 `.env`、密码或推流密钥。候选版本不等于稳定版本。生产环境安装包的目标平台为 Ubuntu Server 24.04 amd64；不承诺高可用性或托管服务。请验证签名发布集，并在自己的服务器上完成验收。

## 英文原始文档

[README](../../README.md) · [Quickstart](../quickstart.md) · [Ubuntu](../installing-on-ubuntu.md) · [Release verification](../release-promotion.md) · [Security](../security.md) · [Operations](../operations.md)
