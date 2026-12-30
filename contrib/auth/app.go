package auth

import (
	"context"
	"embed"
	"fmt"
	"log/slog"
	"net/http"
	"sync"

	"github.com/Nigel2392/go-django/contrib/admin"
	"github.com/Nigel2392/go-django/contrib/admin/icons"
	"github.com/Nigel2392/go-django/contrib/admin/panels"
	"github.com/Nigel2392/go-django/contrib/admin/searches"
	autherrors "github.com/Nigel2392/go-django/contrib/auth/auth_errors"
	"github.com/Nigel2392/go-django/contrib/auth/users"
	chooser "github.com/Nigel2392/go-django/contrib/chooser"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/queries/src/expr"
	"github.com/Nigel2392/go-django/queries/src/migrator"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/apps"
	"github.com/Nigel2392/go-django/src/core/assert"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/checks"
	"github.com/Nigel2392/go-django/src/core/command"
	"github.com/Nigel2392/go-django/src/core/contenttypes"
	"github.com/Nigel2392/go-django/src/core/ctx"
	"github.com/Nigel2392/go-django/src/core/filesystem"
	"github.com/Nigel2392/go-django/src/core/filesystem/tpl"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/forms"
	"github.com/Nigel2392/go-django/src/forms/fields"
	"github.com/Nigel2392/go-django/src/forms/modelforms"
	"github.com/Nigel2392/go-django/src/permissions"
	"github.com/Nigel2392/go-django/src/utils/djangoapps"
	"github.com/Nigel2392/go-django/src/views/list"
	"github.com/Nigel2392/mux/v2"
	"github.com/Nigel2392/mux/v2/middleware/authentication"
	"github.com/Nigel2392/mux/v2/middleware/sessions"
	"github.com/alexedwards/scs/v2"
)

// The AuthApplication struct is the main struct used for the auth app.
type AuthApplication struct {
	*apps.AppConfig
	Session         *scs.SessionManager
	LoginWithEmail  bool
	LoginReverseURL string
}

var Auth *AuthApplication = &AuthApplication{}

var registerAuthLogExtractorOnce sync.Once

//go:embed migrations/*
var migrationFS embed.FS

var ChooseUser = func() *chooser.ChooserDefinition[users.User] {
	users.UserChooser = &chooser.ChooserDefinition[users.User]{
		Title: trans.S("User Chooser"),
		Model: &User{},
		PreviewString: func(ctx context.Context, instance users.User) string {
			return instance.(*User).Email.Address
		},
		ListPage: &chooser.ChooserListPage[users.User]{
			SearchFields: []searches.SearchField{
				{
					Name:   "Username",
					Lookup: expr.LOOKUP_ICONTANS,
				},
				{
					Name:   "Email",
					Lookup: expr.LOOKUP_ICONTANS,
				},
				{
					Name:   "FirstName",
					Lookup: expr.LOOKUP_ICONTANS,
				},
				{
					Name:   "LastName",
					Lookup: expr.LOOKUP_ICONTANS,
				},
			},
			QuerySet: func(r *http.Request, model users.User) (*queries.QuerySet[users.User], error) {
				var currentUser = authentication.Retrieve(r)
				var user = currentUser.(*User)
				return queries.GetQuerySet[users.User](&User{}).
					Filter(expr.Q("ID", user.ID).Not(true)).
					OrderBy("Email"), nil
			},
		},
		CreatePage: &chooser.ChooserFormPage[users.User]{},
	}

	return users.UserChooser
}()

func NewAppConfig() django.AppConfig {
	var app = &AuthApplication{
		AppConfig: apps.NewAppConfig("auth"),
	}
	app.Deps = []string{"session"}
	app.Cmd = []command.Command{
		command_create_user,
		command_change_user,
		command_set_password,
	}
	app.ModelObjects = []attrs.Definer{
		&User{},
		&users.Group{},
		&users.Permission{},
		&users.UserGroup{},
		&users.GroupPermission{},
		&users.UserPermission{},
	}
	app.Routing = func(m mux.Multiplexer) {
		m.Use(
			AddUserMiddleware(),
		)

		if djangoapps.CONFIG.Get(APPVAR_REGISTER_AUTH_URLS, true) {
			var g = m.Any("/auth", nil, "auth")
			g.Handle(mux.GET, "/login", http.HandlerFunc(viewUserLogin), "login")
			g.Handle(mux.POST, "/login", http.HandlerFunc(viewUserLogin))

			if djangoapps.CONFIG.Get(APPVAR_ALLOW_USER_REGISTER, true) {
				g.Handle(mux.GET, "/register", http.HandlerFunc(viewUserRegister), "register")
				g.Handle(mux.POST, "/register", http.HandlerFunc(viewUserRegister))
			}

			g.Handle(mux.POST, "/logout", http.HandlerFunc(LogoutView), "logout")
		}
	}
	app.Init = func(settings django.Settings) error {
		registerAuthLogExtractorOnce.Do(func() {
			logger.RegisterContextExtractor(func(ctx context.Context) []slog.Attr {
				if s := sessions.SessionFromContext(ctx); s != nil {
					if uid, ok := s.Get(SESSION_COOKIE_NAME).(uint64); ok && uid > 0 {
						return []slog.Attr{slog.Uint64("user_id", uid)}
					}
				}
				return nil
			})
		})

		loginWithEmail, ok := settings.Get(APPVAR_AUTH_EMAIL_LOGIN)
		if ok {
			Auth.LoginWithEmail = loginWithEmail.(bool)
		}

		loginReverseUrl, ok := settings.Get(APPVAR_LOGIN_VIEW_REVERSE_URL)
		if ok {
			Auth.LoginReverseURL = loginReverseUrl.(string)
		} else {
			Auth.LoginReverseURL = "auth:login"
		}

		sessInt, ok := settings.Get(django.APPVAR_SESSION_MANAGER)
		assert.True(ok, "%s setting is required for 'auth' app", django.APPVAR_SESSION_MANAGER)

		sess, ok := sessInt.(*scs.SessionManager)
		assert.True(ok, "%s setting must be of type *scs.SessionManager", django.APPVAR_SESSION_MANAGER)

		dbInt, ok := settings.Get(django.APPVAR_DATABASE)
		assert.True(ok, "DATABASE setting is required for 'auth' app")

		db, ok := dbInt.(drivers.Database)
		assert.True(ok, "DATABASE setting must adhere to auth-drivers.DB interface")

		if !django.AppInstalled("migrator") {
			var schemaEditor, err = migrator.GetSchemaEditor(db.Driver())
			if err != nil {
				return fmt.Errorf("failed to get schema editor: %w", err)
			}

			var table = migrator.NewModelTable(&User{})
			if err := schemaEditor.CreateTable(context.Background(), table, true); err != nil {
				return fmt.Errorf("failed to create pages table: %w", err)
			}

			for _, index := range table.Indexes() {
				if err := schemaEditor.AddIndex(context.Background(), table, index, true); err != nil {
					return fmt.Errorf("failed to create index %s: %w", index.Name(), err)
				}
			}
		}

		Auth.Session = sess
		Auth.CtxProcessors = []func(ctx.ContextWithRequest){}

		// Set the user in the context if a request is present in the context.
		tpl.RequestProcessors(func(rc ctx.ContextWithRequest) {
			rc.Set("User",
				authentication.Retrieve(
					rc.Request(),
				),
			)
		})

		// Register hooks for authentication errors.
		//
		// These will intercept the server errors and allow for
		// custom handling of authentication errors.
		autherrors.RegisterHook(Auth.LoginReverseURL)

		// Configure the admin app for logins and logouts with the appropriate
		// user model.
		admin.ConfigureAuthentication(admin.FormAuthentication[*BaseUserForm]{
			LoginForm: func(r *http.Request) *BaseUserForm {
				return UserLoginForm(r)
			},
			LogoutFn: Logout,
		})

		// Register the user model with the contenttypes package.
		//
		// This allows for the user model to be used in the admin app,
		// as well as in other apps that require it.
		contenttypes.Register(&contenttypes.ContentTypeDefinition{
			ContentObject:  &User{},
			GetLabel:       trans.S("User"),
			GetPluralLabel: trans.S("Users"),
			GetDescription: trans.S("User model for authentication"),
		})

		// Register the user model and the auth app with the admin app.
		var _ = admin.AdminSite.Register(
			// Register the auth app with the admin app.
			&admin.AppOptions{
				Name:                "auth",
				RegisterToAdminMenu: true,
				AppLabel:            trans.S("Authentication and Authorization"),
				AppDescription:      trans.S("Manage users and groups, control access to your site with permissions."),
				MenuLabel:           trans.S("Auth"),
				MenuOrder:           995,
				MenuIcon: func() string {
					return `<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" fill="currentColor" class="bi bi-shield-exclamation" viewBox="0 0 16 16">
    <!-- The MIT License (MIT) -->
    <!-- Copyright (c) 2011-2024 The Bootstrap Authors -->
	<path d="M5.338 1.59a61 61 0 0 0-2.837.856.48.48 0 0 0-.328.39c-.554 4.157.726 7.19 2.253 9.188a10.7 10.7 0 0 0 2.287 2.233c.346.244.652.42.893.533q.18.085.293.118a1 1 0 0 0 .101.025 1 1 0 0 0 .1-.025q.114-.034.294-.118c.24-.113.547-.29.893-.533a10.7 10.7 0 0 0 2.287-2.233c1.527-1.997 2.807-5.031 2.253-9.188a.48.48 0 0 0-.328-.39c-.651-.213-1.75-.56-2.837-.855C9.552 1.29 8.531 1.067 8 1.067c-.53 0-1.552.223-2.662.524zM5.072.56C6.157.265 7.31 0 8 0s1.843.265 2.928.56c1.11.3 2.229.655 2.887.87a1.54 1.54 0 0 1 1.044 1.262c.596 4.477-.787 7.795-2.465 9.99a11.8 11.8 0 0 1-2.517 2.453 7 7 0 0 1-1.048.625c-.28.132-.581.24-.829.24s-.548-.108-.829-.24a7 7 0 0 1-1.048-.625 11.8 11.8 0 0 1-2.517-2.453C1.928 10.487.545 7.169 1.141 2.692A1.54 1.54 0 0 1 2.185 1.43 63 63 0 0 1 5.072.56"/>
  	<path d="M7.001 11a1 1 0 1 1 2 0 1 1 0 0 1-2 0M7.1 4.995a.905.905 0 1 1 1.8 0l-.35 3.507a.553.553 0 0 1-1.1 0z"/>
</svg>`
				},
				// EnableIndexView: true,
			},
			// Register the user model with the admin app.
			admin.LegacyModelOptions[*User]{
				Name:      "user",
				Model:     &User{},
				MenuLabel: trans.S("Users"),
				MenuIcon: func(ctx context.Context) string {
					icon, err := icons.RenderedIcon[string](ctx, "icon-user", map[string]string{
						"width":  "32",
						"height": "32",
					})
					if err == nil {
						return icon
					}
					return ""
				},
				RegisterToAdminMenu: true,
				URLBuilders: []any{
					ChooseUser,
				},
				Labels: map[string]func(ctx context.Context) string{
					"ID":              trans.S("ID"),
					"Email":           trans.S("Email"),
					"Username":        trans.S("Username"),
					"FirstName":       trans.S("First name"),
					"LastName":        trans.S("Last name"),
					"Password":        trans.S("Password"),
					"IsAdministrator": trans.S("Is administrator"),
					"IsActive":        trans.S("Is active"),
					"CreatedAt":       trans.S("Created at"),
					"UpdatedAt":       trans.S("Updated at"),
					"LastLogin":       trans.S("Last login"),
				},
				// Customize the view / fields for the user models' create view.
				AddView: admin.FormViewOptions[*User]{
					ViewOptions: admin.ViewOptions{
						Exclude: []string{"ID", "CreatedAt", "UpdatedAt"},
						// Require auth app access and add permission before allowing user creation.
						Permissions: []string{admin.AdminSite.Permission(admin.PERM_VIEW_APP, "auth"), admin.AdminSite.Permission(admin.PERM_ADD)},
					},
					// Lock and strip privilege fields when non-administrators create users.
					FormInit: initAuthAddForm,
					Panels: []panels.Panel{
						panels.TitlePanel(
							panels.FieldPanel("Email"),
						),
						panels.FieldPanel("Username"),
						panels.RowPanel(
							panels.FieldPanel("FirstName"),
							panels.FieldPanel("LastName"),
						),
						panels.FieldPanel("Password"),
						panels.FieldPanel("IsAdministrator"),
						panels.FieldPanel("IsActive"),
					},
				},
				// Customize the view / fields for the user models' edit view.
				EditView: admin.FormViewOptions[*User]{
					ViewOptions: admin.ViewOptions{
						Exclude: []string{"ID"},
						// Require auth app access and edit permission before allowing user edits.
						Permissions: []string{admin.AdminSite.Permission(admin.PERM_VIEW_APP, "auth"), admin.AdminSite.Permission(admin.PERM_EDIT)},
					},
					FormInit: initAuthEditForm,
					Panels: []panels.Panel{
						panels.TitlePanel(
							panels.FieldPanel("Email"),
						),
						panels.FieldPanel("Username"),
						panels.RowPanel(
							panels.FieldPanel("FirstName"),
							panels.FieldPanel("LastName"),
						),
						panels.FieldPanel("Password"),
						panels.FieldPanel("PasswordConfirm"),
						panels.FieldPanel("IsAdministrator"),
						panels.FieldPanel("IsActive"),
						panels.FieldPanel("LastLogin"),
						panels.FieldPanel("Permissions"),
						panels.FieldPanel("Groups"),
					},
				},
				// Require auth delete permissions and enforce guards against self or admin deletion.
				DeleteView: admin.DeleteViewOptions[*User]{
					Permissions:     []string{admin.AdminSite.Permission(admin.PERM_VIEW_APP, "auth"), admin.AdminSite.Permission(admin.PERM_DELETE)},
					DeleteInstances: deleteAuthUsers,
				},
				// Customize the view / fields for the user models' list view.
				ListView: admin.ListViewOptions[*User]{
					BulkActions: []admin.BulkAction[*User]{
						admin.BulkActionDelete[*User](),
					},
					Search: &searches.SearchOptions{
						ListFields: []string{
							"Email",
							"Username",
							"IsAdministrator",
							"IsActive",
							"LastLogin",
							"CreatedAt",
							"UpdatedAt",
						},
						Fields: []searches.SearchField{
							{
								Name:   "Username",
								Lookup: expr.LOOKUP_ICONTANS,
							},
							{
								Name:   "Email",
								Lookup: expr.LOOKUP_ICONTANS,
							},
							{
								Name:   "FirstName",
								Lookup: expr.LOOKUP_ICONTANS,
							},
							{
								Name:   "LastName",
								Lookup: expr.LOOKUP_ICONTANS,
							},
						},
					},
					ViewOptions: admin.ViewOptions{
						// Require auth app access and list permission before listing user accounts.
						Permissions: []string{admin.AdminSite.Permission(admin.PERM_VIEW_APP, "auth"), admin.AdminSite.Permission(admin.PERM_VIEW_LIST)},
						Fields: []string{
							"ID",
							"Email__Edit",
							"IsAdministrator",
							"IsActive",
							"LastLogin",
							"CreatedAt",
							"UpdatedAt",
						},
					},
					Columns: map[string]list.ListColumn[*User]{
						"Email__Edit": list.LinkColumn(
							trans.S("Email"),
							"Email", func(r *http.Request, defs attrs.Definitions, row *User) string {
								// Omit the user edit link when the caller lacks object-level edit permission.
								if !permissions.HasObjectPermission(r, row, admin.AdminSite.Permission(admin.PERM_EDIT)) {
									return ""
								}
								return admin.AdminSite.Reverse("auth:user:edit", defs.Get("ID"))
							},
						),
						"IsAdministrator": list.BooleanFieldColumn[*User](
							trans.S("Admin"),
							"IsAdministrator",
						),
						"IsActive": list.BooleanFieldColumn[*User](
							trans.S("Active"),
							"IsActive",
						),
						"LastLogin": list.DateTimeFieldColumn[*User](
							trans.DEFAULT_TIME_FORMAT,
							trans.S("Last Login"),
							"LastLogin",
						),
						"CreatedAt": list.DateTimeFieldColumn[*User](
							trans.DEFAULT_TIME_FORMAT,
							trans.S("Created At"),
							"CreatedAt",
						),
						"UpdatedAt": list.DateTimeFieldColumn[*User](
							trans.DEFAULT_TIME_FORMAT,
							trans.S("Updated At"),
							"UpdatedAt",
						),
					},
					PerPage: 25,
				},
			},
			admin.LegacyModelOptions[*users.Group]{
				MenuLabel:           trans.S("Groups"),
				Name:                "groups",
				Model:               &users.Group{},
				RegisterToAdminMenu: true,
				MenuOrder:           2,
				MenuIcon: func(ctx context.Context) string {
					icon, err := icons.RenderedIcon[string](ctx, "icon-group", map[string]string{
						"width":  "32",
						"height": "32",
					})
					if err == nil {
						return icon
					}
					return ""
				},
			},
			admin.LegacyModelOptions[*users.Permission]{
				MenuLabel:           trans.S("Permissions"),
				Name:                "permissions",
				Model:               &users.Permission{},
				RegisterToAdminMenu: true,
				MenuOrder:           3,
				MenuIcon: func(ctx context.Context) string {
					icon, err := icons.RenderedIcon[string](ctx, "icon-permissions", map[string]string{
						"width":  "32",
						"height": "32",
					})
					if err == nil {
						return icon
					}
					return ""
				},
			},
		)

		// Register the auth apps' password field with go-django.
		attrs.RegisterFormFieldType(NewPassword(""), func(opts ...func(fields.Field)) fields.Field {
			var newOpts = []func(fields.Field){
				fields.HelpText("Enter your password"),
				fields.Required(true),
			}
			newOpts = append(newOpts, opts...)
			return NewPasswordField(PasswordFieldOptions{
				Flags:         ChrFlagDEFAULT,
				IsRegistering: true,
			}, newOpts...)
		})

		return nil
	}

	*Auth = *app

	return &migrator.MigratorAppConfig{
		AppConfig: app,
		MigrationFS: filesystem.Sub(
			migrationFS, "migrations/auth",
		),
	}
}

func (app *AuthApplication) Check(ctx context.Context, settings django.Settings) []checks.Message {
	var messages = app.AppConfig.Check(ctx, settings)

	//	APPVAR_AUTH_EMAIL_LOGIN
	//	APPVAR_REGISTER_AUTH_URLS
	//	APPVAR_LOGIN_REDIRECT_URL

	if _, ok := settings.Get(APPVAR_LOGIN_REDIRECT_URL); !ok {
		messages = append(messages, checks.Warningf(
			"auth.login_redirect_url_not_set",
			"Login redirect URL is not set, using default value %q",
			nil, fmt.Sprintf("Set the %q setting to change the login redirect URL",
				APPVAR_LOGIN_REDIRECT_URL,
			),
			DEFAULT_LOGIN_REDIRECT_URL,
		))
	}

	if _, ok := settings.Get(APPVAR_LOGIN_VIEW_REVERSE_URL); !ok {
		messages = append(messages, checks.Warningf(
			"auth.login_reverse_url_not_set",
			"Login view's reverse URL is not set, using default value %q",
			nil, fmt.Sprintf("Set the %q setting to change the login redirect URL",
				APPVAR_LOGIN_VIEW_REVERSE_URL,
			),
			Auth.LoginReverseURL,
		))

	}

	return messages
}

// isAdminActor checks whether the request context belongs to an authenticated administrator to gate privileged user mutations.
func isAdminActor(c context.Context) bool {
	actor := authentication.UserFromContext(c)
	return actor != nil && actor.IsAuthenticated() && actor.IsAdmin()
}

// setFormFieldsReadOnly marks sensitive user form fields read-only so non-administrators cannot edit them in the UI.
func setFormFieldsReadOnly(form modelforms.ModelForm[*User], names ...string) {
	for _, name := range names {
		if field, ok := form.Field(name); ok {
			field.SetReadOnly(true)
		}
	}
}

// initAuthAddForm locks and strips privilege fields during user creation to prevent privilege escalation by non-administrators.
func initAuthAddForm(instance *User, form modelforms.ModelForm[*User]) {
	if !isAdminActor(form.Context()) {
		setFormFieldsReadOnly(form, "IsAdministrator", "Permissions", "Groups")
		form.SetValidators(func(f forms.Form, cleaned map[string]interface{}) []error {
			delete(cleaned, "IsAdministrator")
			delete(cleaned, "Permissions")
			delete(cleaned, "Groups")
			return nil
		})
	}
}

// deleteAuthUsers blocks self-deletion and non-admin deletion of administrator accounts before executing the delete query.
func deleteAuthUsers(c context.Context, instances []*User) error {
	actor := authentication.UserFromContext(c)
	actorUser, _ := actor.(*User)
	actorIsAdmin := actor != nil && actor.IsAuthenticated() && actor.IsAdmin()

	for _, target := range instances {
		if target == nil {
			continue
		}
		if actorUser != nil && target.ID == actorUser.ID {
			return fmt.Errorf("cannot delete your own active account")
		}
		if target.IsAdministrator && !actorIsAdmin {
			return fmt.Errorf("only administrators can delete administrator accounts")
		}
	}

	_, err := queries.GetQuerySetWithContext(c, &User{}).Delete(instances...)
	return err
}

func initAuthEditForm(instance *User, form modelforms.ModelForm[*User]) {
	form.Ordering([]string{
		"Email",
		"Username",
		"FirstName",
		"LastName",
		"IsAdministrator",
		"IsActive",
		"Password",
		"PasswordConfirm",
		"Permissions",
		"Groups",
	})

	form.AddField("PasswordConfirm", NewPasswordField(
		PasswordFieldOptions{
			Flags:             ChrFlagDEFAULT,
			IsRegistering:     true,
			UseDefaultOptions: false,
		},
		fields.Label(trans.S(
			"Password Confirm",
		)),
		fields.HelpText(trans.S(
			"Enter the password again to confirm",
		)),
		fields.Required(false),
	))

	// Mark privilege fields and administrator credentials read-only when edited by a non-administrator.
	actorIsAdmin := isAdminActor(form.Context())
	if !actorIsAdmin {
		setFormFieldsReadOnly(form, "IsAdministrator", "Permissions", "Groups")
		if instance != nil && instance.IsAdministrator {
			setFormFieldsReadOnly(form, "IsActive", "Password", "PasswordConfirm")
		}
	}

	form.SetValidators(func(f forms.Form, cleaned map[string]interface{}) []error {
		// Strip submitted privilege fields and reject non-admin modifications to administrator accounts server-side.
		if !actorIsAdmin {
			delete(cleaned, "IsAdministrator")
			delete(cleaned, "Permissions")
			delete(cleaned, "Groups")
			if instance != nil && instance.IsAdministrator {
				return []error{errors.Wrap(
					autherrors.ErrGenericAuthFail,
					"Only administrators can modify an administrator account",
				)}
			}
		}

		var (
			password1Int = cleaned["Password"]
			password2Int = cleaned["PasswordConfirm"]
			password1, _ = password1Int.(*Password)
			password2, _ = password2Int.(*Password)
		)
		if password2 == nil || password2.Raw == "" {
			if password1 != nil && password1.Raw == instance.Password.Hash {
				delete(cleaned, "Password")
				delete(cleaned, "PasswordConfirm")
				return nil
			}

			return []error{errors.Wrap(
				autherrors.ErrPwdNoMatch,
				"Password confirmation is required when changing the password",
			)}
		}

		if password1.Raw != "" && password2.Raw != "" && password1.Raw != password2.Raw {
			return []error{autherrors.ErrPwdNoMatch}
		} else if password1.Raw != "" && password2.Raw != "" && password1.Raw == password2.Raw {
			cleaned["Password"] = NewPassword(password1.Raw)
		}
		return nil
	})
}
