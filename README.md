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

Kubernetes ejecuta este modo como un CronJob diario a las 23:00 (11:00 p. m., hora de Bolivia):

```powershell
go run ./cmd process
```

Para compilar una sola vez y reutilizar el ejecutable:

```powershell
go build -o sicoes.exe ./cmd
.\sicoes.exe bot
.\sicoes.exe process
```

En Telegram envía `/start`, elige carreras en la lista paginada y/o escribe palabras separadas por comas. Al guardar al menos una carrera o palabra clave, el bot confirma que quedó listo para enviar coincidencias cada día desde las 11:00 p. m. (hora de Bolivia). Usa `/cancel` para cancelar la escritura de palabras y `/about` para ver quién desarrolló el bot.

Las respuestas de configuración, `/about` y las convocatorias coincidentes se envían sin notificación.

Se pueden guardar hasta 2 carreras y hasta 4 palabras o frases; cada entrada debe tener al menos 4 letras, sin contar espacios. Si una entrada es más corta, se rechaza la lista completa y se conservan los filtros anteriores.

Puedes pausar tus avisos con `🔕 Desactivar mis avisos`; tus filtros quedan guardados. Para reactivarlos y volver a configurar tus alertas, envía `/start` o `/config`. Si quieres borrar todos tus filtros y detener los avisos, envía `/stop`.

`process` es de una sola ejecución; Kubernetes decide la hora. Cada convocatoria visible cuyo ID todavía no está en SQLite se inserta con `processed=0` —también en la primera ejecución—. Luego se recorren los usuarios en lotes de 20 y, para cada usuario, se revisan las pendientes por ID de carrera y luego por palabras. Tras recorrer a todos los usuarios, las completadas pasan a `processed=1`. Al actualizar desde la versión anterior, los avisos procesados que siguen visibles se reencolan una vez; el historial por chat evita reenviar los que ya se enviaron. Al final se borran los procesados que ya no aparecen en SICOES. Los fallos permanecen en `0` para reintento; si dejan de estar visibles, se eliminan tras 7 intentos fallidos.

Mantén el modo `bot` activo. En el CronJob configura `schedule: "0 23 * * *"`, `timeZone: "America/La_Paz"`, `concurrencyPolicy: Forbid` y ejecuta `/app/sicoes process`. Kubernetes se encarga de la hora; la app no necesita `TIMEZONE`. El bot y el CronJob deben montar la misma base SQLite persistente en `DATABASE_PATH`.

## Variables `.env`

- `TELEGRAM_BOT_TOKEN`: token del bot.
- `SICOES_API_BASE_URL`: base URL sin la ruta del endpoint.
- `SICOES_CAREERS_ENDPOINT`: por defecto `/api/careers`.
- `SICOES_OPPORTUNITIES_ENDPOINT`: por defecto `/api/sicoes`.
- `SICOES_SHARE_URL_BASE`: prefijo del enlace de compartir; por defecto `https://adcitos.com/api/ads`. El bot agrega `/{id}/share`.
- `DATABASE_PATH`: por defecto `data/sicoes_bot.sqlite3`.
- `HTTP_TIMEOUT_SECONDS`: opcional, por defecto `30`; controla el timeout de las llamadas HTTP a SICOES.
- `TELEGRAM_GLOBAL_DELAY_MS`: por defecto `100` ms entre envíos globales (10 mensajes por segundo).
- `TELEGRAM_CHAT_DELAY_MS`: por defecto `1100` ms entre mensajes al mismo chat.

## Contrato de la API

Carreras acepta una lista directa o una lista bajo `data`, `items`, `careers` o `results`. Cada carrera puede ser un string o un objeto con campos como `id` y `name` (se reconocen también `nombre`, `carrera`, `codigo` y `code`). El bot conserva el orden recibido por la API en Telegram y cada usuario puede seleccionar como máximo las dos primeras carreras elegidas.

El formato observado en `/api/sicoes` incluye `id`, `title`, `description`, `career_id` y `career_ids`. Las carreras se comparan por ID exacto (`career_ids`, con `career_id` como respaldo), no buscando nombres de carrera dentro del texto. Las palabras/frases se comparan sin distinguir mayúsculas ni acentos en `title`, `description`, `object`/`objeto`, `entity`/`entidad` y categoría; la `ñ` se mantiene distinta de la `n`. Si una convocatoria coincide por carrera o por palabra, se envía una sola vez.

El mensaje muestra el título y los detalles con emojis; quita las líneas `Objeto:` y `CUCE:` de `description` para evitar duplicar el título y no exponer el CUCE. Los botones inline son `🌐 ADCitos.com` y `📣 Ver anuncio`; el segundo abre `SICOES_SHARE_URL_BASE/{id}/share` (por ejemplo, `https://adcitos.com/api/ads/41870/share`).

Los envíos se espacian globalmente y por chat para reducir respuestas `429` de Telegram. Los valores predeterminados dejan margen bajo el límite global documentado de 30 mensajes por segundo; se pueden ajustar con las variables anteriores.

SQLite guarda el ID de chat, filtros, caché de carreras, payloads de convocatorias, estado de procesamiento y notificaciones entregadas por chat. Las convocatorias que dejan de estar visibles se limpian junto con su historial de envío. Para recargar carreras o iniciar de cero elimina `data/sicoes_bot.sqlite3`; esto también borra usuarios y preferencias.

La identidad es el `id` de SICOES. Si falta, se usa un SHA-256 del JSON como respaldo.

## Pruebas

```powershell
go test ./...
```

## Despliegue con GitHub Actions

`.github/workflows/deploy.yaml` compila el binario Linux `amd64` en pushes a `main`, construye y publica la imagen `sicoes-bot` y actualiza los recursos de Kubernetes existentes.

Configura los secretos del repositorio `SERVER`, `USER` y `KEY`.
