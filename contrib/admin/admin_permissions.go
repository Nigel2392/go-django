package admin

import (
	"net/http"
	"strings"

	"github.com/Nigel2392/go-django/src/permissions"
)

// Admin permission capability constants centralize admin permission identifiers across apps, models, and views.
const (
	PERM_ACCESS_ADMIN = "access_admin"
	PERM_VIEW_APP     = "view_app"
	PERM_VIEW_LIST    = "view_list"
	PERM_ADD          = "add"
	PERM_EDIT         = "edit"
	PERM_DELETE       = "delete"
	PERM_BULK_DELETE  = "bulk_delete"
	PERM_BULK_ACTIONS = "bulk_actions"
	PERM_EXPORT       = "export"
)

// Permission formats a site-scoped permission string by prefixing the admin site name to the given capability parts.
func (a *Admin) Permission(parts ...string) string {
	if len(parts) == 0 {
		if a == nil {
			return ""
		}
		return a.name
	}

	if a == nil || a.name == "" {
		return strings.Join(parts, ":")
	}

	return a.name + ":" + strings.Join(parts, ":")
}

// viewPermissionsGetter extracts explicit view permissions configured on an admin view so model permission checks honor overrides.
type viewPermissionsGetter interface {
	ViewPermissions() []string
}

// viewPermissionsFrom returns the configured permissions from a view when it exposes ViewPermissions.
func viewPermissionsFrom(v any) []string {
	if v == nil {
		return nil
	}
	if pg, ok := v.(viewPermissionsGetter); ok {
		return pg.ViewPermissions()
	}
	return nil
}

// modelPermissionTester resolves bare admin capabilities and custom view permissions for a model before checking object permissions.
type modelPermissionTester struct {
	adminSite   *Admin
	model       Model
	resolveView func(adminSite *Admin, capability string) []string
}

func (t *modelPermissionTester) resolveAdmin(r *http.Request) *Admin {
	if t.adminSite != nil {
		return t.adminSite
	}
	if r != nil {
		return AdminFromContext(r.Context())
	}
	return nil
}

func (t *modelPermissionTester) resolvePermissions(r *http.Request, perms ...string) []string {
	if len(perms) == 0 {
		return nil
	}
	adminSite := t.resolveAdmin(r)
	resolved := make([]string, 0, len(perms))
	for _, perm := range perms {
		if perm == "" || strings.Contains(perm, ":") {
			resolved = append(resolved, perm)
			continue
		}
		if t.resolveView != nil {
			if viewPerms := t.resolveView(adminSite, perm); len(viewPerms) > 0 {
				resolved = append(resolved, viewPerms...)
				continue
			}
		}
		if adminSite != nil {
			resolved = append(resolved, adminSite.Permission(perm))
		} else {
			resolved = append(resolved, perm)
		}
	}
	return resolved
}

// HasPermission resolves model capabilities and checks object permissions against the model's prototype object.
func (t *modelPermissionTester) HasPermission(r *http.Request, perms ...string) bool {
	if t == nil || t.model == nil {
		return false
	}
	return t.HasObjectPermission(r, t.model.GetObject(), perms...)
}

// HasObjectPermission resolves model capabilities and checks object permissions against obj, defaulting to the model object when nil.
func (t *modelPermissionTester) HasObjectPermission(r *http.Request, obj interface{}, perms ...string) bool {
	if t == nil || t.model == nil {
		return false
	}
	if obj == nil {
		obj = t.model.GetObject()
	}
	resolved := t.resolvePermissions(r, perms...)
	return permissions.HasObjectPermission(r, obj, resolved...)
}
