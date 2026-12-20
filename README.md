# Nexxa (`nXa`)

![Version](https://img.shields.io/badge/version-v1.0.0-2E7D32?style=flat-square)
![Go](https://img.shields.io/badge/Go-1.26%2B-2E7D32?style=flat-square&logo=go&logoColor=white)
![TypeScript](https://img.shields.io/badge/React%20%2B%20TypeScript-Vite%20%2B%20Tailwind-2E7D32?style=flat-square&logo=typescript&logoColor=white)
![SQLite](https://img.shields.io/badge/Database-SQLite%20%2B%20FTS5-2E7D32?style=flat-square&logo=sqlite&logoColor=white)
![OpenAPI](https://img.shields.io/badge/API-OpenAPI%203.1-2E7D32?style=flat-square&logo=openapiinitiative&logoColor=white)
![Docker](https://img.shields.io/badge/Docker-Ready-2E7D32?style=flat-square&logo=docker&logoColor=white)
![License](https://img.shields.io/badge/license-MIT-2E7D32?style=flat-square)

**Nexxa** es un servidor personal autoalojado (*self-hosted*) con interfaz web minimalista y **API REST v1** diseñado para almacenar y administrar **archivos** y **notas en Markdown** de forma local, rápida y segura.

---

## ¿Para qué sirve Nexxa?

- **Gestión completa de archivos y carpetas:** Subir archivos y carpetas enteras (con arrastrar y soltar, cola de progreso y autorrenombrado atómico), organizar en carpetas, renombrar, mover, copiar y recuperar elementos desde la **Papelera** (con previsualización de solo lectura y purga automática configurable).
- **Cuotas de almacenamiento y miniaturas bajo presupuesto:** Almacenamiento físico deduplicado por contenido (CAS), métricas en tiempo real por categoría (Imágenes, Videos, Texto, Otros) y caché de miniaturas para imágenes, texto, SVG, video (si `ffmpeg` está disponible) y PDF (si `pdftoppm`/`mutool` está disponible) con corte automático al 90%.
- **Edición exclusiva de texto plano vs. visores seguros:** Crea y edita documentos **UTF-8** (`.txt`, `.md`, `.json`, `.yaml`, código, etc.) con control de concurrencia por versión; los binarios ofrecen **previsualización integrada de solo lectura con `CSP: sandbox`** (imágenes, SVG, PDF, audio, video, fuentes y contenido de archivos `.zip`).
- **Administración de notas en Markdown:** Crea, edita (con vista previa segura, autoguardado y detección de conflictos entre pestañas), fija, etiqueta y elimina notas en una sección dedicada.
- **Búsqueda instantánea:** Indexación transaccional con **SQLite FTS5 (`unicode61 remove_diacritics 2`)** sobre nombres de archivo, contenido de texto plano, etiquetas y notas, combinada con filtros por rango de fechas.
- **Sincronización en vivo (SSE) y personalización:** Actualización instantánea entre pestañas/sesiones, 5 paletas pastel (claro/oscuro), soporte para 3 configuraciones regionales (`es_DO`, `es_ES`, `en_US`), formato 12h/24h y enlaces públicos de descarga (`/s/:token`) con tema sincronizado y protección opcional por **contraseña (Argon2id)**.
- **Primer arranque seguro:** Al iniciar por primera vez crea el usuario `admin` con una contraseña temporal aleatoria y exige cambiar usuario y contraseña al entrar.

---

## Compilación

Todo el proyecto (backend Go + SQLite en Go puro sin CGO + interfaz React embebida con `go:embed`) se compila en **un único ejecutable nativo** (`./bin/nexxa`).

### Requisitos previos
- **Go 1.26+**
- **Node.js 20+** y **npm**

### Compilar el binario único

```bash
# Instalar dependencias del cliente web (solo la primera vez)
cd web && npm ci && cd ..

# Compilar frontend, embeberlo en Go y generar el binario estático ./bin/nexxa
make build
```

*(Opcional) Regenerar el pack de iconos del logo `nXa`:*
```bash
cd scripts && npm ci && cd ..
make icons
```

---

## Ejecución Directa (Binario Nativo)

Una vez compilado `./bin/nexxa`, puedes ejecutarlo directamente desde cualquier máquina Linux/macOS/Windows sin instalar base de datos ni servicios externos:

```bash
# Arranque básico con valores por defecto (puerto 8080, datos en ./data)
./bin/nexxa

# Ejemplo personalizado con argumentos
./bin/nexxa \
  --host 127.0.0.1 \
  --port 9000 \
  --data-dir /var/lib/nexxa \
  --max-storage-gb 50 \
  --max-thumbnail-mb 512 \
  --max-upload-mb 1024 \
  --default-locale es_DO \
  --trash-retention-days 15
```

Al iniciar por primera vez se mostrará en consola un banner con las credenciales temporales (`admin` + clave aleatoria de un solo uso). Abre `http://localhost:8080` para cambiar tu usuario y contraseña.

### Argumentos disponibles (CLI Flags)

> **Prioridad de configuración:** `CLI Flags` > `Variables de entorno (NEXXA_*)` > `Valores por defecto`.

| Argumento | Valor por defecto | Descripción |
| :--- | :--- | :--- |
| `--host` | `0.0.0.0` | Interfaz de red donde escucha el servidor HTTP. |
| `--port` | `8080` | Puerto HTTP del servidor (`1`–`65535`). |
| `--data-dir` | `./data` | Directorio donde se crean `nexxa.db`, `blobs/` y `thumbnails/`. |
| `--max-storage-gb` | `15` | Cuota máxima de almacenamiento físico para archivos en `blobs/` (GiB). `<0` aborta el arranque; `0` deshabilita nuevas subidas manteniendo lectura/descarga. |
| `--max-thumbnail-mb` | `256` | Presupuesto máximo para la caché de miniaturas en `thumbnails/` (MiB, corte automático al 90%). `<0` aborta el arranque; `0` deshabilita y limpia miniaturas. |
| `--max-upload-mb` | `512` | Tamaño máximo por archivo subido (en MiB). |
| `--max-text-edit-mb` | `5` | Tamaño máximo de un archivo de texto plano para edición en línea e indexación FTS5 (en MiB). |
| `--max-note-mb` | `2` | Tamaño máximo permitido por nota Markdown (en MiB; debe ser `>0`). |
| `--default-locale` | `es_DO` | Configuración regional predeterminada (3 locales soportados: `es_DO`, `es_ES`, `en_US`). |
| `--trash-retention-days` | `30` | Días predeterminados antes de purgar definitivamente elementos de la Papelera (`>=1`; cada usuario puede personalizarlo en Ajustes). |
| `--trust-proxy` | `false` | Confiar en cabeceras de proxy (`X-Forwarded-For`, `CF-Connecting-IP`, `X-Real-IP`, `X-Forwarded-Proto`) únicamente desde peers TCP confiables (activar solo detrás de Nginx/Caddy/Traefik/Cloudflare). |
| `--trusted-proxies` | *(vacío)* | Lista separada por comas de IPs o CIDRs IPv4/IPv6 de proxies confiables (requiere `--trust-proxy=true`). Si se omite con `--trust-proxy=true`, usa por defecto rangos loopback/privados (`127.0.0.1/32,::1/128,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16,fc00::/7`) con advertencia al arrancar. |
| `--cookie-secure` | `auto` | Bandera `Secure` en cookies `HttpOnly`: `auto` (detecta HTTPS), `true` (siempre HTTPS) o `false`. |
| `--log-level` | `info` | Nivel de logs estructurados: `debug`, `info`, `warn` o `error`. |
| `--jwt-secret` | *(autogenerado)* | Clave de firma HS256 (mín. 32 bytes). Si se omite, se genera aleatoriamente y se guarda en `nexxa.db`. |
| `--cors-origins` | *(vacío)* | Orígenes CORS permitidos separados por coma (ej. `http://localhost:5173` en desarrollo). |
| `--version` | `false` | Muestra la versión de Nexxa, autor, licencia y repositorio y sale. |

### Herramientas opcionales para miniaturas (video y PDF)

Si `ffmpeg` está instalado en el `PATH` del host/contenedor, Nexxa genera miniaturas automáticamente para videos; si `pdftoppm` (prioritario) o `mutool` está disponible, también genera miniaturas de la primera página de documentos PDF. Sin ellos el servidor funciona con total normalidad usando el generador puro en Go. *(Solo necesitas instalar uno de los dos para PDF: `pdftoppm` o `mutool`, y reiniciar Nexxa para que los detecte al arrancar).*

#### Debian / Ubuntu

```bash
# Video (ffmpeg) + PDF con pdftoppm (recomendado)
sudo apt update
sudo apt install -y ffmpeg poppler-utils

# Alternativa para PDF usando mutool en lugar de pdftoppm
sudo apt install -y ffmpeg mupdf-tools
```

#### Fedora

```bash
# 1. PDF: elegir poppler-utils (pdftoppm, recomendado) o mupdf (mutool)
sudo dnf install -y poppler-utils
# Alternativa: sudo dnf install -y mupdf

# 2. Video (ffmpeg):
# Opción A — Repositorios oficiales (códecs libres):
sudo dnf install -y ffmpeg-free

# Opción B — Soporte completo (MP4/H.264/HEVC) vía RPM Fusion Free (recomendado):
sudo dnf install -y "https://mirrors.rpmfusion.org/free/fedora/rpmfusion-free-release-$(rpm -E %fedora).noarch.rpm"
sudo dnf install -y ffmpeg --allowerasing
```

#### openSUSE (Tumbleweed / Leap)

```bash
# Video (ffmpeg) + PDF con pdftoppm (paquete poppler-tools en openSUSE)
sudo zypper install -y ffmpeg poppler-tools

# Alternativa para PDF usando mutool en lugar de pdftoppm
sudo zypper install -y ffmpeg mupdf
```

> **Nota para openSUSE:** El `ffmpeg` de los repositorios oficiales incluye únicamente códecs libres. Si necesitas miniaturas de videos `.mp4` con códecs propietarios (H.264/HEVC), habilita los códecs desde Packman (por ejemplo con `sudo zypper install -y opi && opi codecs`).

Puedes verificar que las herramientas quedaron accesibles en el `PATH` ejecutando:

```bash
which ffmpeg pdftoppm mutool
```

---

## Ejecución con Docker

### Usando la imagen precompilada (GHCR — recomendado para desplegar)

Cada release publica imágenes multi-arquitectura (`linux/amd64` y `linux/arm64`) en **GitHub Container Registry** (`ghcr.io/exikun00/nexxa`), sin necesidad de clonar el código ni compilar en el servidor:

| Variante | Tags disponibles | Incluye |
| :--- | :--- | :--- |
| **Estándar (ligera)** | `latest`, `v1.0.0`, `1.0.0`, `1.0`, `1` | Binario Nexxa + generador puro en Go (miniaturas de imágenes, SVG y texto). |
| **Media (completa)** | `latest-media`, `v1.0.0-media`, `1.0.0-media`, `1.0-media`, `1-media` | Todo lo anterior + `ffmpeg` y `pdftoppm` (`poppler-utils`) para miniaturas de video y PDF. |

#### Despliegue rápido con `docker run`

```bash
# Opción A: imagen ligera (recomendada si no necesitas miniaturas de video/PDF)
docker run -d \
  --name nexxa \
  --restart unless-stopped \
  -p 8080:8080 \
  -v "$(pwd)/nexxa-data:/data" \
  ghcr.io/exikun00/nexxa:latest

# Opción B: imagen completa con miniaturas de video y PDF
docker run -d \
  --name nexxa \
  --restart unless-stopped \
  -p 8080:8080 \
  -v "$(pwd)/nexxa-data:/data" \
  ghcr.io/exikun00/nexxa:latest-media

# Ver la contraseña temporal del primer arranque
docker logs nexxa
```

#### Despliegue con Docker Compose usando la imagen de GHCR

Crea un archivo `docker-compose.yml` en tu servidor (no hace falta clonar el repositorio):

```yaml
services:
  nexxa:
    image: ghcr.io/exikun00/nexxa:latest # o ghcr.io/exikun00/nexxa:latest-media
    container_name: nexxa
    restart: unless-stopped
    ports:
      - "8080:8080"
    volumes:
      - ./nexxa-data:/data
    environment:
      - NEXXA_HOST=0.0.0.0
      - NEXXA_PORT=8080
      - NEXXA_DATA_DIR=/data
      # - NEXXA_MAX_STORAGE_GB=15
      # - NEXXA_MAX_UPLOAD_MB=512
      # - NEXXA_TRUST_PROXY=true      # Activar detrás de Cloudflare / Nginx / Caddy
      # En producción (especialmente con Cloudflare + Nginx/Caddy), especifica los CIDRs reales
      # de tus proxies (y los de Cloudflare si aplica) en lugar de depender de los rangos privados por defecto:
      # - NEXXA_TRUSTED_PROXIES=127.0.0.1/32,::1/128,172.18.0.2/32
      # - NEXXA_COOKIE_SECURE=auto
```

Luego levanta y administra el servidor con:

```bash
# Descargar imagen e iniciar en segundo plano
docker compose up -d

# Ver logs del primer arranque (contraseña temporal de admin)
docker compose logs nexxa

# Actualizar a una nueva versión más adelante
docker compose pull && docker compose up -d
```

### Compilar localmente con Docker Compose (desde el código fuente)

```bash
# Construir imagen y levantar el contenedor en segundo plano
docker compose up -d --build

# Ver los logs del primer arranque (contiene la contraseña temporal de admin)
docker compose logs nexxa

# Detener el servidor
docker compose down
```

Tus archivos y base de datos persisten en la carpeta local `./nexxa-data` (montada en `/data` dentro del contenedor).

### Con `docker run` directo

```bash
# Imagen mínima por defecto (sin ffmpeg ni pdftoppm)
docker build -t nexxa:v1.0.0 .

# Opcional: incluir ffmpeg y pdftoppm (poppler-utils) para miniaturas de video y PDF
docker build --build-arg INSTALL_MEDIA_TOOLS=true -t nexxa:v1.0.0 .

docker run -d \
  --name nexxa \
  -p 8080:8080 \
  -v "$(pwd)/nexxa-data:/data" \
  -e NEXXA_MAX_UPLOAD_MB=1024 \
  nexxa:v1.0.0
```

### Miniaturas de video y PDF en Docker (`INSTALL_MEDIA_TOOLS`)

Por defecto, la imagen Docker se mantiene ligera (`INSTALL_MEDIA_TOOLS=false`) usando únicamente el generador puro en Go (imágenes, SVG y texto plano). Si deseas habilitar miniaturas de **video (`ffmpeg`)** y **PDF (`pdftoppm`)** dentro del contenedor:

- **Con `docker build`:**
  ```bash
  docker build --build-arg INSTALL_MEDIA_TOOLS=true -t nexxa:v1.0.0 .
  ```
- **Con Docker Compose:** descomenta el bloque `args:` en [docker-compose.yml](docker-compose.yml) y recompila:
  ```yaml
  build:
    context: .
    dockerfile: Dockerfile
    args:
      INSTALL_MEDIA_TOOLS: "true"
  ```
  Luego reconstruye el contenedor con:
  ```bash
  docker compose up -d --build
  ```

### Healthcheck dual-stack (IPv4 / IPv6)

La imagen Docker incluye un `HEALTHCHECK` nativo (`--interval=30s --timeout=3s --start-period=5s --retries=3`) con soporte dual-stack: consulta `http://127.0.0.1:${NEXXA_PORT:-8080}/api/v1/health` y, si falla, realiza un respaldo automático contra `http://[::1]:${NEXXA_PORT:-8080}/api/v1/health`. De este modo funciona de forma transparente tanto en contenedores IPv4, IPv6-only como dual-stack, respetando además cualquier puerto configurado en `NEXXA_PORT`.

### Variables de entorno (Docker / Producción)

Todas las variables son opcionales: si se omiten o permanecen comentadas en [docker-compose.yml](docker-compose.yml), Nexxa usa automáticamente su valor por defecto.

| Variable de entorno | Valor por defecto | Descripción |
| :--- | :--- | :--- |
| `NEXXA_HOST` | `0.0.0.0` | Interfaz de red dentro del contenedor (mantener `0.0.0.0` en Docker). |
| `NEXXA_PORT` | `8080` | Puerto interno HTTP del contenedor. |
| `NEXXA_DATA_DIR` | `/data` *(en Docker)* / `./data` *(binario)* | Ruta donde viven `nexxa.db`, `blobs/` y `thumbnails/`. |
| `NEXXA_MAX_STORAGE_GB` | `15` | Cuota máxima de almacenamiento físico para archivos en `blobs/` (GiB; `0` deshabilita subidas, `<0` error fatal). |
| `NEXXA_MAX_THUMBNAIL_MB` | `256` | Presupuesto máximo de caché de miniaturas en `thumbnails/` (MiB; `0` deshabilita y limpia miniaturas, `<0` error fatal). |
| `NEXXA_MAX_UPLOAD_MB` | `512` | Tamaño máximo permitido por archivo subido (en MiB). |
| `NEXXA_MAX_TEXT_EDIT_MB` | `5` | Tamaño máximo editable e indexable para archivos de texto plano (en MiB). |
| `NEXXA_MAX_NOTE_MB` | `2` | Tamaño máximo permitido por nota Markdown (en MiB; debe ser `>0`). |
| `NEXXA_DEFAULT_LOCALE` | `es_DO` | Configuración regional predeterminada (3 locales soportados: `es_DO`, `es_ES`, `en_US`). |
| `NEXXA_TRASH_RETENTION_DAYS` | `30` | Días predeterminados de retención en la Papelera antes de la purga física automática. |
| `NEXXA_TRUST_PROXY` | `false` | Activar (`true`) solo detrás de un reverse proxy confiable para leer IP real y protocolo HTTPS. |
| `NEXXA_TRUSTED_PROXIES` | *(vacío)* | Lista separada por comas de IPs/CIDRs IPv4/IPv6 de proxies confiables (requiere `NEXXA_TRUST_PROXY=true`; recomendado configurarla explícitamente en producción). |
| `NEXXA_COOKIE_SECURE` | `auto` | Política `Secure` de cookies `HttpOnly` (`auto`, `true`, `false`). |
| `NEXXA_LOG_LEVEL` | `info` | Verbosidad de logs (`debug`, `info`, `warn`, `error`). |
| `NEXXA_JWT_SECRET` | *(autogenerado en `nexxa.db`)* | Secreto HS256 manual (mín. 32 caracteres); opcional. |
| `NEXXA_CORS_ORIGINS` | *(desactivado)* | Lista separada por comas de orígenes CORS permitidos; opcional. |

---

## Seguridad y Operación en Producción

### Reverse proxy, resolución de IP real (IPv4/IPv6) y rate limiting `/64`

- **Sin proxy (`--trust-proxy=false`, valor por defecto):** Nexxa usa estrictamente la dirección IP del peer TCP (`r.RemoteAddr`) normalizada con `netip.Addr.Unmap()` (convirtiendo direcciones IPv4 mapeadas en IPv6 `::ffff:` a IPv4 canónico) e ignora cualquier cabecera `X-Forwarded-*`, `CF-Connecting-IP` o `X-Real-IP`.
- **Detrás de Nginx / Caddy / Traefik / Cloudflare (`--trust-proxy=true`):** configura `--trusted-proxies` / `NEXXA_TRUSTED_PROXIES` con las IPs o subredes CIDR exactas de tus proxies (por ejemplo `127.0.0.1/32,::1/128,172.18.0.2/32`). Solo se aceptan cabeceras de reenvío cuando el peer TCP coincide con esa lista blanca:
  - `X-Forwarded-For` se evalúa **de derecha a izquierda** a través de todas las líneas de cabecera, saltando únicamente proxies confiables y deteniéndose ante cualquier token malformado para evitar suplantación (*spoofing*).
  - Como respaldo (si `X-Forwarded-For` no está presente), se acepta una IP válida en `CF-Connecting-IP` o `X-Real-IP` únicamente desde un proxy confiable.
  - La detección automática de HTTPS (`--cookie-secure=auto` vía `X-Forwarded-Proto: https`) también exige que la conexión provenga de un proxy confiable.
  - Si `--trust-proxy=true` se habilita sin `--trusted-proxies`, Nexxa aplica por defecto los rangos loopback/privados (`127.0.0.1/32`, `::1/128`, `10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `fc00::/7`) y registra una advertencia en los logs de arranque.
- **Advertencia operativa para despliegues con Cloudflare + Nginx/Caddy:** Nexxa evalúa `X-Forwarded-For` **antes** que `CF-Connecting-IP`, recorriendo la cadena **de derecha a izquierda** y saltando únicamente los saltos incluidos en `--trusted-proxies`. Si expones Nexxa detrás de **Cloudflare → Nginx/Caddy** y dependes de los rangos privados por defecto (o solo confías en la IP interna de Nginx/Caddy), el recorrido se detendrá en la IP pública del nodo de borde de Cloudflare en lugar de llegar a la IP real del visitante, agrupando erróneamente a múltiples usuarios bajo los mismos límites de *rate limiting*. En producción debes configurar explícitamente `--trusted-proxies` / `NEXXA_TRUSTED_PROXIES` con el CIDR exacto de tu proxy local **y** los rangos IPv4/IPv6 publicados por Cloudflare (`https://www.cloudflare.com/ips/`):

  ```bash
  # Ejemplo CLI (sustituye 172.18.0.2/32 por la IP/CIDR real de tu Nginx o Caddy
  # e incluye la lista completa actualizada de CIDRs IPv4/IPv6 de Cloudflare):
  ./bin/nexxa \
    --trust-proxy=true \
    --trusted-proxies="127.0.0.1/32,::1/128,172.18.0.2/32,173.245.48.0/20,103.21.244.0/22,103.22.200.0/22,103.31.4.0/22,141.101.64.0/18,108.162.192.0/18,190.93.240.0/20,188.114.96.0/20,197.234.240.0/22,198.41.128.0/17,162.158.0.0/15,104.16.0.0/13,104.24.0.0/14,172.64.0.0/13,131.0.72.0/22,2400:cb00::/32,2606:4700::/32,2803:f800::/32,2405:b500::/32,2405:8100::/32,2a06:98c0::/29,2c0f:f248::/32"
  ```

  *(En despliegues donde únicamente existe un proxy local sin Cloudflare delante, limita `--trusted-proxies` estrictamente a las IPs/CIDRs exactas de ese proxy, p. ej. `127.0.0.1/32,::1/128` o `172.18.0.2/32`.)*
- **Rate limiting consciente de IPv6:** los limitadores de login, cambio de credenciales, desbloqueo de enlaces compartidos y conexiones SSE públicas usan la dirección exacta `/32` en IPv4 y el prefijo canónico `/64` en IPv6, evitando evasiones mediante rotación de direcciones dentro de una misma subred `/64`.

### Descargas y previsualización multimedia en streaming y seguridad de enlaces compartidos

- **Tickets criptográficos de streaming de vida corta (TTL 60 s):** para evitar cargar archivos completos en la memoria RAM del navegador y permitir reproducción nativa con búsqueda aleatoria (*seeking*), el cliente web solicita tickets acotados de 60 segundos almacenados únicamente como hashes SHA-256 en memoria acotada y vinculados criptográficamente a `(userID, sessionID, fileID, scope)`:
  - **Descarga de archivos:** `POST /api/v1/files/{id}/download-ticket` (ámbito `download`) → `GET` / `HEAD /api/v1/files/{id}/download?ticket=...`
  - **Previsualización multimedia (archivos activos):** `POST /api/v1/files/{id}/preview-ticket` (ámbito `preview`) → `GET` / `HEAD /api/v1/files/{id}/preview?ticket=...`
  - **Previsualización multimedia (Papelera):** `POST /api/v1/trash/files/{id}/preview-ticket` (ámbito `trash_preview`) → `GET` / `HEAD /api/v1/trash/files/{id}/preview?ticket=...`
  - Cada ticket es **reutilizable dentro de su ventana de 60 s** para soportar peticiones `HEAD` y múltiples segmentos HTTP `Range` (`206 Partial Content`), no puede cruzarse entre archivos ni ámbitos distintos, responde con `Cache-Control: no-store` y `Referrer-Policy: no-referrer`, y queda revocado inmediatamente al cerrar o revocar la sesión propietaria. Los tres endpoints mantienen compatibilidad completa con `Authorization: Bearer <jwt>`, `HEAD` y `Range`.
- **Enlaces públicos endurecidos (`/s/:token`):**
  - Cuando un enlace define `max_downloads`, el contador se incrementa atómicamente y las descargas se sirven completas (`Accept-Ranges: none`) para impedir evasiones del límite mediante peticiones parciales `Range`; los enlaces sin límite conservan soporte completo de `Range` (`206 Partial Content`).
  - Los tokens de desbloqueo de enlaces con contraseña están vinculados criptográficamente al hash de la contraseña vigente: cambiar o eliminar la contraseña invalida al instante cualquier token emitido previamente. Al desbloquear desde el navegador, el servidor emite una cookie `HttpOnly` acotada a `/api/v1/public/shares/{token}` para descargar sin exponer el token en la URL (los clientes API también pueden usar la cabecera `X-Share-Unlock-Token` o `?unlock=`).
  - Enviar un archivo o carpeta a la **Papelera** revoca inmediatamente todos sus enlaces públicos asociados y notifica a los clientes SSE; el *janitor* purga además enlaces expirados o agotados con más de 24 horas de antigüedad.

---

## Ejecución de Tests

Nexxa cuenta con cuatro niveles de verificación automatizada: backend Go (con detector de carreras `-race` y contrato OpenAPI), frontend React/TypeScript (Vitest + Testing Library), integridad de marca/iconos/contraste WCAG AA y pruebas End-to-End sobre el binario compilado real.

### Ejecutar toda la suite de pruebas (Unitarias + Integración + Frontend + Marca/WCAG)

```bash
make test
```

### Ejecutar las pruebas End-to-End (compila `./bin/nexxa` y prueba el ciclo completo)

```bash
make test-e2e
```

### Ejecutar cada suite por separado

```bash
# 1. Backend Go + SQLite FTS5 + Contrato OpenAPI (con -race)
make test-go
# o directamente:
go test -v -race ./internal/... ./cmd/...

# 2. Frontend TypeScript typecheck + Vitest
make test-web
# o directamente:
cd web && npm run typecheck && npm test -- --run

# 3. Verificación matemática WCAG AA (5 paletas x Claro/Oscuro) e integridad del pack de iconos nXa
make test-brand
# o directamente:
node scripts/verify-brand-and-themes.mjs

# 4. Suite End-to-End contra el binario ./bin/nexxa ya compilado
go test -v -count=1 ./tests/e2e/...
```

---

## Autor y Licencia

- **Autor:** exikun00 ([frankcedano64@gmail.com](mailto:frankcedano64@gmail.com))
- **Repositorio:** [https://github.com/exikun00/Nexxa](https://github.com/exikun00/Nexxa)
- **Licencia:** Distribuido bajo la [Licencia MIT](LICENSE). Copyright (c) 2026 exikun00.
