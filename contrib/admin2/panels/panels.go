package panels

import (
	"context"
	"iter"
	"net/http"

	"github.com/Nigel2392/go-django/contrib/admin"
	"github.com/Nigel2392/go-django/contrib/admin/compare"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/forms"
)

type (
	Panel                 = admin.Panel
	BoundPanel            = admin.BoundPanel
	FormPanel             = admin.FormPanel
	MultiPanel            = admin.MultiPanel
	ValidatorPanel        = admin.ValidatorPanel
	FormSetupPanel        = admin.FormSetupPanel
	FormSetMap            = admin.FormSetMap
	FormSetObject         = admin.FormSetObject
	PanelTree             = admin.PanelTree
	AlertType             = admin.AlertType
	AlertPanel            = admin.AlertPanel
	TabPanel              = admin.TabPanel
	JSONDetailPanel       = admin.JSONDetailPanel
	OutputtableTitlePanel = admin.OutputtableTitlePanel
	PanelContext          = admin.PanelContext
)

const (
	ALERT_INFO      = admin.ALERT_INFO
	ALERT_SUCCESS   = admin.ALERT_SUCCESS
	ALERT_WARNING   = admin.ALERT_WARNING
	ALERT_ERROR     = admin.ALERT_ERROR
	PANEL_ID_PREFIX = admin.PANEL_ID_PREFIX
)

func FieldPanel(fieldname string, className ...string) Panel {
	return admin.FieldPanel(fieldname, className...)
}

func HiddenFieldPanel(fieldname string, className ...string) Panel {
	return admin.HiddenFieldPanel(fieldname, className...)
}

func TitlePanel(panel Panel, classname ...string) OutputtableTitlePanel {
	return admin.TitlePanel(panel, classname...)
}

func RowPanel(panels ...Panel) Panel {
	return admin.RowPanel(panels...)
}

func LabeledRowPanel(label any, helpText any, panels ...Panel) Panel {
	return admin.LabeledRowPanel(label, helpText, panels...)
}

func PanelGroup(panels ...Panel) Panel {
	return admin.PanelGroup(panels...)
}

func LabeledPanelGroup(label any, helpText any, panels ...Panel) Panel {
	return admin.LabeledPanelGroup(label, helpText, panels...)
}

func TabbedPanel(tabs ...TabPanel) Panel {
	return admin.TabbedPanel(tabs...)
}

func PanelTab(title any, panels ...Panel) TabPanel {
	return admin.PanelTab(title, panels...)
}

func PanelClass(className string, panel Panel) Panel {
	return admin.PanelClass(className, panel)
}

func NewPanelTree(panels ...Panel) *PanelTree {
	return admin.NewPanelTree(panels...)
}

func PanelComparison(ctx context.Context, panels []Panel, oldInstance attrs.Definer, newInstance attrs.Definer, mustWrap ...bool) (compare.Comparison, error) {
	return admin.PanelComparison(ctx, panels, oldInstance, newInstance, mustWrap...)
}

func BindPanels(panels []Panel, r *http.Request, panelCount map[string]int, form forms.Form, ctx context.Context, instance attrs.Definer, boundFields map[string]forms.BoundField, formsets FormSetObject) iter.Seq2[int, BoundPanel] {
	return admin.BindPanels(panels, r, panelCount, form, ctx, instance, boundFields, formsets)
}

func BuildPanelID(key string, panelCount map[string]int, extra ...string) string {
	return admin.BuildPanelID(key, panelCount, extra...)
}

func NewPanelContext(r *http.Request, panel Panel, boundPanel BoundPanel) *PanelContext {
	return admin.NewPanelContext(r, panel, boundPanel)
}
