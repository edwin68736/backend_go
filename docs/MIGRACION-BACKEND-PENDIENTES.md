# Migración del backend junto a la BD — pendientes (actualizado 2-dic-2026)

Objetivo: que el backend corra en el mismo servidor que MySQL para eliminar la latencia backend⇄BD. El detalle operativo
(servidores, accesos, scripts) se guarda aparte, fuera de este repositorio público.

## Hecho
- Interruptor `DISABLE_BACKGROUND_JOBS=true` (apaga los 5 procesos programados) — desplegado.
- Workflow de la central con input `api_url` — desplegado.
- Backend nuevo en el servidor de la BD, solo API, probado. Central y dos tenants de prueba ya lo usan.

## Pendiente
1. **Decidir destino final** (misma ubicación actual o una más cercana a Perú) antes de mover todos los tenants: la
   distancia usuario⇄servidor pesa más que el coste backend⇄BD (~240 ms por petición desde Lima).
2. Probar más tenants de bajo riesgo en el servidor nuevo (login, POS, venta demo, imagen, acceso maestro).
3. Reapuntar los despliegues (secretos de GitHub de backend, central y tenant) al servidor nuevo y relanzar los frontends.
4. Mover el cron de `migrate-fleet` al servidor nuevo.
5. Respaldo programado de la BD (hoy no existe).
6. Corte total (ventana corta): parar backend viejo → copiar Redis → último rsync de archivos con `--update` → quitar
   `DISABLE_BACKGROUND_JOBS` en el nuevo → DNS (`api`, `app`, comodín) → verificar.
7. Emitir un comprobante real y revisar payload + CDR antes de avisar a clientes (regla fiscal del proyecto).
8. Retirar el servidor viejo tras ~7 días y limpiar accesos temporales y reglas de firewall.

## Notas
- El acceso maestro de la central solo funciona si central y tenant comparten servidor/Redis (el código de un solo uso
  vive en el Redis del servidor que lo emite). Se resuelve solo con el corte total.
- Vuelta atrás: relanzar el deploy de la central sin `api_url`; para un tenant, quitar su registro DNS propio.
