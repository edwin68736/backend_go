package restaurantperm

// CatalogEntry permiso de Tukichef tal como se guarda en tenant_permissions (product='tukichef').
// Key es la clave corta que viaja a los clientes (restaurant_permissions); Module/Action son la
// forma en BD. Los módulos llevan prefijo «rest_» para no chocar con los del ERP (p. ej. «pos»).
type CatalogEntry struct {
	Key    string
	Module string
	Action string
	Label  string
}

// Catalog catálogo completo de permisos de Tukichef. Debe cubrir exactamente AllKeys.
var Catalog = []CatalogEntry{
	{TablesView, "rest_tables", "view", "Ver salas y mesas"},
	{TablesOpen, "rest_tables", "open", "Abrir mesas y tomar pedidos"},
	{OrdersCreate, "rest_orders", "create", "Crear comandas"},
	{OrdersCharge, "rest_orders", "charge", "Cobrar y generar venta"},
	{OrdersCancel, "rest_orders", "cancel", "Anular comandas e ítems"},
	{OrdersPrice, "rest_orders", "price", "Modificar el precio de venta de los productos al vender"},
	{KitchenView, "rest_kitchen", "view", "Ver cocina y comandas"},
	{KitchenUpdate, "rest_kitchen", "update", "Cambiar estado de comandas"},
	{POSUse, "rest_pos", "use", "Usar el punto de venta rápido"},
	{CashView, "rest_cash", "view", "Ver caja"},
	{ProductsManage, "rest_catalog", "manage", "Gestionar carta, salas, mesas y repartidores"},
	{SettingsManage, "rest_settings", "manage", "Administrar el restaurante (ajustes, personal, reportes)"},
	{DeliveryView, "rest_delivery", "view", "Ver delivery"},
	{DeliveryUpdate, "rest_delivery", "update", "Gestionar entregas"},
	{SuppliesView, "rest_supplies", "view", "Ver insumos, stock y movimientos"},
	{SuppliesManage, "rest_supplies", "manage", "Crear y editar insumos"},
	{SuppliesPurchase, "rest_supplies", "purchase", "Comprar insumos, ingresos y mermas"},
	{RecipesViewCost, "rest_recipes", "view_cost", "Ver costos de insumos y recetas"},
	{RecipesView, "rest_recipes", "view", "Ver recetas"},
	{RecipesManage, "rest_recipes", "manage", "Crear, editar y borrar recetas"},
	{CashBalances, "rest_cash", "balances", "Ver saldos de cuentas y billeteras"},
}

// KeyFor devuelve la clave corta de un permiso module/action del catálogo Tukichef ("" si no es de Tukichef).
func KeyFor(module, action string) string {
	for _, e := range Catalog {
		if e.Module == module && e.Action == action {
			return e.Key
		}
	}
	return ""
}

// SystemRole rol de sistema de Tukichef: refleja una plantilla por tipo de empleado.
type SystemRole struct {
	Name        string
	BaseType    string
	Description string
}

// SystemRoles roles sembrados en cada tenant. Sus permisos son los de EmployeeTypeToKeys.
var SystemRoles = []SystemRole{
	{"Admin restaurante", "admin", "Acceso total a Tukichef"},
	{"Supervisor de sala", "supervisor", "Igual que administrador, sin ver saldos de cuentas"},
	{"Cajero de restaurante", "cashier", "Caja, cobro y anulación de comandas"},
	{"Mozo", "waiter", "Mesas y pedidos"},
	{"Cocina", "cook", "Pantalla de cocina y recetas (lectura)"},
	{"Repartidor", "driver", "Delivery"},
}

// SystemRoleKeys permisos del rol de sistema según su tipo base. El cajero de sistema puede cobrar
// (es el valor por defecto con que se da de alta un cajero).
func SystemRoleKeys(baseType string) []string {
	return EmployeeTypeToKeys(baseType, StaffFlags{CanCharge: true})
}

// CustomBaseTypes tipos base permitidos en roles creados por el tenant. admin/supervisor quedan
// reservados a los roles de sistema: dan acceso de gestión por tipo, sin pasar por permisos.
var CustomBaseTypes = []string{"cashier", "waiter", "cook", "driver"}
