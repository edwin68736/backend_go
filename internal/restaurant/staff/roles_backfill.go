package staff

import (
	"fmt"
	"sort"
	"strings"

	"tukifac/pkg/database"
	"tukifac/pkg/restaurantperm"

	"gorm.io/gorm"
)

// BackfillResult resumen de BackfillStaffRoles.
type BackfillResult struct {
	Assigned     int // personas a las que se asignó un rol
	DerivedRoles int // roles propios creados porque ningún rol de sistema igualaba sus permisos
	Skipped      int // personas con tipo desconocido (se dejan sin rol, como estaban)
}

func keySetID(keys []string) string {
	c := append([]string{}, keys...)
	sort.Strings(c)
	return strings.Join(c, ",")
}

// BackfillStaffRoles asigna role_id a todo el personal que aún usa la plantilla por tipo, SIN cambiar
// sus permisos efectivos: si la plantilla coincide exactamente con el rol de sistema de su tipo se usa
// ese; si no (p. ej. un cajero sin «cobrar») se crea un rol propio con esos permisos exactos; nunca se
// redondea a un rol más amplio. Todo en una transacción que verifica, persona por persona, que los
// permisos antes y después sean idénticos. Idempotente. No cambia employee_type ni los flags.
func BackfillStaffRoles(db *gorm.DB) (BackfillResult, error) {
	var res BackfillResult
	err := db.Transaction(func(tx *gorm.DB) error {
		if err := SeedRestaurantRoles(tx); err != nil {
			return err
		}
		svc := &Service{db: tx}

		var rows []database.TenantRestaurantStaff
		if err := tx.Where("role_id IS NULL").Find(&rows).Error; err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}

		// Rol de sistema por tipo base, con sus permisos reales (por si se editaron a mano).
		type sysRole struct {
			id   uint
			name string
			set  string
		}
		sys := map[string]sysRole{}
		for _, sr := range restaurantperm.SystemRoles {
			var r database.TenantRole
			if err := tx.Where("name = ? AND product = ?", sr.Name, database.ProductTukichef).First(&r).Error; err != nil {
				return fmt.Errorf("rol de sistema %s: %w", sr.Name, err)
			}
			keys, err := svc.roleKeys(r.ID)
			if err != nil {
				return err
			}
			sys[sr.BaseType] = sysRole{id: r.ID, name: r.Name, set: keySetID(keys)}
		}

		derived := map[string]uint{} // «tipo|conjunto» → rol propio ya creado en esta pasada
		for i := range rows {
			st := &rows[i]
			et := normalizeEmployeeType(st.EmployeeType)
			base, ok := sys[et]
			if !ok {
				res.Skipped++
				continue
			}
			before, err := svc.computePermissionKeys(st.UserID)
			if err != nil {
				return err
			}
			if !st.IsActive {
				// Inactivo: computePermissionKeys no lo ve; se calcula con la misma plantilla.
				f := staffFlags(st)
				before = restaurantperm.EmployeeTypeToKeys(et, restaurantperm.StaffFlags{CanCharge: f.CanCharge,
					CanDiscount: f.CanDiscount, CanOpenTable: f.CanOpenTable, KitchenAccess: f.KitchenAccess, DeliveryAccess: f.DeliveryAccess})
			}
			want := keySetID(before)
			roleID := base.id
			if want != base.set {
				if !validBaseType(et) {
					return fmt.Errorf("persona %d (%s): sus permisos no coinciden con el rol de sistema y el tipo no admite roles propios", st.UserID, et)
				}
				dk := et + "|" + want
				id, seen := derived[dk]
				if !seen {
					name := fmt.Sprintf("%s (permisos propios %d)", base.name, len(derived)+1)
					r := database.TenantRole{Name: name, Description: "Creado al unificar roles: conserva los permisos que ya tenía esta persona",
						Product: database.ProductTukichef, BaseType: et}
					if err := tx.Create(&r).Error; err != nil {
						return err
					}
					if err := svc.setRoleKeys(tx, r.ID, before); err != nil {
						return err
					}
					id = r.ID
					derived[dk] = id
					res.DerivedRoles++
				}
				roleID = id
			}
			if err := tx.Model(&database.TenantRestaurantStaff{}).Where("id = ?", st.ID).UpdateColumn("role_id", roleID).Error; err != nil {
				return err
			}
			if st.IsActive {
				after, err := svc.computePermissionKeys(st.UserID)
				if err != nil {
					return err
				}
				if keySetID(after) != want {
					return fmt.Errorf("persona %d: los permisos cambiarían al asignar el rol (antes %s, después %s)", st.UserID, want, keySetID(after))
				}
			}
			res.Assigned++
		}
		return nil
	})
	return res, err
}
