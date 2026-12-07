package handlers

import (
	"fmt"
	"net/http"
	"net/url"

	"github.com/Nigel2392/go-django/contrib/admin"
	auditlogs "github.com/Nigel2392/go-django/contrib/reports/audit_logs"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/permissions"
)

func shopEditAuditAction(r *http.Request, object attrs.Definer, model string, id any, label string, extraPermissions ...string) []auditlogs.LogEntryAction {
	if django.Global == nil || !django.AppInstalled("shop") || !permissions.HasObjectPermission(r, object, fmt.Sprintf("%s:edit", admin.AdminSite.Name())) ||
		!permissions.HasObjectPermission(r, object, extraPermissions...) {
		return nil
	}
	query := url.Values{"_next": {r.URL.Path}}
	return []auditlogs.LogEntryAction{&auditlogs.BaseAction{
		DisplayLabel: label,
		ActionURL:    admin.AdminSite.Reverse(fmt.Sprintf("shop:%s:edit", model), id) + "?" + query.Encode(),
	}}
}

func shopListAuditAction(r *http.Request, object attrs.Definer, model, label string) []auditlogs.LogEntryAction {
	if django.Global == nil || !django.AppInstalled("shop") || !permissions.HasObjectPermission(r, object, fmt.Sprintf("%s:view_list", admin.AdminSite.Name())) {
		return nil
	}
	return []auditlogs.LogEntryAction{&auditlogs.BaseAction{
		DisplayLabel: label,
		ActionURL:    admin.AdminSite.Reverse(fmt.Sprintf("shop:%s", model)),
	}}
}
