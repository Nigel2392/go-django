# Embedders

Go-Django uses **embedders** (`github.com/Nigel2392/versatile/embedders`) to attach reusable behavior to models, views, log entries, and admin definitions through struct composition rather than requiring the enclosing struct to implement an interface.

When a struct type is registered with a registry, the registry scans its fields once, builds a cached hook plan for matching methods on embedded/member structs, and invokes those methods on instances at runtime.

---

## Quick Reference

| Registry / Factory | Package | Hook Method Name | `OnlyDirectEmbedders` | Auto-Registered |
| --- | --- | --- | :---: | --- |
| `embedder.Register` | `src/core/attrs/embedder` | `RegisterEmbedded` | `false` | Yes (`attrs.RegisterModel`) |
| `embedder.Init` | `src/core/attrs/embedder` | `SetupEmbedded` | `false` | Yes (`attrs.RegisterModel`) |
| `embedder.PreSave` | `src/core/attrs/embedder` | `PreSaveEmbedded` | `false` | Yes (`attrs.RegisterModel`) |
| `embedder.PostSave` | `src/core/attrs/embedder` | `PostSaveEmbedded` | `false` | Yes (`attrs.RegisterModel`) |
| `attrs.FieldEmbedders` | `src/core/attrs` | `<TypeName>Fields` | `true` | Yes (`attrs.RegisterModel`) |
| `httputils.RequestParameterEmbeddersRegistry` | `src/utils/httputils` | `DjangoRequestParameters_For_<TypeName>` | `true` | Yes (`attrs.InitModelRegister`) |
| `mixins.EmbedderRegistry` | `src/utils/mixins` | `Bind<TypeName>AsMixin` | `true` | No (manual `Register`) |
| `queries.QuerySetEmbedders` | `queries/src` | `Setup<TypeName>QuerySet` | `true` | Yes (`attrs.OnBeforeModelRegister`) |
| `migrator.MigratorIndexEmbedders` | `queries/src/migrator` | `<TypeName>MigratorIndex` | `true` | Yes (migrator app setup) |
| `modelViewEmbedders` *(internal)* | `contrib/admin` | `RegisterAdminViews` | `true` | Yes (`Application.Register` / `AppDefinition.Register`) |
| `admin.View_List_MixinEmbedders[T]` | `contrib/admin` | `Admin<TypeName>Mixins` | `true` | Per view (`SetupForModel` / factory call) |
| `admin.View_List_BulkActionsEmbedders[T]` | `contrib/admin` | `Admin<TypeName>BulkActions` | `true` | Per view (`SetupForModel` / factory call) |
| `admin.View_List_FiltersURLEmbedders[T]` | `contrib/admin` | `Admin<TypeName>Filter` | `true` | Per view (`SetupForModel` / factory call) |
| `admin.View_List_HeaderActionsEmbedders[T]` | `contrib/admin` | `Admin<TypeName>HeaderActions` | `true` | Per view (`SetupForModel` / factory call) |
| `admin.InitialDataEmbedders` | `contrib/admin` | `AdminAdd<TypeName>InitialData` | `true` | Yes (`attrs.InitModelRegister`) |
| `auditlogs.TitleEmbedders` | `contrib/reports/audit_logs` | `<TypeName>LogEntryTitle` | `true` | No (manual `Register`) |
| `auditlogs.ActionEmbedders` | `contrib/reports/audit_logs` | `<TypeName>LogEntryActions` | `true` | No (manual `Register`) |
| `treenode.BeforeAddChildEmbedders` | `contrib/treenode` | `<TypeName>BeforeAddChild` | `true` | On call (`AddChild` / `AddChildren`) |
| `treenode.BeforeMoveNodeEmbedders` | `contrib/treenode` | `<TypeName>BeforeMoveNode` | `true` | On call (`MoveNode`) |
| `treenode.MenuFilterEmbedders[T]` | `contrib/treenode` | `<TypeName>MenuFilters` | `true` | Per call (`MenuFilterEmbedders(obj)`) |

---

## Core Mechanics

### Type-Scoped Method Naming (`<TypeName>`)

Most registries compute expected method names from each embedded field's underlying (dereferenced) struct type name via `embedders.NamesFunc` (or the shared `bedmaking.Make` helper in `src/utils/bedmaking`):

- **Exported types only:** Unexported struct types (starting with a lowercase letter) are ignored by `bedmaking.Make`, `attrs.FieldEmbedders`, `migrator.MigratorIndexEmbedders`, `contrib/admin`, and `contrib/treenode`.
- **Generic parameters stripped:** For generic mixins, everything from `[` onward is removed before formatting. For example, `TranslatableMixin[*Article]` has `<TypeName> = TranslatableMixin`, so `"Setup%sQuerySet"` resolves to `SetupTranslatableMixinQuerySet`.
- **No promotion collisions:** Because the method name includes the mixin's own type name, a model can safely embed multiple mixins without Go method promotion conflicts.

### Traversal Policy (`OnlyDirectEmbedders`, Tags, and Boundaries)

- **`OnlyDirectEmbedders(true)`:** Discovery traverses embedded and named value struct fields, and skips pointer fields unless the struct field is explicitly tagged `` `embedder:"initptr"` ``. This prevents hooks from walking into unrelated foreign-key pointer fields (for example, `Product.Category *Category`).
- **`OnlyDirectEmbedders(false)`:** Used by the four lifecycle registries in `src/core/attrs/embedder`. Discovery follows pointer-to-struct fields as well, and `Bind`/`Call` allocates `nil` pointer links along hook paths.
- **Opting out (`embedder:"-"`):** Any struct field tagged `` `embedder:"-"` `` is skipped during discovery.
- **Boundaries (`embedders.Boundary`):** Types implementing `EmbedderBoundary()` still run their own matching hook while preventing traversal into their subfields.
- **Default ACL (`embedders.OK`):** Types disallowed by the default allowlist (such as `sync` primitives) are skipped.
- **Execution order & errors:** `Call` runs hooks in struct field declaration order (outer hooks before nested hooks), stops at the first non-nil `error`, and wraps it with the field path.

### Optional vs. Required Parameters and Return Values

Each registry declares its parameters in order using `embedders.Arg(optional, typ)`, `embedders.ContextArg(optional)`, and `embedders.EmbedValue(optional, source)`:

- **Required (`optional: false`):** The hook method must accept this parameter at that position.
- **Optional (`optional: true`):** The hook method may omit this parameter (remaining parameters stay in the same relative order).
- **Caller arguments vs. injected values:** Callers pass every `Arg` and `ContextArg` when calling `Call(...)`. Parameters configured with `EmbedValue` (such as `embedders.Ascend[T](1)` for the direct enclosing struct, or `embedders.ROOT_STRUCT_FIELD` for the field's root-relative `reflect.StructField`) are injected automatically from the traversed struct.
- **Error return:** Hooks may return `error` (status) or nothing, even when the registry's function signature omits `error`.
- **`ContextArg` and `RootContext`:** When a registry configures `ContextArg`, the context passed to hooks carries `*embedders.RootValueContext` containing the outermost object passed to `Call`/`Bind`. Read it with `embedders.RootContext(ctx)` (or `embedder.RootContext(ctx)`). Do not retain this context beyond the hook call.

### Helpers for Custom Registries

#### `bedmaking.Make` (`src/utils/bedmaking/bedmaking.go`)

`bedmaking.Make` wraps `embedders.Registry` with a `NamesFunc` that filters to exported struct names, strips generic type parameters, and formats `cfg.NameFormat` with `fmt.Sprintf(cfg.NameFormat, typeName)`:

```go
var MyEmbedders = bedmaking.Make[func(context.Context, attrs.Definer)](bedmaking.Config{
	NameFormat: "On%sEvent",
	Options: []embedders.Option{
		embedders.OnlyDirectEmbedders(true),
		embedders.ContextArg(true),
		embedders.Arg(false, reflect.TypeFor[attrs.Definer]()),
	},
})
```

#### `embedder.NewRegistry` (`src/core/attrs/embedder/setup.go`)

`embedder.NewRegistry(methodName string) embedder.Registry` builds a lifecycle registry with the same signature and traversal behavior as `Register`, `Init`, `PreSave`, and `PostSave` (see below).

---

## Core Attributes Lifecycle (`src/core/attrs/embedder`)

Import path: `github.com/Nigel2392/go-django/src/core/attrs/embedder`  
Source: `src/core/attrs/embedder/setup.go`

All four registries are constructed via `embedder.NewRegistry(methodName)` with:

- **Registry signature:** `func(context.Context) error` (invoked via `Bind(ctx, obj)`)
- **OnlyDirectEmbedders:** `false` (allocates `nil` pointers along hook paths)
- **Parameters (in order):**
  1. `ctx context.Context` — *optional* (`ContextArg(true)`, carries `RootValueContext`)
  2. `parent any` — *required* (`EmbedValue(false, Ascend[any](1))`; may be typed to a concrete parent type, interface such as `attrs.Definer`, or `reflect.Value`)
  3. `field reflect.StructField` — *optional* (`EmbedValue(true, ROOT_STRUCT_FIELD)`, index path from root)

### `embedder.Register` — `RegisterEmbedded`

- **When registered:** `attrs.RegisterModel` (`src/core/attrs/meta.go`).
- **When invoked:** Once during `attrs.RegisterModel` (with `attrs.CtxFlagRegistering` set on `ctx`), immediately before `embedder.Init.Bind` and `InitModelRegister`. Panics on error.
- **Purpose:** One-time type-level metadata registration (for example, `treenode.TreeNode[E].RegisterEmbedded` registers promoted field indexes for named `TreeNode` struct fields on `attrutils`).

### `embedder.Init` — `SetupEmbedded`

- **When registered:** `attrs.RegisterModel` (`src/core/attrs/meta.go`).
- **When invoked:**
  - `attrs.RegisterModel` (panics on error)
  - `attrs.NewObject` (`src/core/attrs/new_object.go`, panics on error)
  - `attrs.Setup` (`src/core/attrs/new_object.go`, logs warning on error)
  - `queries.setup` (`queries/src/queries.go`, returns error)
  - `treenode.TreeQuerySet.AddChildren` (`contrib/treenode/queryset.go`, returns error)
- **Purpose:** Bind an embedded mixin to its enclosing parent instance (for example, storing back-references in `treenode.TreeNode` or resolving the parent model in `specific.Specific`).

### `embedder.PreSave` — `PreSaveEmbedded`

- **When registered:** `attrs.RegisterModel` (`src/core/attrs/meta.go`).
- **When invoked:** Listener on `queries.SignalPreModelSave` (`queries/src/queries_signals.go`), before inserting or updating a model instance.
- **Purpose:** Populate derived fields or validate embedded state prior to persistence (for example, `specific.Specific[E].PreSaveEmbedded` sets `SpecificContentType` and marshals `SpecificID`).

### `embedder.PostSave` — `PostSaveEmbedded`

- **When registered:** `attrs.RegisterModel` (`src/core/attrs/meta.go`).
- **When invoked:** Listener on `queries.SignalPostModelSave` (`queries/src/queries_signals.go`), after inserting or updating a model instance.
- **Purpose:** Run post-persistence synchronization on embedded structs.

### Example

```go
func (m *MyMixin) RegisterEmbedded(ctx context.Context, owner attrs.Definer, field reflect.StructField) {
	// One-time registration hook
}

func (m *MyMixin) SetupEmbedded(ctx context.Context, owner attrs.Definer) error {
	root := embedder.RootContext(ctx).Root
	_ = root
	m.owner = owner
	return nil
}

func (m *MyMixin) PreSaveEmbedded(ctx context.Context, owner attrs.Definer) error {
	// Mutate or validate fields before save
	return nil
}

func (m *MyMixin) PostSaveEmbedded(ctx context.Context, owner attrs.Definer) error {
	// React after save
	return nil
}
```

### Related Helpers

- `embedder.RootContext(ctx context.Context) *embedder.RootValueContext` — returns the root struct passed to `Bind`.
- `embedder.FieldByIndexNew(value reflect.Value, index []int) (parent, field reflect.Value)` — walks an index path allocating `nil` pointers along the way.

---

## Core Model Field Definitions (`src/core/attrs`)

Import path: `github.com/Nigel2392/go-django/src/core/attrs`  
Source: `src/core/attrs/definitions.go`

### `attrs.FieldEmbedders` — `<TypeName>Fields`

- **Registry signature:** `func(context.Context, *FieldsMap) error`
- **Method name:** `<TypeName>Fields` (exported types only; generic suffix stripped)
- **OnlyDirectEmbedders:** `true`
- **Parameters (in order):**
  1. `ctx context.Context` — *optional* (`ContextArg(true)`)
  2. `owner Definer` — *required* (`EmbedValue(false, Ascend[Definer](1))`; may use the concrete parent type `E`)
  3. `fields *attrs.FieldsMap` — *required* (`Arg(false, *FieldsMap)`)
- **When registered:** `attrs.RegisterModel` (`src/core/attrs/meta.go`).
- **When invoked:** Inside `attrs.Make` (`src/core/attrs/definitions.go`), after unpacking explicit field definitions passed to `attrs.Make(...)`. Panics if any embedder returns an error.
- **Purpose:** Allow embedded mixins to contribute `attrs.Field` definitions (columns, relations, form fields) to any model that embeds them.

```go
func (m *MyMixin[E]) MyMixinFields(ctx context.Context, owner E, fields *attrs.FieldsMap) error {
	fields.Set("ExternalID", fattrs.Field(owner, "ExternalID", &m.ExternalID))
	return nil
}
```

---

## HTTP Request Parameters (`src/utils/httputils`)

Import path: `github.com/Nigel2392/go-django/src/utils/httputils`  
Source: `src/utils/httputils/request_params.go`

### `httputils.RequestParameterEmbeddersRegistry` — `DjangoRequestParameters_For_<TypeName>`

- **Registry signature:** `func(r *http.Request, object attrs.Definer, params RequestParameters)`
- **Method name:** `DjangoRequestParameters_For_<TypeName>` (via `bedmaking.Make`)
- **OnlyDirectEmbedders:** `true`
- **Parameters (in order):**
  1. `r *http.Request` — *required*
  2. `object attrs.Definer` — *required*
  3. `params httputils.RequestParameters` — *required* (a `url.Values`-backed map with `Get`/`Set`/`Add`/`Del`/`Has`/`Encode`/`EncodeForURL`)
- **When registered:** Automatically on `attrs.InitModelRegister`.
- **When invoked:** `httputils.RequestParametersForModel(r, object)`:
  - `contrib/admin/views_impl_list_view.go` (`AdminListView.Bind`)
  - `contrib/chooser/chooser.go` (`listChooser`, `createChooser`) and `contrib/chooser/chooser_list.go` (`ChooserListPage.Bind`)
  - `contrib/treenode/admin_list_view.go` and `contrib/treenode/admin_list_view_children.go`
  - `contrib/shop/views/adminviews/generic/listview.go` and `contrib/shop/views/adminviews/view_product.go`
- **Behavior:** If any embedder populates at least one key in `params`, `RequestParametersForModel` attaches `params` to the returned request's context (readable via `httputils.RequestParametersFromContext(ctx)`). Views use these parameters to preserve query parameters across links (such as Add URLs) and to pass request-scoped filters down to `QuerySetEmbedders`.

```go
func (m *MyMixin) DjangoRequestParameters_For_MyMixin(r *http.Request, model attrs.Definer, params httputils.RequestParameters) {
	if v := r.URL.Query().Get("tenant"); v != "" {
		params.Set("tenant", v)
	}
}
```

---

## View & Object Mixin Discovery (`src/utils/mixins`)

Import path: `github.com/Nigel2392/go-django/src/utils/mixins`  
Source: `src/utils/mixins/mixins.go`

### `mixins.EmbedderRegistry` — `Bind<TypeName>AsMixin`

- **Registry signature:** `func(*MixinList[any])`
- **Method name:** `Bind<TypeName>AsMixin` (generic suffix stripped; does **not** filter unexported names)
- **OnlyDirectEmbedders:** `true`
- **Parameters (in order):**
  1. `list *mixins.MixinList[any]` — *required* (`Arg(false, *MixinList[any])`)
  2. `parent any` — *optional* (`EmbedValue(true, Ascend[any](1))`)
- **When registered:** Manual — callers must call `mixins.EmbedderRegistry.Register(obj)`.
- **When invoked:** Inside `mixins.EmbeddedMixins[IN, OUT](obj, depth)`, which is passed to `mixins.BuildMixinTreeFunc` (for example, in `src/views/list/list_view.go`).
- **Behavior:** Appends mixins added to `MixinList` before any mixins returned by `obj.(mixins.Definer[OUT]).Mixins()`. Note that `EmbeddedMixins` constructs `MixinList[OUT]` and passes `&l` to `EmbedderRegistry.Call`, so `OUT` must match `*MixinList[any]` when using `EmbedderRegistry`.

```go
func (m *MyViewMixin) BindMyViewMixinAsMixin(list *mixins.MixinList[any], parent any) {
	list.Add(m)
}
```

---

## ORM QuerySet Setup (`queries/src`)

Import path: `github.com/Nigel2392/go-django/queries/src`  
Source: `queries/src/queries_models_embedders.go`

### `queries.QuerySetEmbedders` — `Setup<TypeName>QuerySet`

- **Registry signature:** `func(context.Context, attrs.Definer, AbstractBaseQuerySet)`
- **Method name:** `Setup<TypeName>QuerySet` (via `bedmaking.Make`)
- **OnlyDirectEmbedders:** `true`
- **Parameters (in order):**
  1. `ctx context.Context` — *optional* (`ContextArg(true)`)
  2. `model attrs.Definer` — *required* (`Arg(false, attrs.Definer)`)
  3. `qs queries.AbstractBaseQuerySet` — *required* (`Arg(false, AbstractBaseQuerySet)`)
- **When registered:** Automatically on `attrs.OnBeforeModelRegister` (`queries/src/queries_init.go`).
- **When invoked:**
  - `contrib/chooser/chooser_list.go` (`ChooserListPage.getQuerySet`)
  - Any caller invoking `queries.QuerySetEmbedders.Call(model, ctx, model, qs)` directly.
- **Purpose:** Apply automatic scoping (such as locale filtering via `httputils.RequestParametersFromContext(ctx)`, soft-delete filtering, or tenant isolation) to a `QuerySet`.

```go
func (m *MyMixin) SetupMyMixinQuerySet(ctx context.Context, model attrs.Definer, qs queries.AbstractBaseQuerySet) {
	if params, ok := httputils.RequestParametersFromContext(ctx); ok && params.Has("tenant") {
		qs.AddFilter("Tenant", params.Get("tenant"))
	}
}
```

---

## Database Migrator Indexes (`queries/src/migrator`)

Import path: `github.com/Nigel2392/go-django/queries/src/migrator`  
Source: `queries/src/migrator/engine_table.go`

### `migrator.MigratorIndexEmbedders` — `<TypeName>MigratorIndex`

- **Registry signature:** `func(attrs.Definer, *[]Index)`
- **Method name:** `<TypeName>MigratorIndex` (exported types only; generic suffix stripped)
- **OnlyDirectEmbedders:** `true`
- **Parameters (in order):**
  1. `obj attrs.Definer` — *required* (`Arg(false, attrs.Definer)`)
  2. `indexes *[]migrator.Index` — *required* (`Arg(false, *[]Index)`)
- **When registered:** During migrator model discovery in `queries/src/migrator/models_map.go` (or manually via `MigratorIndexEmbedders.Register(model)` in isolated tests).
- **When invoked:** Inside `migrator.NewModelTable(obj)` (`queries/src/migrator/engine_table.go`), after collecting `IndexDefiner` and `UniqueTogetherDefiner` indexes. Any appended `Index` with a `nil` internal `table` pointer is automatically attached to the `ModelTable`. Panics on error.
- **Purpose:** Allow embedded mixins to add database indexes or unique constraints (for example, `TranslatableMixin` appends a unique composite index on `TranslationKey` and `Locale`).

```go
func (m *MyMixin) MyMixinMigratorIndex(obj attrs.Definer, indexes *[]migrator.Index) {
	*indexes = append(*indexes, migrator.Index{
		Fields: []string{"Tenant", "Slug"},
		Unique: true,
	})
}
```

---

## Admin Site & Views (`contrib/admin`)

Import path: `github.com/Nigel2392/go-django/contrib/admin`  
Sources: `contrib/admin/admin_impl_model.go`, `contrib/admin/view_embedders.go`, `contrib/admin/views_base.go`

### Admin Model Routing: `modelViewEmbedders` *(unexported)* — `RegisterAdminViews`

- **Registry signature:** `func(*Admin, mux.Multiplexer) error`
- **Method name:** `RegisterAdminViews` (fixed name)
- **OnlyDirectEmbedders:** `true`
- **Target object:** The registered **admin `Model` / `RoutableModel` definition struct** (e.g., a custom struct embedding `*admin.OptionsModel[T]`), **not** the underlying ORM `attrs.Definer` model.
- **Parameters (in order):**
  1. `a *admin.Admin` — *required* (`Arg(false, *Admin)`)
  2. `model admin.RoutableModel` — *required* (`EmbedValue(false, Ascend[RoutableModel](1))`)
  3. `rt mux.Multiplexer` — *required* (`Arg(false, mux.Multiplexer)`)
- **When registered:** `Application.Register` (`contrib/admin/admin_impl_app.go`) and legacy `AppDefinition.Register` (`contrib/admin/v1_definitions_apps.go`).
- **When invoked:** `OptionsModel.BuildRouting` (`contrib/admin/admin_impl_model.go`) and legacy `ModelDefinition.BuildRouting` (`contrib/admin/v1_definitions_models.go`), immediately after creating the model's root route on `rt`.
- **Purpose:** Allow structs embedded inside a custom admin `Model` implementation to mount additional sub-routes onto the admin multiplexer.

```go
func (e *CustomAdminRouteEmbedder) RegisterAdminViews(a *admin.Admin, m admin.RoutableModel, rt mux.Multiplexer) error {
	rt.Get("/extra/", myHandler, "extra")
	return nil
}
```

### Admin List View Embedders (`BaseAdminMixinView`)

Four per-model generic factories share the same base options (`baseEmbeddersOptions[T]`):

- **OnlyDirectEmbedders:** `true`
- **Shared optional leading parameters (in order):**
  1. `r *http.Request` — *optional* (`Arg(true, *http.Request)`)
  2. `a *admin.Admin` — *optional* (`Arg(true, *Admin)`)
  3. `m admin.Model` — *optional* (`Arg(true, Model)`)
  4. `obj T` — *optional* (`Arg(true, T)`)
- **Final required output parameter:** Varies per factory (`Arg(false, V)`).
- **Return value of factory:** Each factory registers `obj` and returns `nil` if `r.Count(obj) == 0`, so views with no matching embedders skip the call with zero overhead.
- **Setup & invocation helper:** `BaseAdminMixinView[T, M].SetupForModel()` (`contrib/admin/views_base.go`) initializes all four registries (`FiltersEmbedders`, `BulkActionsEmbedders`, `MixinEmbedders`, `HeaderActionsEmbedders`) for `v.Model.GetObject().(T)` and invokes them via `v.Call(reg, r, instance, val)`.

#### 1. `admin.View_List_MixinEmbedders[T](obj T)` — `Admin<TypeName>Mixins`

- **Registry signature:** `func(*http.Request, *Admin, Model, T, *[]views.View)`
- **Final required parameter:** `items *[]views.View`
- **When invoked:**
  - `AdminListView.Bind` (`contrib/admin/views_impl_list_view.go`, inside `list.View.Mixins`)
  - `BaseTreeNodeView.mixinsForView` (`contrib/treenode/admin_list_view_base.go`)
  - `treenode.filterMenuRootQuerySet` (`contrib/treenode/admin_menu_filters.go`, runs any returned `list.ListView__QuerySetFilterer[T]` mixins against sidebar menu root nodes)
  - `shop` generic admin list view (`contrib/shop/views/adminviews/generic/listview.go`)
- **Purpose:** Attach `views.View` list mixins (such as query-set filterers or extra list behavior) to admin list views.

#### 2. `admin.View_List_BulkActionsEmbedders[T](obj T)` — `Admin<TypeName>BulkActions`

- **Registry signature:** `func(*http.Request, *Admin, Model, T, *[]BulkAction[T])`
- **Final required parameter:** `items *[]admin.BulkAction[T]`
- **When invoked:**
  - `AdminListView.Bind` (`contrib/admin/views_impl_list_view.go`)
  - `BaseTreeNodeView.mixinsForView` (`contrib/treenode/admin_list_view_base.go`)
- **Purpose:** Append bulk actions to admin list views for models embedding the mixin.

#### 3. `admin.View_List_FiltersURLEmbedders[T](obj T)` — `Admin<TypeName>Filter`

- **Registry signature:** `func(*http.Request, *Admin, Model, T, *filters.Filters[T])`
- **Method name:** `Admin<TypeName>Filter` *(singular `Filter`, despite the `FiltersURL` factory name)*
- **Final required parameter:** `f *filters.Filters[T]`
- **When invoked:** `AdminListView.Bind` (`contrib/admin/views_impl_list_view.go`), when `len(v.Filters) > 0 || v.FiltersEmbedders.Count(obj) > 0`, before `filterForm.Filter(...)` runs.
- **Purpose:** Register `contrib/filters` filter specs onto an admin list view's filter form.

#### 4. `admin.View_List_HeaderActionsEmbedders[T](obj T)` — `Admin<TypeName>HeaderActions`

- **Registry signature:** `func(*http.Request, *Admin, Model, T, *[]templ.Component)`
- **Final required parameter:** `items *[]templ.Component`
- **When invoked:**
  - `AdminListView.Bind` (`contrib/admin/views_impl_list_view.go`, inside `ChangeContextFn`)
  - `TreeNodeListView` (`contrib/treenode/admin_list_view.go`) and `TreeNodeChildrenListView` (`contrib/treenode/admin_list_view_children.go`, passing the parent node as target)
  - `shop` generic admin list view (`contrib/shop/views/adminviews/generic/listview.go`)
- **Purpose:** Append `templ.Component` buttons/controls (such as a locale switcher dropdown) to the admin list header bar.

#### Example (Admin List View Embedders)

```go
// Optional leading parameters (r, a, m, obj) can be omitted as needed.
func (m *MyMixin[T]) AdminMyMixinMixins(r *http.Request, model T, items *[]views.View) {
	*items = append(*items, myListMixin[T]{})
}

func (m *MyMixin[T]) AdminMyMixinBulkActions(r *http.Request, model T, items *[]admin.BulkAction[T]) {
	*items = append(*items, myBulkAction[T]{})
}

func (m *MyMixin[T]) AdminMyMixinFilter(r *http.Request, f *filters.Filters[T]) {
	f.Add(myFilterSpec[T]{})
}

func (m *MyMixin[T]) AdminMyMixinHeaderActions(r *http.Request, model T, items *[]templ.Component) {
	*items = append(*items, myHeaderButton())
}
```

### Admin Create / Chooser Initial Data: `admin.InitialDataEmbedders` — `AdminAdd<TypeName>InitialData`

- **Registry signature:** `func(*http.Request, attrs.Definer, map[string]any)`
- **Method name:** `AdminAdd<TypeName>InitialData` (exported types only; generic suffix stripped)
- **OnlyDirectEmbedders:** `true`
- **Parameters (in order):**
  1. `r *http.Request` — *optional* (`Arg(true, *http.Request)`)
  2. `model attrs.Definer` — *optional* (`Arg(true, attrs.Definer)`)
  3. `initial map[string]any` — *required* (`Arg(false, map[string]any)`)
- **When registered:** Automatically on `attrs.InitModelRegister` (`contrib/admin/view_embedders.go`).
- **When invoked:**
  - `AdminCreateView.formSpec` (`contrib/admin/views_impl_create_view.go`, runs before `v.Defaults`)
  - Admin chooser create page (`contrib/admin/admin_choosers.go`, inside `GetInitialFn`)
  - Shop product create view (`contrib/shop/views/adminviews/view_product.go`, called on both the specific product instance and its embedded base `*products.Product`)
- **Purpose:** Pre-populate initial form values when creating a model in the admin or chooser (for example, pre-selecting `Locale` from the current request's `__loc` parameter).

```go
func (m *MyMixin) AdminAddMyMixinInitialData(r *http.Request, model attrs.Definer, initial map[string]any) {
	if v := r.URL.Query().Get("tenant"); v != "" {
		initial["Tenant"] = v
	}
}
```

---

## Audit Logs (`contrib/reports/audit_logs`)

Import path: `github.com/Nigel2392/go-django/contrib/reports/audit_logs`  
Sources: `contrib/reports/audit_logs/registry.go`, `contrib/reports/audit_logs/registry_definition.go`

> **Note:** Neither `TitleEmbedders` nor `ActionEmbedders` auto-registers models. Call `auditlogs.TitleEmbedders.Register(entry)` and/or `auditlogs.ActionEmbedders.Register(entry)` for any custom `LogEntry` struct type that embeds mixins implementing these hooks.

### `auditlogs.TitleEmbedders` — `<TypeName>LogEntryTitle`

- **Registry signature:** `func(*http.Request, Definition, LogEntry, *[]string)`
- **Method name:** `<TypeName>LogEntryTitle` (via `bedmaking.Make`)
- **OnlyDirectEmbedders:** `true`
- **Parameters (in order):**
  1. `r *http.Request` — *required*
  2. `def auditlogs.Definition` — *required*
  3. `entry auditlogs.LogEntry` — *required*
  4. `titleParts *[]string` — *required*
- **When invoked:** `BoundDefinition.Label()` (`contrib/reports/audit_logs/registry_definition.go`). `titleParts` starts with `[]string{def.GetLabel(r, entry)}` and is joined with `" "` after embedders run.
- **Purpose:** Append badges or suffixes (such as a locale tag) to an audit log entry's rendered label.

### `auditlogs.ActionEmbedders` — `<TypeName>LogEntryActions`

- **Registry signature:** `func(*http.Request, Definition, LogEntry, *[]LogEntryAction)`
- **Method name:** `<TypeName>LogEntryActions` (via `bedmaking.Make`)
- **OnlyDirectEmbedders:** `true`
- **Parameters (in order):**
  1. `r *http.Request` — *required*
  2. `def auditlogs.Definition` — *required*
  3. `entry auditlogs.LogEntry` — *required*
  4. `actions *[]auditlogs.LogEntryAction` — *required*
- **When invoked:** `BoundDefinition.Actions()` (`contrib/reports/audit_logs/registry_definition.go`), after `def.GetActions(r, entry)` and before the built-in filter actions (`This type only`, `This model type only`, `This object only`).
- **Purpose:** Append custom links/actions to an audit log entry row.

```go
func (m *MyMixin) MyMixinLogEntryTitle(r *http.Request, def auditlogs.Definition, log auditlogs.LogEntry, title *[]string) {
	*title = append(*title, fmt.Sprintf("[%s]", m.Tag))
}

func (m *MyMixin) MyMixinLogEntryActions(r *http.Request, def auditlogs.Definition, log auditlogs.LogEntry, actions *[]auditlogs.LogEntryAction) {
	*actions = append(*actions, &auditlogs.BaseAction{
		DisplayLabel: "Inspect",
		ActionURL:    "/inspect/",
	})
}
```

---

## Tree Nodes (`contrib/treenode`)

Import path: `github.com/Nigel2392/go-django/contrib/treenode`  
Sources: `contrib/treenode/queryset.go`, `contrib/treenode/admin_menu_filters.go`

In addition to defining the three registries below, `contrib/treenode`'s admin views also invoke `admin.View_List_MixinEmbedders`, `admin.View_List_BulkActionsEmbedders`, `admin.View_List_HeaderActionsEmbedders`, and `httputils.RequestParametersForModel`.

### `treenode.BeforeAddChildEmbedders` — `<TypeName>BeforeAddChild`

- **Registry signature:** `func(context.Context, attrs.Definer, attrs.Definer) error`
- **Method name:** `<TypeName>BeforeAddChild` (exported types only; generic suffix stripped)
- **OnlyDirectEmbedders:** `true`
- **Parameters (in order):**
  1. `ctx context.Context` — *optional* (`ContextArg(true)`)
  2. `parent attrs.Definer` — *required* (`Arg(false, attrs.Definer)`) — the persisted parent row
  3. `child attrs.Definer` — *required* (`Arg(false, attrs.Definer)`) — the new child node being added
- **When registered & invoked:** Automatically registered and called inside `TreeQuerySet.AddChildren` (`contrib/treenode/queryset.go`, also used by `AddChild`) when adding under a parent (not called for root nodes). Returning a non-nil `error` aborts insertion.
- **Purpose:** Inherit or validate parent-child invariants before inserting a child node (for example, `TranslatableMixin` defaults a child's `Locale` to its parent's `Locale` and rejects mismatched locales).

### `treenode.BeforeMoveNodeEmbedders` — `<TypeName>BeforeMoveNode`

- **Registry signature:** `func(context.Context, attrs.Definer, attrs.Definer) error`
- **Method name:** `<TypeName>BeforeMoveNode` (exported types only; generic suffix stripped)
- **OnlyDirectEmbedders:** `true`
- **Parameters (in order):**
  1. `ctx context.Context` — *optional* (`ContextArg(true)`)
  2. `node attrs.Definer` — *required* (`Arg(false, attrs.Definer)`) — the current persisted node being moved
  3. `newParent attrs.Definer` — *required* (`Arg(false, attrs.Definer)`) — the target parent row
- **When registered & invoked:** Automatically registered and called inside `TreeQuerySet.MoveNode` (`contrib/treenode/queryset.go`) before updating paths and depths. Returning a non-nil `error` aborts the move.
- **Purpose:** Enforce invariants when reparenting a node (for example, `TranslatableMixin` prevents moving a node under a parent with a different `Locale`).

### `treenode.MenuFilterEmbedders[T](obj T)` — `<TypeName>MenuFilters`

- **Registry signature:** `func(*http.Request, *admin.Admin, admin.Model, T, *[]telepath.AdapterGetter)`
- **Method name:** `<TypeName>MenuFilters` (exported types only; generic suffix stripped)
- **OnlyDirectEmbedders:** `true`
- **Parameters (in order):**
  1. `r *http.Request` — *optional* (`Arg(true, *http.Request)`)
  2. `a *admin.Admin` — *optional* (`Arg(true, *admin.Admin)`)
  3. `m admin.Model` — *optional* (`Arg(true, admin.Model)`)
  4. `obj T` — *optional* (`Arg(true, T)`)
  5. `items *[]telepath.AdapterGetter` — *required* (`Arg(false, *[]telepath.AdapterGetter)`)
- **When registered & invoked:** Created and registered per call in `packMenuFilters` (`contrib/treenode/admin_menu_filters.go`) when building the admin sidebar tree menu; returns `nil` when `Count(obj) == 0`. Collected items are packed into JSON with `telepath.PackJSON(r.Context(), treenode.MenuJSContext, items)`.
- **Purpose:** Contribute client-side Telepath filter widgets to a tree model's admin sidebar menu (for example, `TranslatableMixinMenuFilters` adds a locale selector when multiple locales are configured).

```go
func (m *MyMixin[T]) MyMixinBeforeAddChild(ctx context.Context, parent, child attrs.Definer) error {
	// Validate or copy fields from parent to child
	return nil
}

func (m *MyMixin[T]) MyMixinBeforeMoveNode(ctx context.Context, node, newParent attrs.Definer) error {
	// Reject invalid moves
	return nil
}

func (m *MyMixin[T]) MyMixinMenuFilters(r *http.Request, model T, items *[]telepath.AdapterGetter) {
	*items = append(*items, myTelepathFilter)
}
```

---

## Built-In Mixins Using Embedders

| Mixin | Package | Implemented Embedder Hooks |
| --- | --- | --- |
| `TranslatableMixin[E]` | `contrib/translations` | `TranslatableMixinFields`, `TranslatableMixinMigratorIndex`, `TranslatableMixinBeforeAddChild`, `TranslatableMixinBeforeMoveNode`, `TranslatableMixinLogEntryTitle`, `DjangoRequestParameters_For_TranslatableMixin`, `SetupTranslatableMixinQuerySet`, `AdminAddTranslatableMixinInitialData`, `AdminTranslatableMixinMixins`, `AdminTranslatableMixinHeaderActions`, `TranslatableMixinMenuFilters` |
| `TreeNode[E]` | `contrib/treenode` | `RegisterEmbedded`, `SetupEmbedded`, `TreeNodeFields` |
| `Specific[E]` | `queries/src/specific` | `SetupEmbedded`, `PreSaveEmbedded` |
