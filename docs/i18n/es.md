# BitRiver Live — Guía de inicio

[English](../../README.md) · [Languages](README.md)

Esta guía es una introducción traducida, no una traducción completa de los manuales ni de la interfaz. Las instrucciones originales en inglés prevalecen.

BitRiver Live es una plataforma de emisión en directo autohospedada para un único servidor administrado por su operador. Los creadores transmiten desde OBS mediante RTMP. Los espectadores descubren canales, reproducen vídeo de baja latencia, conversan, siguen a creadores y ven grabaciones publicadas.

![BitRiver Live — Español](../assets/screenshots/viewer-home.png)

## Antes de empezar

Necesitas Git, Go 1.26 o posterior, Docker con Compose V2 y espacio suficiente. En Windows 11 usa Docker Desktop con contenedores Linux y WSL 2. Esta guía es para una evaluación local. Consulta la guía de Ubuntu antes de exponer el servicio a Internet.

Reserva 4 CPU lógicas, 8 GiB de RAM y 20 GiB libres como mínimo. Usa la [versión de Go del proyecto](../../.go-version).

## Elegir el servidor y calcular la velocidad de subida

Los requisitos mínimos sirven para la primera prueba. Empieza con un canal y comprueba la **velocidad de subida** del servidor. En la prueba local con la configuración predeterminada, cada espectador a 1080p consumió una media de 6,20 Mbps en la fase estable. Para 10 espectadores, prueba una conexión con al menos 100 Mbps de subida sostenida. Deja libre un 30 % del ancho de banda, la CPU y la memoria en horas punta. Reserva espacio adicional para grabaciones y copias de seguridad.

La prueba fue breve y se hizo a 15 fotogramas por segundo. Antes de abrir el servicio al público, prueba tu conexión y la frecuencia de imagen que vas a usar. Consulta las [mediciones](../capacity.md) y la [guía para un solo servidor](../production-single-host.md) en inglés.

## Iniciar desde el código fuente (Linux, macOS o Git Bash)

```bash
git clone https://github.com/ProhibitedTV/BitRiver-Live.git
cd BitRiver-Live
go run ./cmd/bitriver env init --env-file ./.env
BITRIVER_LIVE_MODE=development ./scripts/quickstart.sh --image-source build
```

## En PowerShell (Windows)

```powershell
git clone https://github.com/ProhibitedTV/BitRiver-Live.git
Set-Location BitRiver-Live
go run ./cmd/bitriver env init --env-file .\.env
.\scripts\verify-windows-docker.ps1 -Start
```

## Comprobar y emitir

Cuando se te pida, escribe tu correo o pulsa Intro para usar el valor local. Conserva el archivo `.env` generado. Ejecuta estos comandos en una terminal privada. El segundo muestra la contraseña inicial del administrador.

```sh
go run ./cmd/bitriver smoke --env-file ./.env
go run ./cmd/bitriver env admin --env-file ./.env --show-password
```

Espera que pasen las siete comprobaciones (7/7). Entra en http://localhost:8080/admin con los datos de la terminal. Añade el secreto a tu aplicación de autenticación, guarda los códigos de recuperación en un lugar seguro e introduce el código actual. Pulsa **Verify**.

Crea un canal en http://localhost:8080/viewer/creator/getting-started. En **Ajustes → Emisión** de OBS, elige el servicio personalizado. Introduce la URL RTMP y la clave privada en campos separados e inicia la transmisión. Abre el canal desde http://localhost:8080/viewer en otra sesión. Comprueba el vídeo, el audio y el chat. Al detener la emisión, comprueba que el canal aparece desconectado.

Para detener el servicio y conservar los datos, ejecuta el siguiente comando. Para volver a iniciarlo, repite solo el último comando de inicio con el mismo archivo `.env`.

```sh
docker compose --env-file .env -f deploy/docker-compose.yml down
```

## Seguridad y alcance

No publiques `.env`, contraseñas ni claves de emisión. La versión candidata no equivale a una versión estable. El objetivo de producción empaquetado es Ubuntu Server 24.04 amd64. No se promete alta disponibilidad ni alojamiento administrado. Verifica el conjunto firmado de la versión y las pruebas en tu propio servidor.

## Documentación original (en inglés)

[README](../../README.md) · [Quickstart](../quickstart.md) · [Ubuntu](../installing-on-ubuntu.md) · [Release verification](../release-promotion.md) · [Security](../security.md) · [Operations](../operations.md)
