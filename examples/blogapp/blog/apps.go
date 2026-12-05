package blog

import (
	"embed"
	"flag"
	"fmt"
	"net/http"
	"time"

	"github.com/Nigel2392/go-django/contrib/admin"
	"github.com/Nigel2392/go-django/contrib/admin/panels"
	"github.com/Nigel2392/go-django/contrib/admin/searches"
	"github.com/Nigel2392/go-django/contrib/pages"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/apps"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/command"
	"github.com/Nigel2392/go-django/src/core/contenttypes"
	"github.com/Nigel2392/go-django/src/core/filesystem"
	"github.com/Nigel2392/go-django/src/core/filesystem/static"
	"github.com/Nigel2392/go-django/src/core/filesystem/tpl"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/forms/modelforms"
	"github.com/pkg/errors"
)

type customCommandObj struct {
	printTime bool
	printText string
}

var myCustomCommand = &command.Cmd[customCommandObj]{
	ID:   "mycommand",
	Desc: "Prints the provided text with an optional timestamp",

	FlagFunc: func(m command.Manager, stored *customCommandObj, f *flag.FlagSet) error {
		f.BoolVar(&stored.printTime, "t", false, "Print the current time")
		f.StringVar(&stored.printText, "text", "", "The text to print")
		return nil
	},

	Execute: func(m command.Manager, stored customCommandObj, args []string) error {
		if stored.printText == "" {
			return errors.New("No text provided")
		}

		if stored.printTime {
			fmt.Println(time.Now().Format(time.RFC3339), stored.printText)
		} else {
			fmt.Println(stored.printText)
		}
		return nil
	},
}

var blog *apps.DBRequiredAppConfig

//go:embed assets/**
var blogFS embed.FS

func NewAppConfig() *apps.DBRequiredAppConfig {
	var appconfig = apps.NewDBAppConfig("blog")

	appconfig.ModelObjects = []attrs.Definer{
		&BlogPage{},
		&BlogImage{},
	}

	appconfig.Init = func(settings django.Settings, db drivers.Database) error {
		var (
			tplFS    = filesystem.Sub(blogFS, "assets/templates")
			staticFS = filesystem.Sub(blogFS, "assets/static")
		)

		// Set up the static files for this app
		// They are stored in the "assets/static" directory
		static.AddFS(staticFS, filesystem.MatchAnd(
			filesystem.MatchPrefix("blog/"),
			filesystem.MatchOr(
				filesystem.MatchExt(".css"),
				filesystem.MatchExt(".js"),
				filesystem.MatchExt(".png"),
				filesystem.MatchExt(".jpg"),
				filesystem.MatchExt(".jpeg"),
				filesystem.MatchExt(".svg"),
				filesystem.MatchExt(".gif"),
				filesystem.MatchExt(".ico"),
			),
		))

		// Set up the templates for this app
		// They are stored in the "assets/templates" directory
		tpl.Add(tpl.Config{
			AppName: "blog",
			FS:      tplFS,
			Bases: []string{
				"blog/base.tmpl",
			},
			Matches: filesystem.MatchAnd(
				filesystem.MatchPrefix("blog/"),
				filesystem.MatchExt(".tmpl"),
				filesystem.MatchExt(".tmpl"),
			),
		})

		admin.AdminSite.Register(
			&admin.AppOptions{
				Name:                "blog",
				RegisterToAdminMenu: false,
			},
			admin.LegacyModelOptions[*BlogImage]{
				Name:  "blog_image",
				Model: &BlogImage{},
			},
			admin.LegacyModelOptions[*BlogPage]{
				Name:  "blog_page",
				Model: &BlogPage{},
			},
		)

		return nil
	}

	appconfig.Ready = func() error {

		pages.Register(&pages.PageDefinition{
			Prefetch: searches.Prefetch{
				SelectRelated:   []string{"User", "Thumbnail", "Document"},
				PrefetchRelated: []any{"BlogImageSet"},
			},
			ContentTypeDefinition: &contenttypes.ContentTypeDefinition{
				GetLabel:       trans.S("Blog Page"),
				GetDescription: trans.S("A blog page with a rich text editor."),
				ContentObject:  &BlogPage{},
				Aliases: []string{
					"github.com/Nigel2392/go-django/example/blogapp/core.BlogPage",
				},
			},
			AddPanels: func(r *http.Request, page pages.Page) []panels.Panel {
				return []panels.Panel{
					panels.TitlePanel(
						panels.FieldPanel("Title"),
					).WithOutputFields("Slug"),
					panels.RowPanel(
						panels.FieldPanel("UrlPath"),
						panels.FieldPanel("Slug"),
					),
					panels.LabeledRowPanel(
						trans.S("Media"),
						trans.S("Media files associated with this blog post."),
						panels.PanelGroup(
							panels.FieldPanel("Image"),
							panels.FieldPanel("User"),
							panels.FieldPanel("Document"),
						),
						panels.PanelGroup(
							&panels.AlertPanel{
								Type:  panels.ALERT_INFO,
								Label: trans.S("Cover Image"),
								HTML:  trans.S("<p>Choose a cover image for your blog post.</p>"),
							},
							panels.FieldPanel("Thumbnail"),
						),
					),
					panels.FieldPanel("Editor"),
					panels.FieldPanel("Content"),
					&admin.ModelFormPanel[*BlogImage, modelforms.ModelForm[*BlogImage]]{
						TargetType: &BlogImage{},
						FieldName:  "BlogImageSet",
						Classname:  "collapsible",
						// SubClassname: "collapsed",
						MinNum: 3,
						MaxNum: 9,
						// DisallowAdd: true,
						// DisallowRemove: true,
						Panels: []panels.Panel{
							panels.FieldPanel("Image"),
							panels.FieldPanel("Content"),
							//&admin.ModelFormPanel[*BlogPage, modelforms.ModelForm[*BlogPage]]{
							//	TargetType: &BlogPage{},
							//	FieldName:  "BlogPage",
							//	// SubClassname: "collapsed",
							//	MinNum: 1,
							//	MaxNum: 1,
							//	Panels: []panels.Panel{
							//		panels.FieldPanel("Title"),
							//		panels.FieldPanel("UrlPath"),
							//		panels.FieldPanel("Slug"),
							//		panels.FieldPanel("Thumbnail"),
							//	},
							//},
						},
					},
				}
			},
			EditPanels: func(r *http.Request, page pages.Page) []panels.Panel {
				return []panels.Panel{
					panels.TabbedPanel(
						panels.PanelTab(
							trans.S("Content"),
							panels.TitlePanel(
								panels.FieldPanel("Title"),
							).WithOutputFields("Slug"),
							panels.RowPanel(
								panels.FieldPanel("UrlPath"),
								panels.FieldPanel("Slug"),
							),
							panels.FieldPanel("Image"),
							panels.FieldPanel("Editor"),
							panels.FieldPanel("Content"),
							// admin.ModelPanel[*BlogImage, modelforms.ModelForm[*BlogImage]](
							// "BlogImageSet", &BlogImage{},
							// ),
							&admin.ModelFormPanel[*BlogImage, modelforms.ModelForm[*BlogImage]]{
								TargetType: &BlogImage{},
								FieldName:  "BlogImageSet",
								Classname:  "collapsible",
								// SubClassname: "collapsed",
								MinNum: 3,
								MaxNum: 9,
								// DisallowAdd: true,
								// DisallowRemove: true,
								Panels: []panels.Panel{
									panels.FieldPanel("Image"),
									panels.FieldPanel("Content"),
								},
							},
						),
						panels.PanelTab(
							trans.S("Media"),
							panels.LabeledPanelGroup(
								trans.S("Choosers"),
								trans.S("Choosers for media files"),
								panels.TabbedPanel(
									panels.PanelTab(
										trans.S("User"),
										panels.FieldPanel("User"),
									),
									panels.PanelTab(
										trans.S("Document"),
										panels.FieldPanel("Document"),
									),
									panels.PanelTab(
										trans.S("Thumbnail"),
										panels.PanelGroup(
											&panels.AlertPanel{
												Type:  panels.ALERT_INFO,
												Label: trans.S("Cover Image"),
												HTML:  trans.S("<p>Choose a cover image for your blog post.</p>"),
											},
											panels.FieldPanel("Thumbnail"),
										),
									),
								),
							),
						),
					),
					panels.FieldPanel("CreatedAt"),
					panels.FieldPanel("UpdatedAt"),
				}
			},
			ParentPageTypes: []string{
				"github.com/Nigel2392/go-django/examples/blogapp/blog.BlogPage",
			},
			//	ChildPageTypes: []string{
			//		"github.com/Nigel2392/go-django/examples/blogapp/blog.BlogPage",
			//	},
			//GetForID: func(ctx context.Context, ref *pages.PageNode, id int64) (pages.Page, error) {
			//	var row, err = queries.GetQuerySet(&BlogPage{}).Filter("PageID", id).First()
			//	if err != nil {
			//		return nil, errors.Wrapf(err, "failed to get blog page with ID %d", id)
			//	}
			//	*row.Object.PageNode = *ref
			//	return row.Object, nil
			//},
		})
		blog = appconfig
		return nil
	}

	return appconfig
}
