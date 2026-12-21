# BitRiver Live — Kurzanleitung

[English](../../README.md) · [Languages](README.md)

Diese Anleitung ist eine übersetzte Einführung, keine vollständige Übersetzung der Handbücher oder der Oberfläche. Maßgeblich ist die englische Dokumentation.

BitRiver Live ist eine selbst gehostete Livestreaming-Plattform für einen einzelnen, vom Betreiber verwalteten Server. Creator senden über OBS per RTMP. Zuschauer entdecken Kanäle, sehen Videos mit geringer Latenz, chatten, folgen Creatorn und sehen veröffentlichte Aufzeichnungen.

![BitRiver Live — Deutsch](../assets/screenshots/viewer-home.png)

## Vorbereitung

Benötigt werden Git, Go ab Version 1.26, Docker mit Compose V2 und ausreichend Speicherplatz. Unter Windows 11 Docker Desktop mit Linux-Containern und WSL 2 verwenden. Diese Anleitung dient der lokalen Evaluierung. Vor einer Veröffentlichung im Internet die Ubuntu-Anleitung beachten.

Mindestens 4 logische CPUs, 8 GiB RAM und 20 GiB freier Speicher. Nutze für beide Varianten die [Go-Version des Projekts](../../.go-version).

## Server und Upload planen

Die Mindestwerte reichen für einen ersten Test. Beginne mit einem Kanal und prüfe die **Upload-Geschwindigkeit** des Servers. Im lokalen Test mit den Standardeinstellungen benötigte jeder Zuschauer bei 1080p im Mittel 6,20 Mbps. Teste für 10 Zuschauer eine Verbindung mit mindestens 100 Mbps dauerhaft nutzbarem Upload. Halte bei Spitzenlast 30 % der Bandbreite, CPU und des Arbeitsspeichers frei. Plane zusätzlichen Speicherplatz für Aufnahmen und Backups ein.

Der kurze Test lief mit 15 Bildern pro Sekunde. Prüfe deine tatsächliche Bildrate und Verbindung vor dem öffentlichen Start. Die [Messwerte](../capacity.md) und der [Leitfaden für einen einzelnen Server](../production-single-host.md) sind auf Englisch verfügbar.

## Aus dem Quellcode starten (Linux, macOS oder Git Bash)

```bash
git clone https://github.com/ProhibitedTV/BitRiver-Live.git
cd BitRiver-Live
go run ./cmd/bitriver env init --env-file ./.env
BITRIVER_LIVE_MODE=development ./scripts/quickstart.sh --image-source build
```

## Mit PowerShell (Windows)

```powershell
git clone https://github.com/ProhibitedTV/BitRiver-Live.git
Set-Location BitRiver-Live
go run ./cmd/bitriver env init --env-file .\.env
.\scripts\verify-windows-docker.ps1 -Start
```

## Prüfen und streamen

Bei der E-Mail-Abfrage die eigene Adresse eingeben oder mit der Eingabetaste den lokalen Standardwert übernehmen. Die erzeugte `.env` aufbewahren. Diese Befehle in einem privaten Terminal ausführen. Der zweite zeigt das anfängliche Admin-Passwort an.

```sh
go run ./cmd/bitriver smoke --env-file ./.env
go run ./cmd/bitriver env admin --env-file ./.env --show-password
```

Alle sieben Prüfungen sollten erfolgreich sein (7/7). Unter http://localhost:8080/admin mit den angezeigten Zugangsdaten anmelden. Das Geheimnis in der Authenticator-App hinterlegen, die Wiederherstellungscodes sicher aufbewahren und den aktuellen Code mit **Verify** bestätigen.

Unter http://localhost:8080/viewer/creator/getting-started einen Kanal erstellen. In OBS unter **Einstellungen → Stream** den benutzerdefinierten Dienst auswählen. RTMP-Adresse und privaten Stream-Schlüssel getrennt eintragen und den Stream starten. Unter http://localhost:8080/viewer den Kanal in einem zweiten Browserfenster öffnen. Bild, Ton und Chat testen. Nach dem Stoppen den Offline-Status prüfen.

Zum Beenden ohne Datenverlust den folgenden Befehl ausführen. Für einen Neustart mit derselben `.env` nur den letzten Startbefehl wiederholen.

```sh
docker compose --env-file .env -f deploy/docker-compose.yml down
```

## Sicherheit und Umfang

Niemals `.env`, Passwörter oder Stream-Schlüssel veröffentlichen. Ein Release Candidate ist keine stabile Version. Das paketierte Produktionsziel ist Ubuntu Server 24.04 amd64. Hochverfügbarkeit oder verwaltetes Hosting werden nicht zugesichert. Signierte Release-Artefakte und Tests auf dem eigenen Server prüfen.

## Originaldokumentation (Englisch)

[README](../../README.md) · [Quickstart](../quickstart.md) · [Ubuntu](../installing-on-ubuntu.md) · [Release verification](../release-promotion.md) · [Security](../security.md) · [Operations](../operations.md)
