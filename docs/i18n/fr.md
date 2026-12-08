# BitRiver Live — Guide de démarrage

[English](../../README.md) · [Languages](README.md)

Ce guide est une introduction traduite, pas une traduction intégrale des manuels ou de l'interface. La documentation anglaise fait foi.

BitRiver Live est une plateforme de diffusion en direct auto-hébergée sur un serveur unique administré par son opérateur. Les créateurs diffusent depuis OBS via RTMP ; le public découvre des chaînes, regarde des vidéos à faible latence, discute, suit des créateurs et consulte les rediffusions publiées.

![BitRiver Live — Français](../assets/screenshots/viewer-home.png)

## Avant de commencer

Il faut Git, Go 1.26 ou ultérieur, Docker avec Compose V2 et suffisamment d'espace disque. Sous Windows 11, utilisez Docker Desktop avec les conteneurs Linux et WSL 2. Ce guide concerne une évaluation locale ; consultez le guide Ubuntu avant toute exposition sur Internet.

## Démarrer depuis les sources (Linux, macOS ou Git Bash)

```bash
git clone https://github.com/ProhibitedTV/BitRiver-Live.git
cd BitRiver-Live
cp deploy/.env.example .env
go run ./cmd/bitriver env init --env-file ./.env
BITRIVER_LIVE_MODE=development ./scripts/quickstart.sh --image-source build
go run ./cmd/bitriver smoke --env-file ./.env
```

## Avec PowerShell (Windows)

```powershell
git clone https://github.com/ProhibitedTV/BitRiver-Live.git
Set-Location BitRiver-Live
Copy-Item deploy\.env.example .env
go run ./cmd/bitriver env init --env-file .\.env
.\scripts\verify-windows-docker.ps1 -Start
```

## Vérifier et diffuser

Ouvrez le lecteur à l'adresse http://localhost:8080/viewer et le centre de contrôle à http://localhost:8080/admin. Connectez-vous, créez une chaîne dans Creator setup, puis renseignez séparément l'URL RTMP et la clé de diffusion dans OBS. Ouvrez la chaîne dans une autre session du navigateur ; vérifiez la vidéo, l'audio, le chat et le retour hors ligne à l'arrêt d'OBS.

## Sécurité et périmètre

Ne publiez jamais `.env`, les mots de passe ou les clés de diffusion. Une version candidate n'est pas une version stable. La cible de production empaquetée est Ubuntu Server 24.04 amd64 ; aucune haute disponibilité ni offre hébergée gérée n'est garantie. Vérifiez l'ensemble signé de la version et les tests sur votre propre serveur.

## Documentation originale (en anglais)

[README](../../README.md) · [Quickstart](../quickstart.md) · [Ubuntu](../installing-on-ubuntu.md) · [Release verification](../release-promotion.md) · [Security](../security.md) · [Operations](../operations.md)
