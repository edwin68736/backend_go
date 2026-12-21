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

## Clave del updater (F3, aún no generada)
- La firma `.sig` la genera `tauri build` con una clave propia (minisign de Tauri), **no** con certificado de Windows.
- Generarla una sola vez en la PC de compilación, **fuera de cualquier repo**: `npm run tauri signer generate -- -w C:\Users\<usuario>\.tauri\tukifac-updater.key` (con contraseña).
- Respaldar el `.key` y la contraseña en dos lugares fuera de la PC (gestor de contraseñas + USB). Si se pierde, los clientes instalados ya no podrán actualizarse automáticamente (solo reinstalando a mano).
- Para compilar: `$env:TAURI_SIGNING_PRIVATE_KEY = (Get-Content C:\Users\<usuario>\.tauri\tukifac-updater.key -Raw)` y `$env:TAURI_SIGNING_PRIVATE_KEY_PASSWORD`. Los `.env` no sirven para esto.
- Solo la clave **pública** va en `tauri.conf.json` (`plugins.updater.pubkey`).
