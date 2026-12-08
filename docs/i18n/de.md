# BitRiver Live — Kurzanleitung

[English](../../README.md) · [Languages](README.md)

Diese Anleitung ist eine übersetzte Einführung, keine vollständige Übersetzung der Handbücher oder der Oberfläche. Maßgeblich ist die englische Dokumentation.

BitRiver Live ist eine selbst gehostete Livestreaming-Plattform für einen einzelnen, vom Betreiber verwalteten Server. Creator senden über OBS per RTMP; Zuschauer entdecken Kanäle, sehen Videos mit geringer Latenz, chatten, folgen Creatorn und sehen veröffentlichte Aufzeichnungen.

![BitRiver Live — Deutsch](../assets/screenshots/viewer-home.png)

## Vorbereitung

Benötigt werden Git, Go ab Version 1.26, Docker mit Compose V2 und ausreichend Speicherplatz. Unter Windows 11 Docker Desktop mit Linux-Containern und WSL 2 verwenden. Diese Anleitung dient der lokalen Evaluierung; vor einer Veröffentlichung im Internet die Ubuntu-Anleitung beachten.

## Aus dem Quellcode starten (Linux, macOS oder Git Bash)

```bash
git clone https://github.com/ProhibitedTV/BitRiver-Live.git
cd BitRiver-Live
cp deploy/.env.example .env
go run ./cmd/bitriver env init --env-file ./.env
BITRIVER_LIVE_MODE=development ./scripts/quickstart.sh --image-source build
go run ./cmd/bitriver smoke --env-file ./.env
```

## Mit PowerShell (Windows)

```powershell
git clone https://github.com/ProhibitedTV/BitRiver-Live.git
Set-Location BitRiver-Live
Copy-Item deploy\.env.example .env
go run ./cmd/bitriver env init --env-file .\.env
.\scripts\verify-windows-docker.ps1 -Start
```

## Prüfen und streamen

Den Viewer unter http://localhost:8080/viewer und das Kontrollzentrum unter http://localhost:8080/admin öffnen. Anmelden, unter Creator setup einen Kanal erstellen und RTMP-URL und Stream-Schlüssel in getrennte OBS-Felder eintragen. Den Kanal in einer zweiten Browsersitzung öffnen; Video, Ton, Chat und den Offline-Übergang nach dem Beenden des Streams prüfen.

## Sicherheit und Umfang

Niemals `.env`, Passwörter oder Stream-Schlüssel veröffentlichen. Ein Release Candidate ist keine stabile Version. Das paketierte Produktionsziel ist Ubuntu Server 24.04 amd64; Hochverfügbarkeit oder verwaltetes Hosting werden nicht zugesichert. Signierte Release-Artefakte und Tests auf dem eigenen Server prüfen.

## Originaldokumentation (Englisch)

[README](../../README.md) · [Quickstart](../quickstart.md) · [Ubuntu](../installing-on-ubuntu.md) · [Release verification](../release-promotion.md) · [Security](../security.md) · [Operations](../operations.md)
