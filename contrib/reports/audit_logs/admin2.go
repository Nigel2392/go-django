package auditlogs

import (
	"context"
	"net/http"
	"sync"

	"github.com/Nigel2392/go-django/contrib/admin2"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/contenttypes"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/views/list"
)

var registerAdmin2HooksOnce sync.Once

var entryLabels = map[string]func(context.Context) string{
	"ID":          trans.S("ID"),
	"Type":        trans.S("Type"),
	"Level":       trans.S("Level"),
	"User":        trans.S("User"),
	"ContentType": trans.S("Content Type"),
	"ObjectID":    trans.S("Object ID"),
	"Timestamp":   trans.S("Timestamp"),
	"Data":        trans.S("Data"),
}

// EntryAdmin configures the read-only admin2 model definition for audit log entries.
var EntryAdmin admin2.ModelConfig = admin2.ModelOptions[*Entry]{
	Model:        &Entry{},
	NameOverride: "entry",
	Label:        trans.S("Audit Log"),
	PluralLabel:  trans.S("Audit Logs"),
	Menu: admin2.ModelMenuOptions{
		Exclude: true,
	},
	BindModel: func(_ *admin2.Admin, _ admin2.App, base *admin2.OptionsModel[*Entry]) (admin2.Model, error) {
		return &entryModel{OptionsModel: base}, nil
	},
}

type entryModel struct {
	*admin2.OptionsModel[*Entry]
}

func (m *entryModel) ListColumn(_ context.Context, field string) list.ListColumn[*Entry] {
	labelFn := entryLabels[field]
	if labelFn == nil {
		if meta := attrs.GetModelMeta(m.GetObject()); meta != nil {
			if def, ok := meta.Definitions().Field(field); ok {
				labelFn = def.Label
			}
		}
	}
	if labelFn == nil {
		labelFn = trans.S(field)
	}
	return list.FieldColumn[*Entry](labelFn, field)
}

func registerAdmin2Hooks() {
	registerAdmin2HooksOnce.Do(func() {
		logEvent := func(hookName string, level logger.LogLevel, r *http.Request, model admin2.Model, instance attrs.Definer) {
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
				logger.Warn(err)
			}
		}

		admin2.HOOK_MODEL_ADD.RegisterHook(0, func(_ *admin2.Admin, r *http.Request, model admin2.Model, instance attrs.Definer) {
			logEvent(string(admin2.HOOK_MODEL_ADD), logger.INF, r, model, instance)
		})
		admin2.HOOK_MODEL_EDIT.RegisterHook(0, func(_ *admin2.Admin, r *http.Request, model admin2.Model, instance attrs.Definer) {
			logEvent(string(admin2.HOOK_MODEL_EDIT), logger.INF, r, model, instance)
		})
		admin2.HOOK_MODEL_DELETE.RegisterHook(0, func(_ *admin2.Admin, r *http.Request, model admin2.Model, instances []attrs.Definer) {
			for _, instance := range instances {
				logEvent(string(admin2.HOOK_MODEL_DELETE), logger.WRN, r, model, instance)
			}
		})
	})
}
