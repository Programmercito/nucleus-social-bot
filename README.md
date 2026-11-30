# Bot de convocatorias SICOES para Telegram

Bot en Python que permite a cada chat guardar hasta 4 carreras, hasta 4 palabras/frases, o ambas cosas. Cada día a medianoche (zona horaria configurable) consulta las convocatorias activas, combina coincidencias y envía solo las nuevas. Las preferencias, carreras descargadas y notificaciones enviadas quedan en SQLite.

## Requisitos

- Python 3.11 o superior.
- Token de Telegram creado con [@BotFather](https://t.me/BotFather).
- URL base de la API que exponga `/api/careers` y `/api/sicoes`.

## Instalación

```powershell
py -m venv .venv
.\.venv\Scripts\Activate.ps1
pip install -r requirements.txt
Copy-Item .env.example .env
```

Completa `.env` con el token y la URL real de la API. No compartas ni subas `.env`.

## Ejecución

Inicia el bot con:

```powershell
python -m sicoes_bot.bot
```

Al primer inicio descarga las carreras una vez y las guarda en SQLite. Después reutiliza la copia local aunque se reinicie el bot. En Telegram, envía `/start`, selecciona hasta cuatro carreras y/o escribe hasta cuatro palabras separadas por comas.

El bot programa una consulta diaria a las 00:00 de `TIMEZONE` (por defecto `America/La_Paz`). También se puede ejecutar el proceso de revisión de forma independiente:

```powershell
python -m sicoes_bot.daily
```

Ese comando revisa y envía una vez; se puede programar con Windows Task Scheduler o cron. No ejecutes a la vez ambas modalidades si quieres evitar trabajo duplicado; SQLite evita reenviar convocatorias ya notificadas.

## Formato esperado de la API

La respuesta de carreras puede ser una lista de nombres o una lista de objetos con campos como `id` y `name` (también se reconocen `nombre`, `carrera`, `codigo` y `code`). Se aceptan listas directas o listas bajo `data`, `items`, `careers` o `results`.

La respuesta de `/api/sicoes` debe ser una lista de objetos convocatoria, directa o bajo `data`, `items`, `sicoes`, `opportunities`, `convocatorias` o `results`. El bot busca coincidencias en el contenido completo de cada objeto. Para el mensaje, reconoce campos habituales para título, código, entidad, fecha límite y enlace (`url`, `link`, `enlace`, entre otros).

Si la API requiere autenticación, parámetros o usa otros nombres/formatos, hay que extender `sicoes_bot/api.py` y `sicoes_bot/service.py` con el contrato real. Las búsquedas ignoran mayúsculas y tildes. La misma convocatoria que coincida por carrera y palabra se envía una sola vez; cada chat recibe una convocatoria solo la primera vez que coincide.

## Base de datos

SQLite se crea automáticamente en `DATABASE_PATH`. Incluye chats, filtros, caché de carreras y el historial de convocatorias notificadas. Para volver a descargar carreras, se puede borrar la fila `careers_loaded` de `app_state` en SQLite y reiniciar.
