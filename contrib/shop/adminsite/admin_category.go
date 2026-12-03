package adminsite

import (
	"github.com/Nigel2392/go-django/contrib/shop/models/categories"
	"github.com/Nigel2392/go-django/contrib/treenode"
	"github.com/Nigel2392/go-django/src/core/trans"
)

var CategoryAdmin = treenode.TreeNodeModelOptions[*categories.Category]{
	NameOverride: "categories",
	Model:        &categories.Category{},
	Label:        trans.S("Slug Node"),
	PluralLabel:  trans.S("Slug Nodes"),
}

//	var CategoryAdmin = admin.ModelOptions{
//		MenuOrder:           100,
//		Model:               &categories.Category{},
//		MenuLabel:           trans.S("Category"),
//		RegisterToAdminMenu: true,
//		ListView: admin.ListViewOptions{
//			Fields: []string{"Name", "Actions", "Children"},
//			GetQuerySet: func(r *http.Request, adminSite *admin.AdminApplication, app *admin.AppDefinition, model *admin.ModelDefinition) *queries.QuerySet[attrs.Definer] {
//				var parent = r.URL.Query().Get("parent")
//				var depth int64 = 0
//				var exprs = make([]expr.Expression, 0, 2)
//				var parentObj *categories.Category
//				if parent != "" {
//					var n, err = categories.CategoryQueryset().
//						WithContext(r.Context()).
//						Filter("ID", parent).
//						Get()
//					if err != nil {
//						except.Fail(
//							http.StatusInternalServerError,
//							"error during category query: %v", err,
//						)
//						return nil
//					}
//
//					if r.URL.Query().Get("back") == "1" {
//						if !n.Object.IsRoot() {
//							n.Object, err = n.Object.Parent(r.Context())
//							if err != nil {
//								except.Fail(
//									http.StatusInternalServerError,
//									"error during category parent query: %v", err,
//								)
//								return nil
//							}
//						} else {
//							parentObj = nil
//							goto addDepthExpr
//						}
//					}
//
//					exprs = append(
//						exprs,
//						expr.Q("ID", n.Object.ID),
//					)
//
//					depth = n.Object.Depth + 1
//					parentObj = n.Object
//				}
//
//			addDepthExpr:
//				var search = r.URL.Query().Get("search")
//				if parentObj != nil {
//					if search == "" {
//						exprs = append(
//							exprs,
//							expr.And(
//								expr.Q("Path__startswith", parentObj.Path),
//								expr.Q("Depth", parentObj.Depth+1),
//							),
//						)
//					} else {
//						exprs = append(
//							exprs,
//							expr.And(
//								expr.Q("Path__startswith", parentObj.Path),
//								expr.Q("Depth__gte", parentObj.Depth),
//							),
//						)
//					}
//				} else {
//					if search == "" {
//						exprs = append(
//							exprs,
//							expr.Q("Depth", depth),
//						)
//					} else {
//						exprs = append(
//							exprs,
//							expr.Q("Depth__gte", search),
//						)
//					}
//				}
//
//				var e expr.Expression
//				if len(exprs) > 1 {
//					e = expr.Or(exprs...)
//				} else {
//					e = exprs[0]
//				}
//
//				var qs = queries.GetQuerySet[attrs.Definer](&categories.Category{}).
//					WithContext(r.Context()).
//					Select("*").
//					Filter(e).
//					OrderBy("Depth").
//					Annotate("IsParent", expr.Q("Depth", depth).Not(true))
//
//				if parentObj != nil {
//					qs = qs.Filter(expr.Q("ID", parentObj.ID).Not(true))
//				}
//
//				return qs
//			},
//			Columns: map[string]list.ListColumn[attrs.Definer]{
//				"Actions": &columns.ListActionsColumn[attrs.Definer]{
//					Actions: []*columns.ListAction[attrs.Definer]{{
//						Show: func(r *http.Request, defs attrs.Definitions, row attrs.Definer) bool {
//							// return row.(*PageNode).Numchild > 0
//							return permissions.HasObjectPermission(r, row, "categories:add")
//						},
//						Text: func(r *http.Request, defs attrs.Definitions, row attrs.Definer) string {
//							return trans.T(r.Context(), "Add Child")
//						},
//						URL: func(r *http.Request, defs attrs.Definitions, row attrs.Definer) string {
//							var primaryField = defs.Primary()
//							if primaryField == nil {
//								return ""
//							}
//
//							var u = django.Reverse(
//								"admin:apps:model:add",
//								"shop", "category",
//							)
//
//							return fmt.Sprintf("%s?parent=%v", u, primaryField.GetValue())
//						},
//					}},
//				},
//				"Children": list.ProcessableFieldColumn(
//					trans.S("Children"),
//					"Numchild",
//					func(r *http.Request, _ attrs.Definitions, row attrs.Definer, children int64) any {
//						var node = row.(*categories.Category)
//						if node.Numchild > 0 {
//							var url = django.Reverse(
//								"admin:apps:model",
//								"shop", "category",
//							)
//
//							return template.HTML(fmt.Sprintf(
//								`<a href="%s" class="button secondary hollow">%s</a>`,
//								fmt.Sprintf("%s?parent=%v", url, node.ID), trans.P(
//									r.Context(), "%d child", "%d children",
//									int(node.Numchild), node.Numchild,
//								),
//							))
//						}
//						return template.HTML("")
//					},
//				),
//			},
//			Search: &searches.SearchOptions{
//				Fields: []searches.SearchField{
//					{Name: "Name", Lookup: expr.LOOKUP_ICONTANS},
//				},
//			},
//		},
//		AddView: admin.FormViewOptions{
//			Defaults: func(req *http.Request, instance attrs.Definer, opts admin.FormViewOptions, initial map[string]any) {
//				parentId, err := strconv.Atoi(req.URL.Query().Get("parent"))
//				if err != nil {
//					return
//				}
//
//				parent, err := categories.CategoryQueryset().
//					Filter("ID", parentId).
//					Get()
//				if err != nil {
//					return
//				}
//
//				initial["Depth"] = parent.Object.Depth + 1
//				initial["Path"] = fmt.Sprintf("%s%s",
//					parent.Object.Path,
//					treenode.TreePathConfig(parent.Object).
//						BuildPathPart(parent.Object.Numchild),
//				)
//			},
//			SaveInstance: func(ctx context.Context, d attrs.Definer) error {
//				var _, err = models.SaveModel(ctx, d)
//				if err != nil {
//					return err
//				}
//
//				cat := d.(*categories.Category)
//				_, err = cat.Ancestors(false).WithContext(ctx).Filter("Depth", cat.Depth-1).Base().BulkUpdate(
//					expr.As("Numchild", expr.Logical("Numchild").ADD(expr.V(1))),
//				)
//				if err != nil {
//					return err
//				}
//
//				return nil
//			},
//			Panels: []admin.Panel{
//				admin.FieldPanel("Name"),
//				admin.FieldPanel("Slug"),
//				admin.HiddenFieldPanel("Path"),
//				admin.HiddenFieldPanel("Depth"),
//			},
//		},
//		EditView: admin.FormViewOptions{
//			Panels: []admin.Panel{
//				admin.FieldPanel("Name"),
//				admin.FieldPanel("Slug"),
//			},
//		},
//	}
