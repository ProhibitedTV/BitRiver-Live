# BitRiver Live — Guide de démarrage

[English](../../README.md) · [Languages](README.md)

Ce guide est une introduction traduite, pas une traduction intégrale des manuels ou de l'interface. La documentation anglaise fait foi.

BitRiver Live est une plateforme de diffusion en direct auto-hébergée sur un serveur unique administré par son opérateur. Les créateurs diffusent depuis OBS via RTMP. Le public découvre des chaînes, regarde des vidéos à faible latence, discute, suit des créateurs et consulte les rediffusions publiées.

![BitRiver Live — Français](../assets/screenshots/viewer-home.png)

## Avant de commencer

Il faut Git, Go 1.26 ou ultérieur, Docker avec Compose V2 et suffisamment d'espace disque. Sous Windows 11, utilisez Docker Desktop avec les conteneurs Linux et WSL 2. Ce guide concerne une évaluation locale. Consultez le guide Ubuntu avant toute exposition sur Internet.

Prévoyez au moins 4 processeurs logiques, 8 Gio de RAM et 20 Gio libres. Utilisez la [version de Go du projet](../../.go-version).

## Choisir un serveur et estimer le débit montant

Les valeurs minimales servent au premier essai. Commencez avec une chaîne et vérifiez le **débit montant** du serveur. Lors du test local avec les réglages par défaut, chaque spectateur en 1080p a consommé en moyenne 6,20 Mbps en régime stable. Pour 10 spectateurs, testez une connexion offrant au moins 100 Mbps en envoi continu. Gardez une marge de 30 % sur la bande passante, le processeur et la mémoire aux heures de pointe. Prévoyez de l’espace supplémentaire pour les enregistrements et les sauvegardes.

Ce bref essai a été réalisé à 15 images par seconde. Avant l’ouverture au public, testez votre connexion à la fréquence d’images prévue. Consultez les [mesures](../capacity.md) et le [guide de déploiement sur un seul serveur](../production-single-host.md) en anglais.

## Démarrer depuis les sources (Linux, macOS ou Git Bash)

```bash
git clone https://github.com/ProhibitedTV/BitRiver-Live.git
cd BitRiver-Live
go run ./cmd/bitriver env init --env-file ./.env
BITRIVER_LIVE_MODE=development ./scripts/quickstart.sh --image-source build
```

## Avec PowerShell (Windows)

```powershell
git clone https://github.com/ProhibitedTV/BitRiver-Live.git
Set-Location BitRiver-Live
go run ./cmd/bitriver env init --env-file .\.env
.\scripts\verify-windows-docker.ps1 -Start
```

## Vérifier et diffuser

Saisissez votre adresse e-mail ou appuyez sur Entrée pour accepter la valeur locale. Conservez le fichier `.env` généré. Exécutez ces commandes dans un terminal privé. La seconde affiche le mot de passe initial du compte administrateur.

```sh
go run ./cmd/bitriver smoke --env-file ./.env
go run ./cmd/bitriver env admin --env-file ./.env --show-password
```

Vérifiez que les sept contrôles réussissent (7/7). Connectez-vous à http://localhost:8080/admin avec les identifiants du terminal. Ajoutez le secret à votre application d’authentification, conservez les codes de récupération en lieu sûr, puis saisissez le code actuel et cliquez sur **Verify**.

Créez une chaîne sur http://localhost:8080/viewer/creator/getting-started. Dans **Paramètres → Stream** d’OBS, sélectionnez le service personnalisé. Saisissez séparément l’URL RTMP et la clé privée puis démarrez la diffusion. Ouvrez la chaîne via http://localhost:8080/viewer dans une autre session. Vérifiez la vidéo, le son et le chat, puis le passage hors ligne à l’arrêt de la diffusion.

Pour arrêter le service en conservant vos données, exécutez la commande suivante. Pour redémarrer, répétez uniquement la dernière commande de démarrage avec le même fichier `.env`.

```sh
docker compose --env-file .env -f deploy/docker-compose.yml down
```

## Sécurité et périmètre

Ne publiez jamais `.env`, les mots de passe ou les clés de diffusion. Une version candidate n'est pas une version stable. La cible de production empaquetée est Ubuntu Server 24.04 amd64. Aucune haute disponibilité ni offre hébergée gérée n'est garantie. Vérifiez l'ensemble signé de la version et les tests sur votre propre serveur.

## Documentation originale (en anglais)

[README](../../README.md) · [Quickstart](../quickstart.md) · [Ubuntu](../installing-on-ubuntu.md) · [Release verification](../release-promotion.md) · [Security](../security.md) · [Operations](../operations.md)
