# BitRiver Live — Guia de início rápido

[English](../../README.md) · [Languages](README.md)

Este guia é uma introdução traduzida, não uma tradução completa dos manuais nem da interface. A documentação em inglês é a referência oficial.

BitRiver Live é uma plataforma de transmissões ao vivo auto-hospedada em um único servidor administrado pelo operador. Criadores transmitem pelo OBS via RTMP; espectadores descobrem canais, assistem a vídeos de baixa latência, conversam, seguem criadores e assistem a gravações publicadas.

![BitRiver Live — Português (Brasil)](../assets/screenshots/viewer-home.png)

## Antes de começar

Você precisa de Git, Go 1.26 ou superior, Docker com Compose V2 e espaço em disco suficiente. No Windows 11, use Docker Desktop com contêineres Linux e WSL 2. Este guia é para avaliação local; consulte o guia do Ubuntu antes de expor o serviço à internet.

## Iniciar a partir do código-fonte (Linux, macOS ou Git Bash)

```bash
git clone https://github.com/ProhibitedTV/BitRiver-Live.git
cd BitRiver-Live
cp deploy/.env.example .env
go run ./cmd/bitriver env init --env-file ./.env
BITRIVER_LIVE_MODE=development ./scripts/quickstart.sh --image-source build
go run ./cmd/bitriver smoke --env-file ./.env
```

## No PowerShell (Windows)

```powershell
git clone https://github.com/ProhibitedTV/BitRiver-Live.git
Set-Location BitRiver-Live
Copy-Item deploy\.env.example .env
go run ./cmd/bitriver env init --env-file .\.env
.\scripts\verify-windows-docker.ps1 -Start
```

## Verificar e transmitir

Abra o visualizador em http://localhost:8080/viewer e o painel de controle em http://localhost:8080/admin. Entre na conta, crie um canal em Creator setup e informe separadamente a URL RTMP e a chave de transmissão no OBS. Abra o canal em outra sessão do navegador; confira vídeo, áudio, chat e o retorno ao estado offline ao parar o OBS.

## Segurança e escopo

Nunca publique `.env`, senhas ou chaves de transmissão. Uma versão candidata não equivale a uma versão estável. O alvo de produção empacotado é Ubuntu Server 24.04 amd64; não há promessa de alta disponibilidade ou hospedagem gerenciada. Verifique o conjunto assinado da versão e os testes no seu próprio servidor.

## Documentação original (em inglês)

[README](../../README.md) · [Quickstart](../quickstart.md) · [Ubuntu](../installing-on-ubuntu.md) · [Release verification](../release-promotion.md) · [Security](../security.md) · [Operations](../operations.md)
