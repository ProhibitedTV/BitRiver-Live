# BitRiver Live — Guía de inicio

[English](../../README.md) · [Languages](README.md)

Esta guía es una introducción traducida, no una traducción completa de los manuales ni de la interfaz. Las instrucciones originales en inglés prevalecen.

BitRiver Live es una plataforma de emisión en directo autohospedada para un único servidor administrado por su operador. Los creadores transmiten desde OBS mediante RTMP; los espectadores descubren canales, reproducen vídeo de baja latencia, conversan, siguen a creadores y ven grabaciones publicadas.

![BitRiver Live — Español](../assets/screenshots/viewer-home.png)

## Antes de empezar

Necesitas Git, Go 1.26 o posterior, Docker con Compose V2 y espacio suficiente. En Windows 11 usa Docker Desktop con contenedores Linux y WSL 2. Esta guía es para una evaluación local; consulta la guía de Ubuntu antes de exponer el servicio a Internet.

## Iniciar desde el código fuente (Linux, macOS o Git Bash)

```bash
git clone https://github.com/ProhibitedTV/BitRiver-Live.git
cd BitRiver-Live
cp deploy/.env.example .env
go run ./cmd/bitriver env init --env-file ./.env
BITRIVER_LIVE_MODE=development ./scripts/quickstart.sh --image-source build
go run ./cmd/bitriver smoke --env-file ./.env
```

## En PowerShell (Windows)

```powershell
git clone https://github.com/ProhibitedTV/BitRiver-Live.git
Set-Location BitRiver-Live
Copy-Item deploy\.env.example .env
go run ./cmd/bitriver env init --env-file .\.env
.\scripts\verify-windows-docker.ps1 -Start
```

## Comprobar y emitir

Abre el visor en http://localhost:8080/viewer y el centro de control en http://localhost:8080/admin. Inicia sesión, crea un canal en Creator setup y copia la URL RTMP y la clave de emisión en los campos separados de OBS. Abre el canal en otra sesión del navegador; comprueba vídeo, audio, chat y el estado desconectado al detener OBS.

## Seguridad y alcance

No publiques `.env`, contraseñas ni claves de emisión. La versión candidata no equivale a una versión estable. El objetivo de producción empaquetado es Ubuntu Server 24.04 amd64; no se promete alta disponibilidad ni alojamiento administrado. Verifica el conjunto firmado de la versión y las pruebas en tu propio servidor.

## Documentación original (en inglés)

[README](../../README.md) · [Quickstart](../quickstart.md) · [Ubuntu](../installing-on-ubuntu.md) · [Release verification](../release-promotion.md) · [Security](../security.md) · [Operations](../operations.md)
