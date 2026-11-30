# SICOES Telegram bot (Go)

Bot en Go con dos modos en un solo ejecutable: `bot` atiende Telegram y `process` hace una comparación/envío de una sola ejecución. Kubernetes programa `process` a medianoche. SQLite guarda cada convocatoria por ID con estado `processed=0/1`; solo se calculan filtros para filas nuevas o pendientes.

## Requisitos y configuración

- Go 1.23 o superior.
- Token de Telegram creado con @BotFather.
- URL base de la API SICOES.

```powershell
Copy-Item .env.example .env
```

Edita `.env` con el token y la URL real. No subas ese archivo al repositorio.

## Ejecutar

```powershell
go mod tidy
go run ./cmd bot
```

Kubernetes ejecuta este modo como un CronJob diario a las 00:00:

```powershell
go run ./cmd process
```

Para compilar una sola vez y reutilizar el ejecutable:

```powershell
go build -o sicoes.exe ./cmd
.\sicoes.exe bot
.\sicoes.exe process
```

En Telegram envía `/start`, elige carreras en la lista paginada y/o escribe palabras separadas por comas. Usa `/cancel` para cancelar la escritura de palabras.

`process` es de una sola ejecución; Kubernetes decide la hora. La primera ejecución registra lo que ya existe como línea base con `processed=1`. En ejecuciones siguientes, IDs nuevos se insertan con `processed=0`; después de evaluar todos los chats, pasan a `1`. Al final se borran los procesados que ya no aparecen en SICOES. Los fallos permanecen en `0` para reintento; si dejan de estar visibles, se eliminan tras 7 intentos fallidos.

Mantén el modo `bot` activo. En el CronJob configura `schedule: "0 0 * * *"`, `timeZone: "America/La_Paz"`, `concurrencyPolicy: Forbid` y ejecuta `/app/sicoes process`. Kubernetes se encarga de la hora; la app no necesita `TIMEZONE`. El bot y el CronJob deben montar la misma base SQLite persistente en `DATABASE_PATH`.

## Variables `.env`

- `TELEGRAM_BOT_TOKEN`: token del bot.
- `SICOES_API_BASE_URL`: base URL sin la ruta del endpoint.
- `SICOES_CAREERS_ENDPOINT`: por defecto `/api/careers`.
- `SICOES_OPPORTUNITIES_ENDPOINT`: por defecto `/api/sicoes`.
- `SICOES_SHARE_URL_BASE`: prefijo del enlace de compartir; por defecto `https://adcitos.com/api/ads`. El bot agrega `/{id}/share`.
- `DATABASE_PATH`: por defecto `data/sicoes_bot.sqlite3`.
- `HTTP_TIMEOUT_SECONDS`: opcional, por defecto `30`; controla el timeout de las llamadas HTTP a SICOES.

## Contrato de la API

Carreras acepta una lista directa o una lista bajo `data`, `items`, `careers` o `results`. Cada carrera puede ser un string o un objeto con campos como `id` y `name` (se reconocen también `nombre`, `carrera`, `codigo` y `code`).

El formato observado en `/api/sicoes` incluye `id`, `title`, `description`, `career_id` y `career_ids`. Las carreras se comparan por ID exacto (`career_ids`, con `career_id` como respaldo), no buscando nombres de carrera dentro del texto. Las palabras/frases se comparan sin distinguir mayúsculas ni tildes dentro de `title`, `description` y el nombre de categoría. Si una convocatoria coincide por carrera o por palabra, se envía una sola vez.

El mensaje incluye el título y la descripción. El enlace se construye como `SICOES_SHARE_URL_BASE/{id}/share`; por ejemplo, para el ID `41870`: `https://adcitos.com/api/ads/41870/share`.

SQLite guarda el ID de chat, filtros, caché de carreras, payloads de convocatorias, estado de procesamiento y notificaciones entregadas por chat. Las convocatorias que dejan de estar visibles se limpian junto con su historial de envío. Para recargar carreras o iniciar de cero elimina `data/sicoes_bot.sqlite3`; esto también borra usuarios y preferencias.

La identidad es el `id` de SICOES. Si falta, se usa un SHA-256 del JSON como respaldo.

## Pruebas

```powershell
go test ./...
```
