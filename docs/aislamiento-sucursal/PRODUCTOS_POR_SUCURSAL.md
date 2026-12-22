# Productos por sucursal: quién decide qué

Un producto es **un solo registro compartido** del tenant. Lo que cambia por sucursal es: dónde se puede vender, cuánto stock tiene y a qué precio.

| Pregunta | Mecanismo | Dónde vive | Cuándo manda |
|---|---|---|---|
| ¿En qué sucursales se vende? | **Asignación** | `tenant_product_branches` (`pkg/productbranch`) | **Siempre.** Sin filas = todas las sucursales. Con filas = solo esas. Es la única regla de disponibilidad del ERP (Tukifac): listado, ficha, escáner, venta, compras. |
| ¿Cuánto hay? | Stock por sucursal | `tenant_product_stocks` / `…_presentation_stocks` | Para vender o transferir. Un producto sin fila de stock en ninguna sucursal se muestra en todas con stock 0. |
| ¿A qué precio? | Precio por sucursal | `tenant_product_branch_prices`, `…sale_unit_branch_prices` | Si existe fila activa para la sucursal; si no, el precio base. |
| Sucursal «dueña» de un plato | **Heredado** | `tenant_products.branch_id` | **Solo en Tukichef** (carta del restaurante): un plato con `branch_id > 0` existe únicamente en esa sucursal. En Tukifac **no se usa**. |

## Cómo sabe el servidor si es Tukichef
Tukichef envía `X-Client-App: tukichef` en cada petición (`pkg/branch.IsRestaurantClient`). Tukifac no la envía. Sin la cabecera, el servidor trata la petición como ERP y **no** aplica la sucursal dueña (`productBranchDenied`, `FindProductByBarcodeScoped`).

Orden de despliegue: **backend primero** (la cabecera debe estar en la lista CORS antes de que salga un Tukichef que la envíe).

## Por qué existía el fallo
Un catálogo importado como «restaurante» queda con `is_restaurant = 1` y `branch_id` = sucursal de la importación. El listado del ERP ignoraba ese campo (filtra por stock) pero el escáner y la ficha lo aplicaban: el producto aparecía en la lista de otra sucursal, con stock, y al escanear su código decía «no existe».

## Pendiente (decisión de fondo, no urgente)
Unificar la carta de Tukichef también en `tenant_product_branches` y retirar `branch_id` como regla. Requiere migrar por tenant solo los que usan Tukichef de verdad (con comandas); no se puede inferir por producto.
