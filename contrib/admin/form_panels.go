package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"sort"
	"strings"

	"github.com/Nigel2392/go-django/contrib/admin/compare"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/queries/src/fields/formfields"
	"github.com/Nigel2392/go-django/src/core/assert"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/except"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/forms"
	"github.com/Nigel2392/go-django/src/forms/fields"
	"github.com/Nigel2392/go-django/src/forms/formsets"
	"github.com/Nigel2392/go-django/src/forms/media"
	"github.com/Nigel2392/go-django/src/forms/modelforms"
	"github.com/Nigel2392/go-django/src/forms/widgets"
	"github.com/Nigel2392/go-django/src/forms/widgets/chooser"
	"github.com/Nigel2392/versatile"
	"github.com/a-h/templ"
	"github.com/elliotchance/orderedmap/v2"
)

func panelTypeName(panel Panel) string {
	var rT = reflect.TypeOf(panel)
	for rT.Kind() == reflect.Ptr {
		rT = rT.Elem()
	}
	return strings.ToLower(rT.Name())
}

func panelPathPart(panel Panel, suffix any) string {
	if suffix == nil {
		return panelTypeName(panel)
	}
	return fmt.Sprintf("%s-%s", panelTypeName(panel), suffix)
}

type PanelTree struct {
	Parent      *PanelTree
	ContentPath []string
	Panels      []Panel
	Nodes       *orderedmap.OrderedMap[string, *PanelTree]
}

func (p *PanelTree) FindNode(contentPath []string) *PanelTree {
	return p.findNode(contentPath, 0)
}

func (p *PanelTree) findNode(contentPath []string, index int) *PanelTree {
	if index >= len(contentPath) {
		return p
	}

	var key = contentPath[index]
	var child, ok = p.Nodes.Get(key)
	if !ok {
		return nil
	}

	return child.findNode(contentPath, index+1)
}

func newPanelTree(panels []Panel, parent *PanelTree, contentPath []string) *PanelTree {
	var root = &PanelTree{
		Panels:      panels,
		Parent:      parent,
		Nodes:       orderedmap.NewOrderedMap[string, *PanelTree](),
		ContentPath: contentPath,
	}

	for i, panel := range panels {
		var key = fmt.Sprintf(
			"%s-%d",
			panelTypeName(panel), i,
		)

		if mp, ok := panel.(MultiPanel); ok {
			var child = newPanelTree(mp.Children(), root, append(contentPath, key))
			root.Nodes.Set(key, child)
			continue
		}

		root.Nodes.Set(key, &PanelTree{
			Parent:      root,
			Panels:      []Panel{panel},
			Nodes:       orderedmap.NewOrderedMap[string, *PanelTree](),
			ContentPath: append(contentPath, key),
		})
	}

	return root
}

func NewPanelTree(panels ...Panel) *PanelTree {
	return newPanelTree(panels, nil, []string{})
}

type Panel interface {
	Fields() []string
	ClassName() string
	Class(classes string) Panel
	Comparison(ctx context.Context, oldInstance attrs.Definer, newInstance attrs.Definer) (compare.Comparison, error)
	Bind(r *http.Request, panelCount map[string]int, form forms.Form, ctx context.Context, instance attrs.Definer, boundFields map[string]forms.BoundField, formset FormSetObject) BoundPanel
}

type ValidatorPanel interface {
	Panel
	Validate(r *http.Request, ctx context.Context, form forms.Form, data map[string]any) []error
}

/*
map[string]any ( map[string]any -> recursively, []formsets.BaseFormSetForm, formsets.BaseFormSetForm)
*/
type FormSetMap map[string]FormSetObject

// This can be either map[string]any, []formsets.BaseFormSetForm or formsets.BaseFormSetForm
type FormSetObject any

type FormPanel interface {
	Panel
	Forms(r *http.Request, ctx context.Context, instance attrs.Definer) (FormSetObject, []formsets.BaseFormSetForm, error)
}

type FormSetupPanel interface {
	FormSetup(r *http.Request, form forms.Form)
}

type MultiPanel interface {
	Panel
	Children() []Panel
}

type BoundPanel interface {
	Hidden() bool
	Component() templ.Component
	Render() template.HTML
}

func PanelComparison(ctx context.Context, panels []Panel, oldInstance attrs.Definer, newInstance attrs.Definer, mustWrap ...bool) (compare.Comparison, error) {
	var comparisons = make([]compare.Comparison, 0, len(panels))
	for _, panel := range panels {
		var comp, err = panel.Comparison(ctx, oldInstance, newInstance)
		if err != nil {
			return nil, err
		}

		if comp == nil {
			continue
		}

		if unwrapper, ok := comp.(compare.ComparisonWrapper); ok {
			comparisons = append(comparisons, unwrapper.Unwrap()...)
		} else {
			comparisons = append(comparisons, comp)
		}
	}

	if len(comparisons) == 1 && (len(mustWrap) == 0 || !mustWrap[0]) {
		return comparisons[0], nil
	}

	if len(comparisons) == 0 {
		return nil, nil
	}

	return compare.MultipleComparison(ctx, comparisons...), nil
}

type fieldPanel struct {
	fieldname string
	classname string
}

func (f *fieldPanel) Fields() []string {
	return []string{f.fieldname}
}

func (f *fieldPanel) ClassName() string {
	return f.classname
}

func (f *fieldPanel) Class(classname string) Panel {
	f.classname = classname
	return f
}

func (f *fieldPanel) Validate(r *http.Request, ctx context.Context, form forms.Form, data map[string]any) []error {
	return nil
}

func (f *fieldPanel) Comparison(ctx context.Context, oldInstance attrs.Definer, newInstance attrs.Definer) (compare.Comparison, error) {
	return compare.GetComparison(
		ctx,
		nil,
		nil,
		f.fieldname,
		oldInstance,
		newInstance,
	)
}

func (f *fieldPanel) Bind(r *http.Request, _ map[string]int, form forms.Form, ctx context.Context, instance attrs.Definer, boundFields map[string]forms.BoundField, _ FormSetObject) BoundPanel {
	var bf, ok = boundFields[f.fieldname]
	if !ok {
		panic(fmt.Sprintf("Field %s not found in bound fields: %v", f.fieldname, boundFields))
	}

	return &BoundFormPanel[forms.Form, *fieldPanel]{
		Panel:      f,
		Form:       form,
		Context:    ctx,
		BoundField: bf,
		Request:    r,
	}
}

func FieldPanel(fieldname string, className ...string) Panel {
	var c string
	if len(className) > 0 {
		c = className[0]
	}
	return &fieldPanel{
		fieldname: fieldname,
		classname: c,
	}
}

type hiddenFieldPanel struct {
	fieldPanel
}

func (f *hiddenFieldPanel) FormSetup(r *http.Request, form forms.Form) {
	fld, ok := form.Field(f.fieldname)
	if !ok {
		panic(fmt.Sprintf("Field %s not found in fields: %v", f.fieldname, form.FieldMap().Keys()))
	}

	fld.Hide(true)
}

func (f *hiddenFieldPanel) Bind(r *http.Request, _ map[string]int, form forms.Form, ctx context.Context, instance attrs.Definer, boundFields map[string]forms.BoundField, _ FormSetObject) BoundPanel {
	var bf, ok = boundFields[f.fieldname]
	if !ok {
		panic(fmt.Sprintf("Field %s not found in bound fields: %v", f.fieldname, boundFields))
	}

	return &BoundFormPanel[forms.Form, *hiddenFieldPanel]{
		Panel:      f,
		Form:       form,
		Context:    ctx,
		BoundField: bf,
		Request:    r,
	}
}

func HiddenFieldPanel(fieldname string, className ...string) Panel {
	var c string
	if len(className) > 0 {
		c = className[0]
	}
	return &hiddenFieldPanel{
		fieldname: fieldname,
		classname: c,
	}
}

type titlePanel struct {
	Panel
	classname    string
	outputFields []string
}

func (t *titlePanel) Class(classname string) Panel {
	t.classname = classname
	return t
}

func (t *titlePanel) ClassName() string {
	return t.classname
}

func (t *titlePanel) Fields() []string {
	return t.Panel.Fields()
}

func (t *titlePanel) WithOutputFields(fields ...string) Panel {
	t.outputFields = fields
	return t
}

func (f *titlePanel) Validate(r *http.Request, ctx context.Context, form forms.Form, data map[string]any) []error {
	if v, ok := f.Panel.(ValidatorPanel); ok {
		return v.Validate(r, ctx, form, data)
	}
	return nil
}

func (t *titlePanel) Bind(r *http.Request, panelCount map[string]int, form forms.Form, ctx context.Context, instance attrs.Definer, boundFields map[string]forms.BoundField, formsets FormSetObject) BoundPanel {
	var panel = t.Panel.Bind(r, panelCount, form, ctx, instance, boundFields, formsets)
	if panel == nil {
		return nil
	}

	var outputIds []string
	for _, field := range t.outputFields {
		var bf, ok = boundFields[field]
		if !ok {
			except.Fail(
				http.StatusInternalServerError,
				fmt.Sprintf("Field %s not found in bound fields: %v", field, boundFields),
			)
			continue
		}

		outputIds = append(outputIds, bf.ID())
	}

	return &BoundTitlePanel[forms.Form, *titlePanel]{
		Panel:      t,
		BoundPanel: panel,
		Context:    ctx,
		Request:    r,
		OutputIds:  outputIds,
	}
}

type OutputtableTitlePanel interface {
	Panel
	WithOutputFields(...string) Panel
}

func TitlePanel(panel Panel, classname ...string) OutputtableTitlePanel {
	var c string
	if len(classname) > 0 {
		c = classname[0]
	}
	return &titlePanel{
		Panel:     panel,
		classname: c,
	}
}

type rowPanel struct {
	panels    []Panel
	Label     func(context.Context) string
	HelpText  func(context.Context) string
	classname string
}

func (f *rowPanel) Children() []Panel {
	return f.panels
}

func (f *rowPanel) Forms(r *http.Request, ctx context.Context, instance attrs.Definer) (FormSetObject, []formsets.BaseFormSetForm, error) {
	var m FormSetMap = make(map[string]FormSetObject)
	var l = make([]formsets.BaseFormSetForm, 0)
	for i, panel := range f.panels {
		if fp, ok := panel.(FormPanel); ok {
			f, formList, err := fp.Forms(r, ctx, instance)
			if err != nil {
				logger.Errorf("rowPanel.Forms: error getting forms from panel: %v", err)
				continue
			}
			m[panelPathPart(panel, i)] = f
			l = append(l, formList...)
		}
	}
	return m, l, nil
}

func (m *rowPanel) Class(classname string) Panel {
	m.classname = classname
	return m
}

func (m *rowPanel) ClassName() string {
	return m.classname
}

func (m *rowPanel) Fields() []string {
	var fields = make([]string, 0)
	for _, panel := range m.panels {
		fields = append(fields, panel.Fields()...)
	}
	return fields
}

func (f *rowPanel) Validate(r *http.Request, ctx context.Context, form forms.Form, data map[string]any) []error {
	var errs []error
	for _, panel := range f.panels {
		if v, ok := panel.(ValidatorPanel); ok {
			errs = append(errs, v.Validate(r, ctx, form, data)...)
		}
	}
	return errs
}

func (m *rowPanel) Bind(r *http.Request, panelCount map[string]int, form forms.Form, ctx context.Context, instance attrs.Definer, boundFields map[string]forms.BoundField, formsets FormSetObject) BoundPanel {
	var panels = make([]BoundPanel, 0, len(m.panels))
	for _, panel := range BindPanels(m.panels, r, panelCount, form, ctx, instance, boundFields, formsets) {
		panels = append(panels, panel)
	}
	return &BoundRowPanel[forms.Form]{
		LabelFn:    m.Label,
		HelpTextFn: m.HelpText,
		Panel:      m,
		Panels:     panels,
		PanelIndex: panelCount,
		Context:    ctx,
		Request:    r,
		Form:       form,
	}
}

func (f *rowPanel) Comparison(ctx context.Context, oldInstance attrs.Definer, newInstance attrs.Definer) (compare.Comparison, error) {
	return PanelComparison(ctx, f.panels, oldInstance, newInstance)
}

func LabeledRowPanel(label any, helpText any, panels ...Panel) Panel {
	if pnl, ok := label.(Panel); ok {
		panels = append([]Panel{pnl}, panels...)
		label = nil
	}

	if pnl, ok := helpText.(Panel); ok {
		panels = append([]Panel{pnl}, panels...)
		helpText = nil
	}

	return &rowPanel{
		panels:   panels,
		Label:    trans.GetTextFunc(label),
		HelpText: trans.GetTextFunc(helpText),
	}
}

func RowPanel(panels ...Panel) Panel {
	return &rowPanel{
		panels: panels,
	}
}

type panelGroup struct {
	panels    []Panel
	Label     func(context.Context) string
	HelpText  func(context.Context) string
	classname string
}

func (f *panelGroup) Children() []Panel {
	return f.panels
}

func (f *panelGroup) Forms(r *http.Request, ctx context.Context, instance attrs.Definer) (FormSetObject, []formsets.BaseFormSetForm, error) {
	var fmap FormSetMap = make(map[string]FormSetObject)
	var l = make([]formsets.BaseFormSetForm, 0)
	for i, panel := range f.panels {
		if fp, ok := panel.(FormPanel); ok {
			f, formList, err := fp.Forms(r, ctx, instance)
			if err != nil {
				return nil, nil, err
			}
			fmap[panelPathPart(panel, i)] = f
			l = append(l, formList...)
		}
	}
	return fmap, l, nil
}

func (g *panelGroup) Fields() []string {
	var fields = make([]string, 0, len(g.panels))
	for _, panel := range g.panels {
		fields = append(fields, panel.Fields()...)
	}
	return fields
}

func (g *panelGroup) ClassName() string {
	return g.classname
}

func (g *panelGroup) Class(classname string) Panel {
	g.classname = classname
	return g
}

func (f *panelGroup) Validate(r *http.Request, ctx context.Context, form forms.Form, data map[string]any) []error {
	var errs []error
	for _, panel := range f.panels {
		if v, ok := panel.(ValidatorPanel); ok {
			errs = append(errs, v.Validate(r, ctx, form, data)...)
		}
	}
	return errs
}

func (g *panelGroup) Bind(r *http.Request, panelCount map[string]int, form forms.Form, ctx context.Context, instance attrs.Definer, boundFields map[string]forms.BoundField, formsets FormSetObject) BoundPanel {
	var panels = make([]BoundPanel, 0, len(g.panels))
	for _, panel := range BindPanels(g.panels, r, panelCount, form, ctx, instance, boundFields, formsets) {
		panels = append(panels, panel)
	}
	return &BoundPanelGroup[forms.Form]{
		LabelFn:    g.Label,
		HelpTextFn: g.HelpText,
		Panel:      g,
		Panels:     panels,
		PanelIndex: panelCount,
		Context:    ctx,
		Request:    r,
		Form:       form,
	}
}

func (f *panelGroup) Comparison(ctx context.Context, oldInstance attrs.Definer, newInstance attrs.Definer) (compare.Comparison, error) {
	return PanelComparison(ctx, f.panels, oldInstance, newInstance)
}

func LabeledPanelGroup(label any, helpText any, panels ...Panel) Panel {
	if pnl, ok := label.(Panel); ok {
		panels = append([]Panel{pnl}, panels...)
		label = nil
	}

	if pnl, ok := helpText.(Panel); ok {
		panels = append([]Panel{pnl}, panels...)
		helpText = nil
	}

	return &panelGroup{
		panels:   panels,
		Label:    trans.GetTextFunc(label),
		HelpText: trans.GetTextFunc(helpText),
	}
}

func PanelGroup(panels ...Panel) Panel {
	return &panelGroup{
		panels: panels,
	}
}

type AlertType string

const (
	ALERT_INFO    AlertType = "info"
	ALERT_SUCCESS AlertType = "success"
	ALERT_WARNING AlertType = "warning"
	ALERT_ERROR   AlertType = "danger"
)

type AlertPanel struct {
	Type         AlertType
	Label        any
	HTML         any
	TemplateFile string
	Classnames   string
}

func (a *AlertPanel) Fields() []string {
	return []string{}
}

func (a *AlertPanel) ClassName() string {
	return a.Classnames
}

func (a *AlertPanel) Class(classes string) Panel {
	a.Classnames = classes
	return a
}

func (f *AlertPanel) Comparison(ctx context.Context, oldInstance attrs.Definer, newInstance attrs.Definer) (compare.Comparison, error) {
	return nil, nil
}

func (a *AlertPanel) Bind(r *http.Request, _ map[string]int, form forms.Form, ctx context.Context, _ attrs.Definer, _ map[string]forms.BoundField, _ FormSetObject) BoundPanel {
	return &BoundAlertPanel[forms.Form]{
		Panel:   a,
		Form:    form,
		Context: ctx,
		Request: r,
	}
}

func (a *AlertPanel) hasLabel() bool {
	return a.Label != nil
}

func (a *AlertPanel) GetType() AlertType {
	if a.Type == "" {
		return ALERT_INFO
	}
	return a.Type
}

func (a *AlertPanel) GetLabel(ctx context.Context) string {
	s, ok := trans.GetText(ctx, a.Label)
	if ok {
		return s
	}

	assert.Fail(
		"AlertPanel.GetLabel: unexpected label type %T", a.Label,
	)
	return ""
}

func (a *AlertPanel) GetHTML(ctx context.Context) template.HTML {
	if html, ok := a.HTML.(template.HTML); ok {
		return html
	}
	s, ok := trans.GetText(ctx, a.HTML)
	if ok {
		return template.HTML(s)
	}

	logger.Warnf("AlertPanel.GetHTML: unexpected HTML type %T", a.HTML)
	assert.Fail(
		"AlertPanel.GetHTML: unexpected HTML type %T", a.HTML,
	)
	return ""
}

var (
	_ Panel = (*tabbedPanel)(nil)
)

type tabbedPanel struct {
	className string
	tabs      []TabPanel
}

func TabbedPanel(tabs ...TabPanel) Panel {
	return &tabbedPanel{
		tabs: tabs,
	}
}

func PanelTab(title any, panels ...Panel) TabPanel {
	if pnl, ok := title.(Panel); ok {
		panels = append([]Panel{pnl}, panels...)
		title = nil
	}
	return TabPanel{
		title:  trans.GetTextFunc(title),
		panels: panels,
	}
}

type TabPanel struct {
	title  any // string | func(context.Context) string
	panels []Panel
}

func (t *tabbedPanel) Fields() []string {
	var fields []string
	for _, tab := range t.tabs {
		for _, panel := range tab.panels {
			fields = append(fields, panel.Fields()...)
		}
	}
	return fields
}

func (t *tabbedPanel) ClassName() string {
	return t.className
}

func (t *tabbedPanel) Class(classes string) Panel {
	t.className = classes
	return t
}

func (t *tabbedPanel) Validate(r *http.Request, ctx context.Context, form forms.Form, data map[string]any) []error {
	var errs []error
	for _, tab := range t.tabs {
		for _, panel := range tab.panels {
			if v, ok := panel.(ValidatorPanel); ok {
				errs = append(errs, v.Validate(r, ctx, form, data)...)
			}
		}
	}
	return errs
}

func (t *tabbedPanel) Children() []Panel {
	var panels = make([]Panel, 0)
	for _, tab := range t.tabs {
		panels = append(panels, tab.panels...)
	}
	return panels
}

func (t *tabbedPanel) Forms(r *http.Request, ctx context.Context, instance attrs.Definer) (FormSetObject, []formsets.BaseFormSetForm, error) {
	var fMap FormSetMap = make(map[string]FormSetObject)
	var formsList []formsets.BaseFormSetForm
	for i, tab := range t.tabs {
		for j, panel := range tab.panels {
			if fp, ok := panel.(FormPanel); ok {
				f, formList, err := fp.Forms(r, ctx, instance)
				if err != nil {
					return nil, nil, err
				}
				fMap[fmt.Sprintf("tab-%d-panel-%d", i, j)] = f
				formsList = append(formsList, formList...)
			}
		}
	}
	return fMap, formsList, nil
}

func (t *tabbedPanel) Comparison(ctx context.Context, oldInstance attrs.Definer, newInstance attrs.Definer) (compare.Comparison, error) {
	var allPanels = make([]Panel, 0)
	for _, tab := range t.tabs {
		allPanels = append(allPanels, tab.panels...)
	}
	return PanelComparison(ctx, allPanels, oldInstance, newInstance)
}

func (t *tabbedPanel) Bind(r *http.Request, panelCount map[string]int, form forms.Form, ctx context.Context, instance attrs.Definer, boundFields map[string]forms.BoundField, formsets FormSetObject) BoundPanel {
	var boundTabs = make([]*boundTabPanel, 0, len(t.tabs))
	var fMap, ok = formsets.(FormSetMap)
	assert.True(
		ok && formsets != nil || formsets == nil,
		"formsets provided to tabbedPanel.Bind are required to be of type FormSetMap, got %T",
		formsets,
	)

	for i, tab := range t.tabs {
		var boundPanels = make([]BoundPanel, 0, len(tab.panels))
		for j, panel := range tab.panels {
			var boundPanel = panel.Bind(r, panelCount, form, ctx, instance, boundFields, fMap[fmt.Sprintf("tab-%d-panel-%d", i, j)])
			if boundPanel != nil {
				boundPanels = append(boundPanels, boundPanel)
			}
		}

		if len(boundPanels) == 0 {
			continue
		}

		boundTabs = append(boundTabs, &boundTabPanel{
			title:  trans.GetTextFunc(tab.title),
			panels: boundPanels,
		})
	}

	return &boundTabbedPanel{
		request: r,
		panels:  boundTabs,
		context: ctx,
	}
}

var _ FormPanel = (*ModelFormPanel[attrs.Definer, modelforms.ModelForm[attrs.Definer]])(nil)

type ModelFormPanel[TARGET attrs.Definer, FORM modelforms.ModelForm[TARGET]] struct {
	Form           func() FORM
	SaveInstance   func(ctx context.Context, form FORM, instance TARGET) error
	TargetType     TARGET
	MaxNum         int
	MinNum         int
	DisallowAdd    bool
	DisallowRemove bool
	Extra          int
	Classname      string
	SubClassname   string
	FieldName      string
	Panels         []Panel
}

func ModelPanel[TARGET attrs.Definer, FORM modelforms.ModelForm[TARGET]](fieldName string, targetType TARGET, options ...func(*ModelFormPanel[TARGET, FORM])) *ModelFormPanel[TARGET, FORM] {
	var panel = &ModelFormPanel[TARGET, FORM]{
		TargetType: targetType,
		FieldName:  fieldName,
	}
	for _, option := range options {
		option(panel)
	}
	return panel
}

func (m *ModelFormPanel[TARGET, FORM]) Fields() []string {
	return []string{m.FieldName}
}

func (m *ModelFormPanel[TARGET, FORM]) ClassName() string {
	return m.Classname
}

func (m *ModelFormPanel[TARGET, FORM]) Class(classes string) Panel {
	m.Classname = classes
	return m
}

func (f *ModelFormPanel[TARGET, FORM]) Comparison(ctx context.Context, oldInstance attrs.Definer, newInstance attrs.Definer) (compare.Comparison, error) {
	return nil, nil
}

func (p *ModelFormPanel[TARGET, FORM]) formPrefix(index any) string {
	return fmt.Sprintf("%s-%v", p.FieldName, index)
}

func (f *ModelFormPanel[TARGET, FORM]) getField(source attrs.Definer) (attrs.FieldDefinition, attrs.FieldDefinition) {
	var meta = attrs.GetModelMeta(source)
	var defs = meta.Definitions()
	var field, ok = defs.Field(f.FieldName)
	except.Assert(
		ok, http.StatusInternalServerError,
		"ModelFormPanel: field %q not found in model %T",
		f.FieldName, source,
	)
	return defs.Primary(), field
}

var _ modelforms.ModelForm[attrs.Definer] = (*modelFormPanelForm[attrs.Definer, modelforms.ModelForm[attrs.Definer]])(nil)

type modelFormPanelForm[TARGET attrs.Definer, FORM modelforms.ModelForm[TARGET]] struct {
	modelforms.ModelForm[TARGET]
	panel       *ModelFormPanel[TARGET, FORM]
	formset     *formsets.BaseFormSet[modelforms.ModelForm[TARGET]]
	seenTargets *map[any]struct{}
	source      attrs.Definer
	sourceField attrs.FieldDefinition
	relation    attrs.Relation
	isNew       bool
}

func (f *modelFormPanelForm[TARGET, FORM]) isThroughM2M() bool {
	return f.relation != nil &&
		f.relation.Type() == attrs.RelManyToMany &&
		f.relation.Through() != nil &&
		reflect.TypeOf(f.relation.Through().Model()) == reflect.TypeFor[TARGET]()
}

func targetPKKey(pk any) any {
	if pk == nil {
		return nil
	}
	if t := reflect.TypeOf(pk); t != nil && !t.Comparable() {
		return fmt.Sprint(pk)
	}
	return pk
}

func extractThroughTarget(ctx context.Context, model attrs.Definer, raw any) (attrs.Definer, any) {
	if versatile.IsZero(raw) {
		return nil, nil
	}
	var tgt attrs.Definer
	if d, ok := raw.(attrs.Definer); ok {
		tgt = d
	} else if !attrs.IsZero(raw) {
		tgt = attrs.NewObject[attrs.Definer](ctx, model)
		_ = attrs.Define(ctx, tgt).Primary().Scan(raw)
	}
	if tgt == nil {
		return nil, nil
	}
	var pk = attrs.PrimaryKey(ctx, tgt)
	if attrs.IsZero(pk) {
		return nil, nil
	}
	return tgt, pk
}

func throughActiveTargetPKs[TARGET attrs.Definer](ctx context.Context, formset *formsets.BaseFormSet[modelforms.ModelForm[TARGET]], rel attrs.Relation) map[any]struct{} {
	var pks = make(map[any]struct{})
	if formset == nil || rel == nil || rel.Through() == nil {
		return pks
	}
	var targetFieldName = rel.Through().TargetField()
	for _, af := range formset.FormList {
		var raw any
		if c := af.CleanedData(); c != nil {
			raw = c[targetFieldName]
		} else if inst := af.Instance(); !versatile.IsZero(inst) {
			if fld, ok := attrs.Define(ctx, inst).Field(targetFieldName); ok {
				raw = fld.GetValue()
			}
		}
		if _, pk := extractThroughTarget(ctx, rel.Model(), raw); !attrs.IsZero(pk) {
			pks[targetPKKey(pk)] = struct{}{}
		}
	}
	return pks
}

func (f *modelFormPanelForm[TARGET, FORM]) Clean(ctx context.Context, cleaned map[string]any) (map[string]any, []error) {
	var errs []error
	if cleaner, ok := f.ModelForm.(interface {
		Clean(context.Context, map[string]any) (map[string]any, []error)
	}); ok {
		cleaned, errs = cleaner.Clean(ctx, cleaned)
	}
	if f.isThroughM2M() && cleaned != nil {
		var targetFieldName = f.relation.Through().TargetField()
		if _, newPK := extractThroughTarget(ctx, f.relation.Model(), cleaned[targetFieldName]); !attrs.IsZero(newPK) && f.seenTargets != nil {
			var key = targetPKKey(newPK)
			if *f.seenTargets == nil {
				*f.seenTargets = make(map[any]struct{})
			}
			if _, exists := (*f.seenTargets)[key]; exists {
				f.ModelForm.AddError(
					targetFieldName,
					errors.ValueError.Wrapf(trans.T(ctx, "Duplicate %s is not allowed", targetFieldName)),
				)
			} else {
				(*f.seenTargets)[key] = struct{}{}
			}
		}
	}
	return cleaned, errs
}

func (f *modelFormPanelForm[TARGET, FORM]) IsValid(ctx context.Context) bool {
	if v, ok := f.ModelForm.(forms.IsValidDefiner); ok {
		return v.IsValid(ctx)
	}
	return true
}

func getM2MBackRef(ctx context.Context, source attrs.Definer, fieldName string) (queries.MultiThroughRelationValue, error) {
	var defs = attrs.Define(ctx, source)
	var srcField, ok = defs.Field(fieldName)
	if !ok {
		return nil, errors.FieldNotFound.Wrapf(
			"Field %q not found in instance of type %T", fieldName, source,
		)
	}
	var backRef, isBackRef = srcField.GetValue().(queries.MultiThroughRelationValue)
	if !isBackRef || versatile.IsZero(backRef) {
		return &queries.RelM2M[attrs.Definer, attrs.Definer]{
			Parent: &queries.ParentInfo{
				Object: source,
				Field:  srcField,
			},
		}, nil
	}
	_ = backRef.BindToModel(source, srcField)
	return backRef, nil
}

func getO2OThroughBackRef(ctx context.Context, source attrs.Definer, fieldName string) (queries.ThroughRelationValue, error) {
	var defs = attrs.Define(ctx, source)
	var srcField, ok = defs.Field(fieldName)
	if !ok {
		return nil, errors.FieldNotFound.Wrapf(
			"Field %q not found in instance of type %T", fieldName, source,
		)
	}
	var backRef, isBackRef = srcField.GetValue().(queries.ThroughRelationValue)
	if !isBackRef || versatile.IsZero(backRef) {
		return &queries.RelO2O[attrs.Definer, attrs.Definer]{
			Parent: &queries.ParentInfo{
				Object: source,
				Field:  srcField,
			},
		}, nil
	}
	_ = backRef.BindToModel(source, srcField)
	return backRef, nil
}

func initSourceState(source attrs.Definer) {
	if versatile.IsZero(source) {
		return
	}
	var stateMethod = reflect.ValueOf(source).MethodByName("State")
	if stateMethod.IsValid() && stateMethod.Type().NumIn() == 0 {
		stateMethod.Call(nil)
	}
}

func (f *modelFormPanelForm[TARGET, FORM]) Save() (map[string]any, error) {
	var (
		ctx     = f.Context()
		relType = f.relation.Type()
	)

	if f.isThroughM2M() {
		var (
			cleaned         = f.ModelForm.CleanedData()
			targetFieldName = f.relation.Through().TargetField()
			newTarget       attrs.Definer
			newPK           any
			oldTarget       attrs.Definer
			oldPK           any
		)
		if cleaned != nil {
			newTarget, newPK = extractThroughTarget(ctx, f.relation.Model(), cleaned[targetFieldName])
		}
		if initial := f.ModelForm.InitialData(); initial != nil {
			oldTarget, oldPK = extractThroughTarget(ctx, f.relation.Model(), initial[targetFieldName])
		}

		if f.panel != nil && f.panel.SaveInstance != nil {
			var typedForm, _ = any(f.ModelForm).(FORM)
			if err := f.panel.SaveInstance(ctx, typedForm, f.ModelForm.Instance()); err != nil {
				return cleaned, err
			}
		}

		if !attrs.IsZero(oldPK) && !attrs.IsZero(newPK) && reflect.DeepEqual(targetPKKey(oldPK), targetPKKey(newPK)) {
			return cleaned, nil
		}

		var oldStillActive bool
		var newWasInitial bool
		if f.formset != nil {
			if !attrs.IsZero(oldPK) {
				var activeNewPKs = throughActiveTargetPKs(ctx, f.formset, f.relation)
				_, oldStillActive = activeNewPKs[targetPKKey(oldPK)]
			}
			if !attrs.IsZero(newPK) {
				var newKey = targetPKKey(newPK)
				for _, af := range f.formset.FormList {
					if init := af.InitialData(); init != nil {
						if _, initPK := extractThroughTarget(ctx, f.relation.Model(), init[targetFieldName]); !attrs.IsZero(initPK) && reflect.DeepEqual(targetPKKey(initPK), newKey) {
							newWasInitial = true
							break
						}
					}
				}
				if !newWasInitial {
					for _, af := range f.formset.DeletedFormsList {
						var initRaw any
						if init := af.InitialData(); init != nil {
							initRaw = init[targetFieldName]
						}
						if versatile.IsZero(initRaw) {
							if inst := af.Instance(); !versatile.IsZero(inst) {
								if fld, ok := attrs.Define(ctx, inst).Field(targetFieldName); ok {
									initRaw = fld.GetValue()
								}
							}
						}
						if _, initPK := extractThroughTarget(ctx, f.relation.Model(), initRaw); !attrs.IsZero(initPK) && reflect.DeepEqual(targetPKKey(initPK), newKey) {
							newWasInitial = true
							break
						}
					}
				}
			}
		}

		var backRef, err = getM2MBackRef(ctx, f.source, f.panel.FieldName)
		if err != nil {
			return cleaned, err
		}
		var qs = queries.ManyToManyQuerySet[attrs.Definer](backRef).WithContext(ctx)
		if !attrs.IsZero(oldPK) && !oldStillActive {
			if _, err := qs.RemoveTargets(oldTarget); err != nil && !errors.Is(err, errors.NoChanges) {
				return cleaned, err
			}
		}
		if !attrs.IsZero(newPK) && !newWasInitial {
			if _, err := qs.AddTargets(newTarget); err != nil {
				return cleaned, err
			}
		}
		return cleaned, nil
	}

	var wasNew = f.isNew || attrs.IsZero(attrs.PrimaryKey(ctx, f.ModelForm.Instance()))

	if relType == attrs.RelOneToMany || (relType == attrs.RelOneToOne && f.relation.Through() == nil && f.relation.Field() != nil && !f.relation.Field().IsPrimary()) {
		if revField := f.relation.Field(); revField != nil {
			var srcVal any = f.source
			if cleaned := f.ModelForm.CleanedData(); cleaned != nil {
				if existing, ok := cleaned[revField.Name()]; ok && !attrs.IsZero(existing) {
					srcVal = existing
				} else {
					cleaned[revField.Name()] = f.source
				}
			}
			var targetDefs = attrs.Define(ctx, f.ModelForm.Instance())
			if instRevField, ok := targetDefs.Field(revField.Name()); ok {
				_ = instRevField.SetValue(srcVal, true)
			}
		}
	}

	var cleaned, err = f.ModelForm.Save()
	if err != nil {
		return cleaned, err
	}

	switch relType {
	case attrs.RelManyToMany:
		if wasNew {
			var backRef, err = getM2MBackRef(ctx, f.source, f.panel.FieldName)
			if err != nil {
				return cleaned, err
			}
			var qs = queries.ManyToManyQuerySet[TARGET](backRef)
			if _, err := qs.WithContext(ctx).AddTargets(f.ModelForm.Instance()); err != nil {
				return cleaned, err
			}
		}
	case attrs.RelManyToOne:
		initSourceState(f.source)
		var sourceDefs = attrs.Define(ctx, f.source)
		if srcField, ok := sourceDefs.Field(f.panel.FieldName); ok {
			_ = srcField.SetValue(f.ModelForm.Instance(), true)
		}
	case attrs.RelOneToOne:
		if f.relation.Through() != nil {
			var backRef, err = getO2OThroughBackRef(ctx, f.source, f.panel.FieldName)
			if err != nil {
				return cleaned, err
			}
			var qs = queries.OneToOneQuerySet[TARGET](backRef)
			if _, _, err := qs.WithContext(ctx).SetTarget(f.ModelForm.Instance()); err != nil {
				return cleaned, err
			}
		} else if f.relation.Field() == nil || f.relation.Field().IsPrimary() {
			initSourceState(f.source)
			var sourceDefs = attrs.Define(ctx, f.source)
			if srcField, ok := sourceDefs.Field(f.panel.FieldName); ok {
				_ = srcField.SetValue(f.ModelForm.Instance(), true)
			}
		}
	}

	return cleaned, nil
}

func (p *ModelFormPanel[TARGET, FORM]) GetForms(ctx context.Context, r *http.Request, source attrs.Definer, minNumForms int, targetFields []string, targetList []TARGET) []modelforms.ModelForm[TARGET] {
	var formList = make([]modelforms.ModelForm[TARGET], 0, minNumForms)
	var _, field = p.getField(source)
	var rel = field.Rel()
	var revField = rel.Field()
	for i := 0; i < max(minNumForms, len(targetList)); i++ {
		var target TARGET
		var isNew = i >= len(targetList)
		if !isNew {
			target = targetList[i]
		} else {
			target = attrs.NewObject[TARGET](ctx, p.TargetType)
		}

		if revField != nil && isNew && !revField.IsPrimary() {
			var fieldName = revField.Name()

			targetDefs := attrs.Define(ctx, target)
			instRevField, _ := targetDefs.Field(fieldName)

			if err := instRevField.SetValue(source, true); err != nil {
				logger.Warnf("failed to set source %T on target %T.%s: %v", source, target, fieldName, err)
			}
		}

		// fmt.Printf("SETTING REVERSE VAL\n\t%v\n\t%v\n\t%v\n\t%v\n", revField, isNew, source, target)

		var form modelforms.ModelForm[TARGET]
		if p.Form != nil {
			form = p.Form()
		} else {

			var modelDef = FindDefinition(p.TargetType)
			if modelDef == nil {
				form = modelforms.NewBaseModelForm(ctx, target)
			} else {
				var opts FormViewOptions
				if isNew {
					opts = modelDef.AddView
				} else {
					opts = modelDef.EditView
				}
				if len(targetFields) > 0 {
					opts.Fields = targetFields
				}

				form = GetAdminForm(
					target,
					opts,
					modelDef._app,
					modelDef,
					r,
				)
			}
		}

		if p.SaveInstance != nil {
			if baseMF, ok := any(form).(*modelforms.BaseModelForm[TARGET]); ok {
				var typedForm, _ = any(form).(FORM)
				baseMF.SaveInstance = func(ctx context.Context, inst TARGET) error {
					return p.SaveInstance(ctx, typedForm, inst)
				}
			}
		}

		if len(targetFields) > 0 {
			form.SetFields(targetFields...)
		}

		var initialData = make(map[string]any)
		var relType = field.Rel().Type()
		switch {
		case relType == attrs.RelOneToMany,
			relType == attrs.RelOneToOne && rel.Through() == nil && revField != nil && !revField.IsPrimary():
			if revField != nil {
				var fieldName = revField.Name()
				var pk = attrs.PrimaryKey(ctx, source)
				if !attrs.IsZero(pk) {
					initialData[fieldName] = pk
				}

				form.AddField(fieldName, &formfields.ForeignKeyFormField{
					BaseField: fields.NewField(
						fields.Widget(formfields.ModelSelectWidget(
							false, "", chooser.BaseChooserOptions{
								TargetObject: source,
								GetPrimaryKey: func(ctx context.Context, i interface{}) interface{} {
									return attrs.PrimaryKey(ctx, i.(attrs.Definer))
								},
								Queryset: func(ctx context.Context) ([]interface{}, error) {
									return []interface{}{source}, nil
								},
							},
							nil,
						)),
						fields.Hide(true),
					),
					Field:    revField,
					Relation: revField.Rel(),
				})

			} else {
				assert.Fail(
					"ModelFormPanel: reverse field not found for one-to-many relation on field %s",
					field.Name(),
				)
			}
		case relType == attrs.RelManyToOne, relType == attrs.RelManyToMany, relType == attrs.RelOneToOne:
		default:
			// not implemented
			assert.Fail(
				"ModelFormPanel: relation type %s not implemented",
				field.Rel().Type(),
			)
		}

		form.SetInstance(target)
		form.Load()

		var init = maps.Clone(form.InitialData())
		maps.Copy(init, initialData)
		form.SetInitial(init)

		formList = append(formList, &modelFormPanelForm[TARGET, FORM]{
			ModelForm:   form,
			panel:       p,
			source:      source,
			sourceField: field,
			relation:    rel,
			isNew:       isNew,
		})
	}
	return formList
}

var _ ClusterOrderableForm = (*adminClusterForm[formsets.BaseFormSetForm, attrs.Definer])(nil)

type adminClusterForm[FORM formsets.BaseFormSetForm, T1 attrs.Definer] struct {
	formsets.BaseFormSetForm
	FieldFromParent string
	FieldForChild   string
	FormOrdering    FORM_ORDERING
}

func (c *adminClusterForm[F, T1]) FormOrder() FORM_ORDERING {
	return c.FormOrdering
}

func (c *adminClusterForm[F, T1]) FormField() string {
	return c.FieldForChild
}

func (c *adminClusterForm[F, T1]) Media() media.Media {
	if m, ok := c.BaseFormSetForm.(media.MediaDefiner); ok {
		return m.Media()
	}
	return nil
}

func (c *adminClusterForm[F, T1]) ParentField() string {
	return c.FieldFromParent
}

func (c *adminClusterForm[F, T1]) Form() F {
	return c.BaseFormSetForm.(F)
}

func (c *adminClusterForm[F, T1]) Unwrap() []any {
	if unwrapper, ok := c.BaseFormSetForm.(forms.FormWrapper[any]); ok {
		return unwrapper.Unwrap()
	}
	if unwrapper, ok := c.BaseFormSetForm.(forms.FormWrapper[T1]); ok {
		var unwrapped = unwrapper.Unwrap()
		var list = make([]any, len(unwrapped))
		for i, item := range unwrapped {
			list[i] = item
		}
		return list
	}
	return []any{c.BaseFormSetForm}
}

func (m *ModelFormPanel[TARGET, FORM]) clampLimits(rel attrs.Relation) {
	if m.MaxNum == 0 {
		m.MaxNum = 100
	}

	switch rel.Type() {
	case attrs.RelManyToOne, attrs.RelOneToOne:
		if m.MinNum > 1 || m.MinNum < 0 {
			m.MinNum = 1
			logger.Warnf("ModelFormPanel.Bind: m.MinNum > 1 || m.MinNum < 0 for ManyToOne or OneToOne relation; setting MinNum to 1")
		}

		if m.MaxNum > 1 || m.MaxNum < 0 {
			m.MaxNum = 1
			logger.Warnf("ModelFormPanel.Bind: m.MaxNum > 1 || m.MaxNum < 0 for ManyToOne or OneToOne relation; setting MaxNum to 1")
		}

		if m.Extra > 1 || (m.MinNum == 1 && m.Extra > 0) {
			m.Extra = 0
			logger.Warnf("ModelFormPanel.Bind: Extra > 0 for ManyToOne or OneToOne relation; setting Extra to 0")
		}
	}
}

func matchesDeletedPK[TARGET attrs.Definer](ctx context.Context, candidate attrs.Definer, deleted []TARGET) bool {
	if versatile.IsZero(candidate) {
		return false
	}
	var candPK = attrs.PrimaryKey(ctx, candidate)
	if attrs.IsZero(candPK) {
		return false
	}
	for _, inst := range deleted {
		if reflect.DeepEqual(candPK, attrs.PrimaryKey(ctx, inst)) {
			return true
		}
	}
	return false
}

func (m *ModelFormPanel[TARGET, FORM]) Forms(r *http.Request, ctx context.Context, instance attrs.Definer) (FormSetObject, []formsets.BaseFormSetForm, error) {
	var f formsets.BaseFormSetForm = m.FormSet(r, ctx, instance)

	var prim, field = m.getField(instance)
	var rel = field.Rel()
	switch rel.Type() {
	case attrs.RelManyToOne:
		f = &adminClusterForm[formsets.BaseFormSetForm, attrs.Definer]{
			BaseFormSetForm: f,
			FormOrdering:    FORM_ORDERING_PRE,
		}
	case attrs.RelOneToMany:
		f = &adminClusterForm[formsets.BaseFormSetForm, attrs.Definer]{
			BaseFormSetForm: f,
			FieldFromParent: prim.Name(),
			FieldForChild:   rel.Field().Name(),
			FormOrdering:    FORM_ORDERING_POST,
		}
	case attrs.RelManyToMany:
		f = &adminClusterForm[formsets.BaseFormSetForm, attrs.Definer]{
			BaseFormSetForm: f,
			FieldFromParent: prim.Name(),
			FormOrdering:    FORM_ORDERING_POST,
		}
	case attrs.RelOneToOne:
		var (
			o2oOrder      = FORM_ORDERING_PRE
			fieldForChild string
		)
		if rel.Through() != nil {
			o2oOrder = FORM_ORDERING_POST
		} else if rel.Field() != nil && !rel.Field().IsPrimary() {
			o2oOrder = FORM_ORDERING_POST
			fieldForChild = rel.Field().Name()
		}
		f = &adminClusterForm[formsets.BaseFormSetForm, attrs.Definer]{
			BaseFormSetForm: f,
			FieldFromParent: prim.Name(),
			FieldForChild:   fieldForChild,
			FormOrdering:    o2oOrder,
		}
	}

	return f, []formsets.BaseFormSetForm{f}, nil
}

func (m *ModelFormPanel[TARGET, FORM]) FormSet(r *http.Request, ctx context.Context, instance attrs.Definer) formsets.ListFormSet[modelforms.ModelForm[TARGET]] {
	var _, fld = m.getField(instance)
	m.clampLimits(fld.Rel())

	var relFld = fld.Rel().Field()
	var relFnd bool
	var targetFields = make([]string, 0, len(m.Panels))
	for _, panel := range m.Panels {
		var fields = panel.Fields()
		for _, fieldName := range fields {
			if fieldName == formsets.DELETION_FIELD_NAME || fieldName == formsets.ORDERING_FIELD_NAME {
				continue
			}
			if !relFnd && relFld != nil && !relFld.IsPrimary() && fieldName == relFld.Name() {
				relFnd = true
			}
			targetFields = append(targetFields, fieldName)
		}
	}

	if relFld != nil && !relFld.IsPrimary() && !relFnd {
		targetFields = append(targetFields, relFld.Name())
	}

	var seenTargets = make(map[any]struct{})
	var f *formsets.BaseFormSet[modelforms.ModelForm[TARGET]]
	f = formsets.NewBaseFormSet(
		ctx, formsets.FormsetOptions[modelforms.ModelForm[TARGET]]{
			MinNum:     m.MinNum,
			MaxNum:     m.MaxNum,
			Extra:      m.Extra,
			CanDelete:  !m.DisallowRemove,
			CanAdd:     !m.DisallowAdd,
			CanOrder:   true,
			HideDelete: true,
			BeforeCheckValid: func(ctx context.Context, formObj any) error {
				clear(seenTargets)
				return nil
			},
			NewForm: func(c context.Context) modelforms.ModelForm[TARGET] {
				var forms = m.GetForms(ctx, r, instance, 1, targetFields, nil)
				if pf, ok := forms[0].(*modelFormPanelForm[TARGET, FORM]); ok {
					pf.formset = f
					pf.seenTargets = &seenTargets
				}
				return forms[0]
			},
			DefaultForms: func(ctx context.Context, max, min int) ([]modelforms.ModelForm[TARGET], error) {
				var _, targetList, err = getRelatedList[TARGET](ctx, instance, m.FieldName)
				if err != nil {
					return nil, err
				}
				if (fld.Rel().Type() == attrs.RelManyToOne || fld.Rel().Type() == attrs.RelOneToOne) && len(targetList) > 1 {
					targetList = targetList[:1]
				}

				var forms = m.GetForms(ctx, r, instance, min, targetFields, targetList)
				for _, form := range forms {
					if pf, ok := form.(*modelFormPanelForm[TARGET, FORM]); ok {
						pf.formset = f
						pf.seenTargets = &seenTargets
					}
				}
				return forms, nil
			},
			DeleteForms: func(ctx context.Context, forms []modelforms.ModelForm[TARGET]) error {
				var rel = fld.Rel()
				if rel.Type() == attrs.RelManyToMany && rel.Through() != nil && reflect.TypeOf(rel.Through().Model()) == reflect.TypeOf(m.TargetType) {
					var targetFieldName = rel.Through().TargetField()
					var activeNewPKs = throughActiveTargetPKs(ctx, f, rel)
					var anyTargets = make([]any, 0, len(forms))
					for _, form := range forms {
						var tgt any
						if init := form.InitialData(); init != nil {
							tgt = init[targetFieldName]
						}
						if versatile.IsZero(tgt) {
							if inst := form.Instance(); !versatile.IsZero(inst) {
								if fld, ok := attrs.Define(ctx, inst).Field(targetFieldName); ok {
									tgt = fld.GetValue()
								}
							}
						}
						if def, pk := extractThroughTarget(ctx, rel.Model(), tgt); !attrs.IsZero(pk) {
							if _, stillActive := activeNewPKs[targetPKKey(pk)]; !stillActive {
								anyTargets = append(anyTargets, def)
							}
						}
					}
					if len(anyTargets) == 0 {
						return nil
					}
					var backRef, err = getM2MBackRef(ctx, instance, m.FieldName)
					if err != nil {
						return err
					}
					_, err = queries.ManyToManyQuerySet[attrs.Definer](backRef).
						WithContext(ctx).
						RemoveTargets(anyTargets...)
					if err != nil && !errors.Is(err, errors.NoChanges) {
						return err
					}
					return nil
				}

				var instances = make([]TARGET, 0, len(forms))
				for _, form := range forms {
					var inst = form.Instance()
					if attrs.IsZero(attrs.PrimaryKey(ctx, inst)) {
						continue
					}
					instances = append(instances, inst)
				}
				if len(instances) == 0 {
					return nil
				}
				var relType = rel.Type()
				switch {
				case relType == attrs.RelManyToMany:
					var backRef, err = getM2MBackRef(ctx, instance, m.FieldName)
					if err != nil {
						return err
					}
					var anyTargets = make([]any, len(instances))
					for i, inst := range instances {
						anyTargets[i] = inst
					}
					_, err = queries.ManyToManyQuerySet[TARGET](backRef).
						WithContext(ctx).
						RemoveTargets(anyTargets...)
					if err != nil && !errors.Is(err, errors.NoChanges) {
						return err
					}
					return nil
				case relType == attrs.RelOneToOne && rel.Through() != nil:
					var backRef, err = getO2OThroughBackRef(ctx, instance, m.FieldName)
					if err != nil {
						return err
					}
					rows, err := queries.OneToOneQuerySet[TARGET](backRef).
						WithContext(ctx).
						All()
					if err != nil {
						return err
					}
					for _, row := range rows {
						if matchesDeletedPK(ctx, row.Object, instances) {
							if _, err := queries.OneToOneQuerySet[TARGET](backRef).WithContext(ctx).Clear(ctx); err != nil {
								return err
							}
							break
						}
					}
				case relType == attrs.RelManyToOne,
					relType == attrs.RelOneToOne && rel.Through() == nil && (relFld == nil || relFld.IsPrimary()):
					initSourceState(instance)
					var defs = attrs.Define(ctx, instance)
					if srcField, ok := defs.Field(m.FieldName); ok {
						var curVal, _ = srcField.GetValue().(attrs.Definer)
						if matchesDeletedPK(ctx, curVal, instances) {
							_ = srcField.SetValue(nil, true)
							if !attrs.IsZero(attrs.PrimaryKey(ctx, instance)) && srcField.AllowNull() {
								_, err := queries.GetQuerySet(instance).
									WithContext(ctx).
									Select(m.FieldName).
									ExplicitSave().
									Update(instance)
								if err != nil && !errors.Is(err, errors.NoChanges) {
									return err
								}
							}
						}
					}
				}
				_, err := queries.GetQuerySet(m.TargetType).
					WithContext(ctx).
					Delete(instances...)
				return err
			},
		},
	)
	f.SetPrefix(m.FieldName)
	return f
}

func getRelatedList[TARGET attrs.Definer](ctx context.Context, source attrs.Definer, fieldName string) (attrs.Field, []TARGET, error) {
	var defs = attrs.Define(ctx, source)
	field, ok := defs.Field(fieldName)
	if !ok {
		return nil, nil, errors.FieldNotFound.Wrapf(
			"Field %q not found in instance of type %T", fieldName, source,
		)
	}

	var rel = field.Rel()
	var relType = rel.Type()
	if attrs.IsZero(attrs.PrimaryKey(ctx, source)) {
		goto createDefaultList
	}

	switch {
	case relType == attrs.RelManyToOne,
		relType == attrs.RelOneToOne &&
			(rel.Field() == nil || rel.Field().IsPrimary()) &&
			rel.Through() == nil:

		var v = field.GetValue()
		if !versatile.IsZero(v) {
			if target, ok := v.(TARGET); ok && !versatile.IsZero(target) {
				var targetPK = attrs.PrimaryKey(ctx, target)
				if !attrs.IsZero(targetPK) {
					var targetMeta = attrs.GetModelMeta(target)
					var primField = targetMeta.Definitions().Primary()
					if row, err := queries.GetQuerySet[TARGET](target).
						WithContext(ctx).
						Filter(primField.Name(), targetPK).
						Get(); err == nil && row != nil && !versatile.IsZero(row.Object) {
						target = row.Object
						_ = field.SetValue(target, true)
					}
				}
				var list = make([]TARGET, 1)
				list[0] = target
				return field, list, nil
			}
		}

	case relType == attrs.RelOneToOne && rel.Through() != nil:
		var backRef, err = getO2OThroughBackRef(ctx, source, fieldName)
		if err != nil {
			return nil, nil, err
		}

		rows, err := queries.OneToOneQuerySet[TARGET](backRef).
			WithContext(ctx).
			OrderBy().
			All()
		if err != nil {
			return nil, nil, errors.Wrapf(
				err, "Error fetching related objects for field %q", fieldName,
			)
		}

		if len(rows) == 0 {
			goto createDefaultList
		}

		var list = make([]TARGET, len(rows))
		for i, row := range rows {
			list[i] = row.Object
		}

		return field, list, nil

	case relType == attrs.RelOneToMany,
		relType == attrs.RelOneToOne && rel.Through() == nil && rel.Field() != nil && !rel.Field().IsPrimary():
		var qs = queries.OneToManyQuerySet[TARGET](&queries.RelRevFK[attrs.Definer]{
			Parent: &queries.ParentInfo{
				Object: source,
				Field:  field,
			},
		})

		rows, err := qs.WithContext(ctx).OrderBy().All()
		if err != nil {
			return nil, nil, errors.Wrapf(
				err, "Error fetching related objects for field %q", fieldName,
			)
		}

		var list = make([]TARGET, len(rows))
		for i, row := range rows {
			list[i] = row.Object
		}

		return field, list, nil

	case relType == attrs.RelManyToMany:
		if rel.Through() != nil && reflect.TypeOf(rel.Through().Model()) == reflect.TypeFor[TARGET]() {
			var qs = queries.ManyToManyQuerySet[attrs.Definer](&queries.RelM2M[attrs.Definer, attrs.Definer]{
				Parent: &queries.ParentInfo{
					Object: source,
					Field:  field,
				},
			})

			rows, err := qs.WithContext(ctx).OrderBy().All()
			if err != nil {
				return nil, nil, errors.Wrapf(
					err, "Error fetching related objects for field %q", fieldName,
				)
			}

			if len(rows) == 0 {
				goto createDefaultList
			}

			var (
				list            = make([]TARGET, len(rows))
				targetFieldName = rel.Through().TargetField()
				sourceFieldName = rel.Through().SourceField()
			)
			for i, row := range rows {
				var th = row.Through.(TARGET)
				var thDefs = attrs.Define(ctx, th)
				if f, ok := thDefs.Field(targetFieldName); ok {
					_ = f.SetValue(row.Object, true)
				}
				if f, ok := thDefs.Field(sourceFieldName); ok {
					_ = f.SetValue(source, true)
				}
				list[i] = th
			}

			return field, list, nil
		}

		var qs = queries.ManyToManyQuerySet[TARGET](&queries.RelM2M[attrs.Definer, attrs.Definer]{
			Parent: &queries.ParentInfo{
				Object: source,
				Field:  field,
			},
		})

		rows, err := qs.WithContext(ctx).OrderBy().All()
		if err != nil {
			return nil, nil, errors.Wrapf(
				err, "Error fetching related objects for field %q", fieldName,
			)
		}

		if len(rows) == 0 {
			goto createDefaultList
		}

		var list = make([]TARGET, len(rows))
		for i, row := range rows {
			list[i] = row.Object
		}

		return field, list, nil
	}

createDefaultList:
	var _null TARGET
	var value = field.GetValue()
	var targetList = make([]TARGET, 0)
	switch v := value.(type) {
	case TARGET:
		if !versatile.IsZero(v) {
			targetList = []TARGET{v}
		}
	case []TARGET:
		targetList = v
	case []attrs.Definer:
		for _, item := range v {
			t, ok := item.(TARGET)
			if !ok {
				return nil, nil, errors.TypeMismatch.Wrapf(
					"Item of type %T in field %q is not of expected type %T",
					item, fieldName, _null,
				)
			}
			targetList = append(targetList, t)
		}
	case queries.RelationValue:
		if !versatile.IsZero(v) {
			if obj := v.GetValue(); !versatile.IsZero(obj) {
				targetList = []TARGET{obj.(TARGET)}
			}
		}
	case queries.ThroughRelationValue:
		if !versatile.IsZero(v) {
			if t, _ := v.GetValue(); !versatile.IsZero(t) {
				targetList = []TARGET{t.(TARGET)}
			}
		}
	case queries.MultiRelationValue:
		if !versatile.IsZero(v) {
			for _, item := range v.GetValues() {
				t, ok := item.(TARGET)
				if !ok {
					return nil, nil, errors.TypeMismatch.Wrapf(
						"Item of type %T in field %q is not of expected type %T",
						item, fieldName, _null,
					)
				}
				targetList = append(targetList, t)
			}
		}
	case queries.MultiThroughRelationValue:
		if !versatile.IsZero(v) {
			for _, item := range v.GetValues() {
				if t, ok := item.Model().(TARGET); ok {
					targetList = append(targetList, t)
				} else if th, ok := item.Through().(TARGET); ok {
					targetList = append(targetList, th)
				}
			}
		}
	}
	return field, targetList, nil
}

func (m *ModelFormPanel[TARGET, FORM]) validate(rel attrs.Relation, base int, list []TARGET) (total int, canAdd bool, targets []TARGET) {
	m.clampLimits(rel)

	switch rel.Type() {
	case attrs.RelManyToOne, attrs.RelOneToOne:
		if len(list) > 1 {
			logger.Warnf("ModelFormPanel.Bind: more than one related object found for ManyToOne or OneToOne relation; only the first will be used")
			list = list[:1]
		}
	}

	var minNumForms = m.MinNum
	var maxNumForms = m.MaxNum
	var totalForms = min(base+m.Extra, maxNumForms)
	if minNumForms > 0 && totalForms < minNumForms {
		totalForms = minNumForms
	}

	var canAddMore = maxNumForms == 0 || totalForms < maxNumForms
	return totalForms, canAddMore, list
}

func (m *ModelFormPanel[TARGET, FORM]) Bind(r *http.Request, panelCount map[string]int, form forms.Form, ctx context.Context, instance attrs.Definer, boundFields map[string]forms.BoundField, formSets FormSetObject) BoundPanel {

	if m.MaxNum == 0 {
		m.MaxNum = 100
	}

	var field, targetList, err = getRelatedList[TARGET](ctx, instance, m.FieldName)
	if err != nil {
		except.Fail(
			http.StatusInternalServerError,
			"ModelFormPanel.Bind: %T / %v", instance, err,
		)
	}

	_, _, targetList = m.validate(
		field.Rel(),
		len(targetList),
		targetList,
	)

	var panels = make([]Panel, 0, len(m.Panels)+1)
	var seen = make(map[string]struct{})
	for _, panel := range m.Panels {
		var flds = panel.Fields()
		for _, fname := range flds {
			seen[fname] = struct{}{}
		}
		panels = append(panels, panel)
	}

	var _, fld = m.getField(instance)
	var relFld = fld.Rel().Field()
	if relFld != nil && !relFld.IsPrimary() && !attrs.IsZero(attrs.PrimaryKey(ctx, instance)) {
		if _, ok := seen[relFld.Name()]; !ok {
			panels = append(panels, FieldPanel(relFld.Name()))
			seen[relFld.Name()] = struct{}{}
		}
	}

	if _, ok := seen[formsets.DELETION_FIELD_NAME]; !ok && !m.DisallowRemove {
		panels = append(panels, FieldPanel(formsets.DELETION_FIELD_NAME))
		seen[formsets.DELETION_FIELD_NAME] = struct{}{}
	}

	if _, ok := seen[formsets.ORDERING_FIELD_NAME]; !ok && !m.DisallowAdd {
		panels = append(panels, FieldPanel(formsets.ORDERING_FIELD_NAME))
		seen[formsets.ORDERING_FIELD_NAME] = struct{}{}
	}

	if cluster, ok := formSets.(ClusterOrderableFormT[formsets.BaseFormSetForm]); ok {
		formSets = cluster.Form()
	}

	var formset formsets.ListFormSet[modelforms.ModelForm[TARGET]]
	if typ, ok := formSets.(formsets.ListFormSet[modelforms.ModelForm[TARGET]]); ok {
		formset = typ
	} else {
		formset = m.FormSet(r, ctx, instance)
	}

	return &BoundModelFormPanel[TARGET, FORM]{
		Panel:       m,
		Panels:      panels,
		FormSet:     formset,
		SourceModel: instance,
		SourceField: field,
		Context:     ctx,
		Request:     r,
	}
}

type JSONDetailPanel struct {
	FieldName string
	Classname string
	Ordering  func(r *http.Request, fields map[string]forms.BoundField) []string
	Labels    func(r *http.Request, fields map[string]forms.BoundField) map[string]any
	Widgets   func(r *http.Request, fields map[string]forms.BoundField) map[string]widgets.Widget
}

func (j JSONDetailPanel) Fields() []string {
	return []string{j.FieldName}
}

func (j JSONDetailPanel) ClassName() string {
	return j.Classname
}

func (j JSONDetailPanel) Class(classes string) Panel {
	j.Classname = classes
	return j
}

// JSONDetailPanel does not support comparisons - it is read-only
func (f JSONDetailPanel) Comparison(ctx context.Context, oldInstance attrs.Definer, newInstance attrs.Definer) (compare.Comparison, error) {
	return nil, nil
}

func (j JSONDetailPanel) Bind(r *http.Request, _ map[string]int, form forms.Form, _ context.Context, _ attrs.Definer, boundFieldsMap map[string]forms.BoundField, _ FormSetObject) BoundPanel {
	var dataField, ok = boundFieldsMap[j.FieldName]
	if !ok {
		assert.Fail(
			"Field %q not found in bound fields",
			j.FieldName,
		)
		return nil
	}

	var value = dataField.Value()
	var jsonData string
	switch v := value.(type) {
	case string:
		jsonData = v
	case []byte:
		jsonData = string(v)
	default:
		assert.Fail(
			"Field %q has unsupported type %T",
			j.FieldName,
			v,
		)
	}

	var data = make(map[string]interface{})
	var err = json.Unmarshal([]byte(jsonData), &data)
	if err != nil {
		return &BoundJSONDetailPanel{
			Error: err,
		}
	}

	var widgetsMap map[string]widgets.Widget
	if j.Widgets != nil {
		widgetsMap = j.Widgets(r, boundFieldsMap)
	}

	var labelsMap map[string]any
	if j.Labels != nil {
		labelsMap = j.Labels(r, boundFieldsMap)
	}

	var fieldOrdering []string
	if j.Ordering != nil {
		fieldOrdering = j.Ordering(r, boundFieldsMap)
	}

	var boundFields = make([]forms.BoundField, 0, len(data))
	var keys = slices.Collect(maps.Keys(data))
	sort.Strings(keys)

	var ordering = make(map[string]int, len(keys))
	for i, key := range fieldOrdering {
		ordering[key] = i
	}

	slices.SortStableFunc(keys, func(i, j string) int {
		var orderI, okI = ordering[i]
		var orderJ, okJ = ordering[j]
		if okI && okJ {
			return orderI - orderJ
		} else if okI {
			return -1
		} else if okJ {
			return 1
		}
		return strings.Compare(i, j)
	})

	for _, key := range keys {
		var val = data[key]

		var label, ok = labelsMap[key]
		if !ok {
			label = key
		}

		var field = fields.NewField(
			fields.Name(key),
			fields.Label(label),
			fields.ReadOnly(true),
		)
		widget, ok := widgetsMap[key]
		if !ok {
			widget = widgets.NewTextInput(nil)
		}

		widget.SetAttrs(map[string]string{
			"readonly":   "readonly",
			"data-field": key,
		})

		boundFields = append(boundFields, forms.NewBoundFormField(
			form.Context(), nil, widget, field, fmt.Sprintf("%s__%s", dataField.Name(), key), val, []error{},
			true,
		))
	}

	return &BoundJSONDetailPanel{
		Panel:       j,
		Request:     r,
		BoundField:  dataField,
		BoundFields: boundFields,
		Error:       err,
	}
}
