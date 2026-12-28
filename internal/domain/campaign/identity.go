package campaign

import "slices"

// Identity is an authenticated caller resolved from a verified Ward token.
type Identity struct {
	AppID   string
	UserID  string
	Roles   []string
	Machine bool
}

// HasRole reports whether the identity carries the given application role.
func (id Identity) HasRole(role string) bool {
	return slices.Contains(id.Roles, role)
}

// IsHuman reports whether the identity belongs to a human user rather than a
// machine token or anonymous caller.
func (id Identity) IsHuman() bool {
	return !id.Machine && id.UserID != ""
}

// Manages reports whether id is authorized to administer campaigns for a.
func Manages(id Identity, a App) bool {
	return id.AppID == a.AdminApp && id.HasRole(a.AdminRole)
}

// CanProvision reports whether id is authorized to activate prepared enrollment
// targets under cfg.
func CanProvision(id Identity, cfg EnrollmentConfig) bool {
	return len(cfg.Targets) > 0 && id.IsHuman() && id.AppID == cfg.AdminApp && id.HasRole(cfg.Role)
}
