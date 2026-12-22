package restaurantperm

// Claves cortas para cache Redis y JWT liviano (no lista completa en token).
const (
	TablesView      = "t.v"
	TablesOpen      = "t.o"
	OrdersCreate    = "o.c"
	OrdersCharge    = "o.ch" // cobrar / generar venta (POS, mesa, ventas)
	OrdersCancel    = "o.cx" // anular comandas / ítems (requiere PIN de operaciones)
	OrdersPrice     = "o.pr" // orders.price: cambiar el precio de venta de un producto del catálogo al vender (no afecta a productos manuales)
	KitchenView     = "k.v"
	KitchenUpdate   = "k.u"
	POSUse          = "p.u"
	CashView        = "c.v"
	ProductsManage  = "g.p"
	SettingsManage  = "s.m"
	DeliveryView    = "d.v"
	DeliveryUpdate  = "d.u"
	SuppliesView    = "sp.v" // supplies.view: ver insumos, stock y movimientos
	SuppliesManage  = "sp.m" // supplies.manage: crear y editar insumos y sus unidades de compra
	SuppliesPurchase = "sp.p" // supplies.purchase: comprar insumos, proveedores, ingresos y mermas
	RecipesViewCost = "rc.c" // recipes.view_cost: ver y fijar costos de insumos y recetas
	RecipesView      = "rc.v" // recipes.view: ver recetas y para cuánto alcanza (sin costos)
	RecipesManage    = "rc.m" // recipes.manage: crear, editar y borrar recetas
	CashBalances     = "c.b" // cash.balances: ver saldos de cuentas bancarias y billeteras
)

// AllKeys lista completa para invalidación / admin.
var AllKeys = []string{
	TablesView, TablesOpen, OrdersCreate, OrdersCharge, OrdersCancel,
	KitchenView, KitchenUpdate, POSUse, CashView,
	ProductsManage, SettingsManage, DeliveryView, DeliveryUpdate,
	SuppliesView, SuppliesManage, SuppliesPurchase, RecipesViewCost, RecipesManage, // por defecto solo administrador y supervisor
	RecipesView, // además, cocina
	CashBalances, // por defecto solo administrador (el supervisor no)
	OrdersPrice,  // por defecto administrador, supervisor y cajero/vendedor
}

// LegacyRoleToKeys mapeo retrocompatible restaurant_role → permisos.
func LegacyRoleToKeys(role string) []string {
	switch role {
	case "admin":
		return append([]string{}, AllKeys...)
	case "vendedor":
		return []string{TablesView, TablesOpen, OrdersCreate, OrdersCharge, OrdersCancel, OrdersPrice, KitchenView, POSUse, CashView, DeliveryView}
	case "mozo":
		return []string{TablesView, TablesOpen, OrdersCreate}
	case "cocinero":
		return []string{KitchenView, KitchenUpdate, RecipesView}
	default:
		return nil
	}
}

// EmployeeTypeToKeys plantilla por tipo de empleado (staff v2).
func EmployeeTypeToKeys(employeeType string, flags StaffFlags) []string {
	switch employeeType {
	case "admin":
		return append([]string{}, AllKeys...)
	case "supervisor":
		// Igual que el administrador salvo ver saldos de cuentas (hoy reservado al tipo admin).
		keys := make([]string, 0, len(AllKeys))
		for _, k := range AllKeys {
			if k != CashBalances {
				keys = append(keys, k)
			}
		}
		return keys
	case "cashier", "cajero", "vendedor":
		keys := []string{TablesView, TablesOpen, OrdersCreate, OrdersCancel, OrdersPrice, POSUse, CashView, KitchenView}
		if flags.CanCharge {
			keys = append(keys, OrdersCharge)
		}
		return keys
	case "waiter":
		keys := []string{TablesView, TablesOpen, OrdersCreate}
		return keys
	case "cook":
		return []string{KitchenView, KitchenUpdate, RecipesView}
	case "driver":
		return []string{DeliveryView, DeliveryUpdate}
	default:
		return nil
	}
}

// StaffFlags capacidades granulares en fila staff.
type StaffFlags struct {
	CanCharge      bool
	CanDiscount    bool
	CanOpenTable   bool
	KitchenAccess  bool
	DeliveryAccess bool
}

// StationAllowedTypes estaciones de login PIN en UI.
func StationAllowedTypes(station string) []string {
	switch station {
	case "waiter", "mozo":
		return []string{"waiter", "mozo"}
	case "cashier", "cajero":
		return []string{"cashier", "vendedor"}
	case "kitchen", "cocina":
		return []string{"cook", "cocinero"}
	case "delivery":
		return []string{"driver"}
	case "admin":
		return []string{"admin", "supervisor"}
	default:
		return nil
	}
}
