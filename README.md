# SICOES Telegram bot (Go)

Bot de Telegram que permite guardar por chat hasta 4 carreras, hasta 4 palabras/frases, o ambos filtros. Cada día a las 00:00 consulta `/api/sicoes`, detecta convocatorias nuevas mediante SQLite y calcula coincidencias solo para esas nuevas (más envíos pendientes de reintento). La primera carga crea una línea base de las convocatorias activas existentes y no las envía en masa.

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
go run ./cmd/bot
```

En otra terminal inicia el proceso que espera a medianoche:

```powershell
go run ./cmd/daily
```

Ambos procesos deben permanecer ejecutándose. `cmd/bot` atiende Telegram; `cmd/daily` consulta SICOES y envía coincidencias a las 00:00 según `TIMEZONE`.

En Telegram envía `/start`, elige carreras en la lista paginada y/o escribe palabras separadas por comas. Usa `/cancel` para cancelar la escritura de palabras.

Para probar una revisión inmediata sin dejar el worker activo:

```powershell
go run ./cmd/daily -once
```

No lances más de una instancia de `cmd/daily`, para evitar chequeos duplicados. El bot y el worker sí deben estar activos en paralelo.

## Variables `.env`

- `TELEGRAM_BOT_TOKEN`: token del bot.
- `SICOES_API_BASE_URL`: base URL sin la ruta del endpoint.
- `SICOES_CAREERS_ENDPOINT`: por defecto `/api/careers`.
- `SICOES_OPPORTUNITIES_ENDPOINT`: por defecto `/api/sicoes`.
- `SICOES_NOTICE_BASE_URL`: base opcional del portal público de convocatorias, para completar enlaces relativos; por defecto usa `SICOES_API_BASE_URL`.
- `DATABASE_PATH`: por defecto `data/sicoes_bot.sqlite3`.
- `TIMEZONE`: por defecto `America/La_Paz`.
- `HTTP_TIMEOUT_SECONDS`: opcional, por defecto `30`; controla el timeout de las llamadas HTTP a SICOES.

## Contrato de la API

Carreras acepta una lista directa o una lista bajo `data`, `items`, `careers` o `results`. Cada carrera puede ser un string o un objeto con campos como `id` y `name` (se reconocen también `nombre`, `carrera`, `codigo` y `code`).

Las convocatorias aceptan una lista directa o bajo `data`, `items`, `sicoes`, `opportunities`, `convocatorias` o `results`. La búsqueda ignora mayúsculas y tildes y revisa el objeto completo, pero solo para IDs aún no procesados. Se usa `id`, `uuid`, `codigo`, `code`, `numero` o `nro` como identidad; si faltan, se calcula un SHA-256 del JSON (si el contenido cambia, ese fallback lo considerará otra convocatoria, por eso es preferible que la API entregue un ID estable). La primera consulta guarda el conjunto actual como línea base. Las nuevas se guardan como pendientes, se evalúan contra los filtros y quedan procesadas al completar los envíos; los fallos se reintentan en la siguiente ejecución.

El mensaje reconoce campos comunes para título, código, entidad, fecha límite y enlace (`url`, `link`, `enlace`, `url_convocatoria`, etc.). Si el enlace es relativo, se resuelve contra `SICOES_NOTICE_BASE_URL`. Si la API requiere autenticación o usa otros nombres, adapta `internal/sicoes/api.go` y `internal/notifier/service.go` a la respuesta real.

SQLite guarda el ID de chat, filtros, caché de carreras, huellas/payloads de convocatorias activas, estado de procesamiento y notificaciones entregadas por chat. No elimina las filas antiguas: su índice primario evita volver a evaluar IDs ya conocidos. Para recargar carreras o iniciar de cero elimina `data/sicoes_bot.sqlite3`; esto también borra usuarios y preferencias. Ejecuta una sola instancia del worker diario.

La identidad preferida es el ID/código estable que entrega SICOES. Si no hay ninguno, el sistema usa un SHA-256 del JSON; por eso, si cambia cualquier dato de una convocatoria sin ID estable, podría detectarse como nueva.

## Pruebas

```powershell
go test ./...
```
