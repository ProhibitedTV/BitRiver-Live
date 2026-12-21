# BitRiver Live — Guia de início rápido

[English](../../README.md) · [Languages](README.md)

Este guia é uma introdução traduzida, não uma tradução completa dos manuais nem da interface. A documentação em inglês é a referência oficial.

BitRiver Live é uma plataforma de transmissões ao vivo auto-hospedada em um único servidor administrado pelo operador. Criadores transmitem pelo OBS via RTMP. Espectadores descobrem canais, assistem a vídeos de baixa latência, conversam, seguem criadores e assistem a gravações publicadas.

![BitRiver Live — Português (Brasil)](../assets/screenshots/viewer-home.png)

## Antes de começar

Você precisa de Git, Go 1.26 ou superior, Docker com Compose V2 e espaço em disco suficiente. No Windows 11, use Docker Desktop com contêineres Linux e WSL 2. Este guia é para avaliação local. Consulte o guia do Ubuntu antes de expor o serviço à internet.

Reserve pelo menos 4 CPUs lógicas, 8 GiB de RAM e 20 GiB livres. Use a [versão do Go do projeto](../../.go-version).

## Escolher o servidor e estimar a velocidade de upload

Os requisitos mínimos servem para o primeiro teste. Comece com um canal e verifique a **velocidade de upload** do servidor. No teste local com as configurações padrão, cada espectador em 1080p consumiu em média 6,20 Mbps na fase estável. Para 10 espectadores, teste uma conexão que mantenha pelo menos 100 Mbps de upload. Reserve uma folga de 30% na largura de banda, na CPU e na memória nos horários de pico. Separe espaço extra para gravações e backups.

O teste foi curto e usou 15 quadros por segundo. Antes de abrir o serviço ao público, teste sua conexão com a taxa de quadros desejada. Consulte as [medições](../capacity.md) e o [guia para um único servidor](../production-single-host.md) em inglês.

## Iniciar a partir do código-fonte (Linux, macOS ou Git Bash)

```bash
git clone https://github.com/ProhibitedTV/BitRiver-Live.git
cd BitRiver-Live
go run ./cmd/bitriver env init --env-file ./.env
BITRIVER_LIVE_MODE=development ./scripts/quickstart.sh --image-source build
```

## No PowerShell (Windows)

```powershell
git clone https://github.com/ProhibitedTV/BitRiver-Live.git
Set-Location BitRiver-Live
go run ./cmd/bitriver env init --env-file .\.env
.\scripts\verify-windows-docker.ps1 -Start
```

## Verificar e transmitir

Digite seu e-mail ou pressione Enter para aceitar o valor local. Guarde o arquivo `.env` gerado. Execute os comandos abaixo em um terminal privado. O segundo revela a senha inicial do administrador.

```sh
go run ./cmd/bitriver smoke --env-file ./.env
go run ./cmd/bitriver env admin --env-file ./.env --show-password
```

Confira se os sete testes passaram (7/7). Entre em http://localhost:8080/admin com os dados do terminal. Adicione o segredo ao aplicativo autenticador, guarde os códigos de recuperação em local seguro, digite o código atual e selecione **Verify**.

Crie um canal em http://localhost:8080/viewer/creator/getting-started. Em **Configurações → Transmissão** no OBS, escolha o serviço personalizado. Insira a URL RTMP e a chave privada em campos separados e inicie a transmissão. Abra o canal em http://localhost:8080/viewer em outra sessão. Confira vídeo, áudio e chat. Ao parar a transmissão, confira se o canal aparece offline.

Para parar sem apagar os dados, execute o comando abaixo. Para reiniciar, repita apenas o último comando de inicialização com o mesmo arquivo `.env`.

```sh
docker compose --env-file .env -f deploy/docker-compose.yml down
```

## Segurança e escopo

Nunca publique `.env`, senhas ou chaves de transmissão. Uma versão candidata não equivale a uma versão estável. O alvo de produção empacotado é Ubuntu Server 24.04 amd64. Não há promessa de alta disponibilidade ou hospedagem gerenciada. Verifique o conjunto assinado da versão e os testes no seu próprio servidor.

## Documentação original (em inglês)

[README](../../README.md) · [Quickstart](../quickstart.md) · [Ubuntu](../installing-on-ubuntu.md) · [Release verification](../release-promotion.md) · [Security](../security.md) · [Operations](../operations.md)
