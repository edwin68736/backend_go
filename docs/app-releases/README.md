# Versiones de las apps en la central (F1 + F2)

Panel central → **Versiones de apps** (`/app-releases`, permisos `app_releases.view|manage|delete`).

## Flujo de publicación
1. Subir la versión en `frontend_tenant` / `frontend_restaurant_tenant` (`*.version.json`) y compilar a mano.
2. En la central: **Subir versión** → producto, plataforma, versión, instalador (`*-setup.exe`) y su firma (`*-setup.exe.sig`), novedades.
   Queda como **borrador** (el archivo se guarda en el servidor, nadie lo recibe).
3. Probar (botón *Instalador* baja el borrador) → **Publicar**. Obligatoria = aviso fuerte, el usuario puede continuar.
4. Para liberar espacio: **Eliminar** versiones anteriores (borra fila y archivo; la vigente no se puede eliminar: primero retirarla).
- Android no lleva archivo: se registra versión, `versionCode` y enlace de Play Store.

## Endpoints
Públicos (sin login ni tenant, `https://api.tukifac.com`):
- `GET /api/public/app-releases/latest?product=tukifac|tukichef&platform=windows|android&current=2.5.0`
- `GET /api/public/app-releases/tauri/:product/:target/:arch/:current` → manifiesto dinámico del updater de Tauri v2 (204 si no hay nada nuevo). `target=windows`, `arch=x86_64`.
- `GET /api/public/app-releases/:id/download` → instalador (solo publicadas; soporta `Range`).
Superadmin: `/api/superadmin/app-releases` (GET, POST multipart, PATCH /:id, POST /:id/publish, POST /:id/withdraw, DELETE /:id, GET /:id/download).

## Almacenamiento
- `storage/releases/{producto}/{versión}/…` (volumen `./data/storage`). Cambiable con `APP_RELEASES_DIR`.
- `/storage/releases/*` está bloqueado en el handler público; solo se baja por `/api/public/app-releases/:id/download`.
- Tope 80 MB por instalador (`MaxInstallerBytes`). Ojo: el límite de body de Fiber es global, así que sube a ~82 MB para todas las rutas.
- **Antes de usar en producción** revisar `client_max_body_size` del Nginx Proxy Manager (≥ 90m en el host de la API) y el límite de Cloudflare (100 MB en plan gratis).

## Despliegue
- Tabla central nueva `app_releases`: se crea con `migrate-central` (ya incluida en `MigrateCentral`). Desplegar sin `skip_migrate`.
- Permisos nuevos `app_releases.*`: se siembran con el catálogo; el rol superadmin los tiene siempre; a otros roles hay que dárselos en Roles.

## Apps de escritorio (F3): cómo funciona
- Al abrir (y cada 6 h) la app Tauri consulta `GET /api/public/app-releases/latest?product=…&platform=windows&current=<versión>` en la API central (la misma que usa para vincular el RUC). En navegador y Android no hace nada.
- Si hay versión nueva: modal «Nueva versión disponible» con novedades. Botones: **Descargar e instalar** (updater de Tauri), **Descargar manualmente** (siempre visible) y **Más tarde** (no vuelve a avisar de esa versión por 24 h). Una versión **obligatoria** solo avisa más fuerte: botón «Continuar sin actualizar», nunca bloquea.
- Si la instalación automática falla (firma, antivirus, SmartScreen, permisos, sin red) el modal muestra el motivo y deja el enlace manual; la app sigue funcionando.
- **Dos modos de compilación:**
  - `npm run tauri:build` (de siempre): sin `.sig`, sin clave. La app solo avisa y ofrece descarga manual (no intenta instalar).
  - `npm run tauri:build:updater`: genera instalador + `.sig` y activa «Descargar e instalar». Se niega a compilar si falta la clave pública real o la variable de la clave privada.
- Instalador NSIS por usuario (sin UAC). El updater lo ejecuta en modo `passive` (barra de progreso). La app se cierra sola al instalar (limitación de Windows) y se reabre.
- `mainBinaryName` queda **versionado** (`tukifac-tenant-2.5.0`): el instalador de Tauri guarda el nombre anterior en el registro y borra el .exe viejo al instalar el nuevo (revisado en el `installer.nsi` generado); en una actualización no hay desinstalación previa. Si algún día se quiere un nombre fijo, es un cambio aparte.
- `installer-hooks.nsh` (Tukifac): el borrado de `%APPDATA%\com.tukifac.tenant` ahora solo ocurre al desinstalar de verdad (`$UpdateMode <> 1`), nunca durante una actualización. Ojo: si el usuario ejecuta a mano un instalador nuevo y elige «desinstalar antes», eso sí es una desinstalación y borra la vinculación (pedirá el RUC otra vez).
- Tukichef ahora compila solo `nsis` (antes `all`, que generaba también MSI).
- Sin certificado de código de Windows: el updater funciona igual (usa su propia firma minisign, gratuita). Lo que sí puede aparecer es SmartScreen en la instalación **manual** descargada con el navegador («Windows protegió su PC» → Más información → Ejecutar de todas formas). Sin probar en una PC cliente.

## Clave del updater: generarla, guardarla y compilar (pasos para el dueño)
La clave privada la genera y custodia el dueño, **solo en la PC de compilación y fuera de cualquier repositorio**. Nunca se pega en chat, repo, `.env` ni scratchpad.

1. Generar el par (una sola vez; la misma clave sirve para Tukifac y Tukichef). Pide una contraseña: anótala en tu gestor de contraseñas.
```powershell
New-Item -ItemType Directory -Force "$env:USERPROFILE\.tauri"
cd D:\tukifac_premium_prod\frontend_tenant
npx tauri signer generate -w "$env:USERPROFILE\.tauri\tukifac-updater.key"
```
   Crea `tukifac-updater.key` (PRIVADA) y `tukifac-updater.key.pub` (pública).
2. **Respaldar** el `.key` y su contraseña en dos lugares fuera de la PC (gestor de contraseñas + USB/nube privada). Si se pierde, los clientes ya instalados no podrán actualizarse automáticamente (solo reinstalando a mano).
3. Copiar el contenido de `tukifac-updater.key.pub` (la **pública**, no es secreta) en `plugins.updater.pubkey` de **ambos** archivos: `frontend_tenant/src-tauri/tauri.updater.conf.json` y `frontend_restaurant_tenant/src-tauri/tauri.updater.conf.json` (o pasársela a Claude para que lo haga). Commitear esos dos archivos.
4. Compilar con updater (PowerShell, en cada frontend):
```powershell
$env:TAURI_SIGNING_PRIVATE_KEY = "$env:USERPROFILE\.tauri\tukifac-updater.key"
$env:TAURI_SIGNING_PRIVATE_KEY_PASSWORD = "<la contraseña>"
cd D:\tukifac_premium_prod\frontend_tenant
npm run tauri:build:updater
```
   Salida en `src-tauri/target/release/bundle/nsis/`: `Tukifac_<versión>_x64-setup.exe` y `Tukifac_<versión>_x64-setup.exe.sig`. (Tukichef igual, desde `frontend_restaurant_tenant`.) Las variables solo valen en esa ventana de PowerShell; los `.env` no funcionan para esto.
5. En la central → Versiones de apps → **Subir versión**: producto, plataforma Windows, versión, el `.exe` y el `.exe.sig`, novedades. Queda en borrador. Revisar y **Publicar**.
6. **La primera versión con updater no llega sola**: la 2.5.0 / 1.9.0 que ya tienen los clientes no trae el updater. Hay que subir la versión (p. ej. 2.5.1 / 1.9.1, `*.version.json`), compilar con `tauri:build:updater`, subirla a la central **y** que los clientes la instalen una vez a mano (el modal de las apps viejas no existe). Desde la siguiente versión (2.5.2) ya se actualizan solos.
7. Antes de avisar a clientes: instalar la versión N en una PC propia, publicar la N+1 y comprobar el flujo completo (modal → instalar → reinicia → conserva la empresa vinculada). Si algo sale mal, **Retirar** la versión en la central.

Los `*.version.json`, package.json, Cargo.toml, tauri.conf.json y build.gradle siguen moviéndose juntos con `npm run version:sync`.

## Android (F4): aviso que lleva a Play Store
- En la app Capacitor (solo Android; no en navegador ni en Tauri) se consulta al abrir y cada ~6 h `GET /api/public/app-releases/latest?product=…&platform=android&current=<versionName>&current_code=<versionCode>`. El versionCode instalado sale de `App.getInfo()` (respaldo: `*.version.json`).
- Hay aviso solo si el `versionCode` publicado en la central es **mayor** que el instalado (es lo que usa Play Store). Sin versión publicada, sin red o sin versión nueva: silencio.
- Modal «Nueva versión disponible» con notas. **Actualizar** abre el enlace de Play Store guardado en la central (`window.open` → Capacitor lo entrega al sistema → app de Play Store; no se necesita plugin nuevo ni `npx cap sync`). **Más tarde** no repite esa versión por 24 h. Si es obligatoria: aviso fuerte y «Continuar sin actualizar» (nunca bloquea). No se descarga ningún APK.
- Solo llega a quienes ya tengan una versión de Android que incluya este aviso (hay que reconstruir y subir a Play una vez).

### Pasos para publicar una versión Android y avisar
1. Subir la versión en el manifiesto de la app (`tukifac-tenant.version.json` / `tukichef.version.json`: `version` y `versionCode`, que siempre debe aumentar) y `npm run version:sync`.
2. Construir el AAB como siempre (`npm run build:android`, `npx cap sync android`, Android Studio → Generate Signed Bundle) y subirlo a Play Console. Esperar a que esté **publicado** en Play.
3. En la central → Versiones de apps → Subir versión → Plataforma Android: versión, **versionCode** (el mismo del `build.gradle`), enlace `https://play.google.com/store/apps/details?id=com.tukifac.tenant` (o `com.tukifac.tukichef`), novedades → Publicar. Registrar la versión en la central **después** de que Play ya la sirva, para no mandar a nadie a una ficha sin la versión nueva.

