package auditlogs

import (
	"context"
	"net/http"
	"sync"

	"github.com/Nigel2392/go-django/contrib/admin"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/contenttypes"
	"github.com/Nigel2392/go-django/src/core/logger"
)

var registerAdminHooksOnce sync.Once

func registerAdminHooks() {
	registerAdminHooksOnce.Do(func() {
		logEvent := func(hookName string, level logger.LogLevel, r *http.Request, model admin.Model, instance attrs.Definer) {
			if !Logs.IsReady() || instance == nil {
				return
			}
			ctx := context.Background()
			if r != nil {
				ctx = r.Context()
			}
			data := map[string]any{
				"instance_id": attrs.PrimaryKey(ctx, instance),
			}
			if model != nil {
				data["model_name"] = model.GetName()
			}
			if cTypeDef := contenttypes.DefinitionForObject(instance); cTypeDef != nil {
				data["content_type"] = cTypeDef.ContentType()
			}
			if _, err := Log(ctx, hookName, level, instance, data); err != nil {
				logger.Warn(r.Context(),

					err)
			}
		}

		admin.HOOK_MODEL_ADD.RegisterHook(0, func(_ *admin.Admin, r *http.Request, model admin.Model, instance attrs.Definer) {
			logEvent(string(admin.HOOK_MODEL_ADD), logger.INF, r, model, instance)
		})
		admin.HOOK_MODEL_EDIT.RegisterHook(0, func(_ *admin.Admin, r *http.Request, model admin.Model, instance attrs.Definer) {
			logEvent(string(admin.HOOK_MODEL_EDIT), logger.INF, r, model, instance)
		})
		admin.HOOK_MODEL_DELETE.RegisterHook(0, func(_ *admin.Admin, r *http.Request, model admin.Model, instances []attrs.Definer) {
			for _, instance := range instances {
				logEvent(string(admin.HOOK_MODEL_DELETE), logger.WRN, r, model, instance)
			}
		})
	})
}
