package auditlogs

import (
	"context"
	"net/http"
	"reflect"

	"github.com/Nigel2392/go-django/contrib/auth/users"
	"github.com/Nigel2392/go-django/queries/src/models"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/contenttypes"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/utils/bedmaking"
	"github.com/Nigel2392/versatile/embedders"
)

type auditLogRegistry struct {
	// filters and handlers are maps of maps of slices to allow for multiple filters and handlers of the same type
	// to be registered
	// The first key is the type of the filter/handler
	// The second key is the content type of the object the filter/handler should be applied to
	filtersCtyp  map[string]map[string][]EntryFilter
	handlersCtyp map[string]map[string][]EntryHandler

	// filters and handlers are maps of slices to allow for multiple filters and handlers of the same type
	// these handlers do NOT have a content type associated with them
	filters  map[string][]EntryFilter
	handlers map[string][]EntryHandler

	// Definitions are used for formatting the message to users or performing any additional operations on the log entry
	// before it is shown to the user
	definitions map[string]Definition

	// functions by which to instantiate a new entry object with
	defaultEntry DBCreateLogEntry // new instance is built with [attrs.NewObject]
	newEntry     func(context.Context, logger.LogLevel, users.User, attrs.Definer) DBCreateLogEntry
	newObjEntry  map[reflect.Type]func(context.Context) DBCreateLogEntry
}

var ActionEmbedders = bedmaking.Make[func(*http.Request, Definition, LogEntry, *[]LogEntryAction)](bedmaking.Config{
	NameFormat: "%sLogEntryActions",
	Options: []embedders.Option{
		embedders.OnlyDirectEmbedders(true),
		embedders.Arg(false, reflect.TypeFor[*http.Request]()),
		embedders.Arg(false, reflect.TypeFor[Definition]()),
		embedders.Arg(false, reflect.TypeFor[LogEntry]()),
		embedders.Arg(false, reflect.TypeFor[*[]LogEntryAction]()),
	},
})

var TitleEmbedders = bedmaking.Make[func(*http.Request, Definition, LogEntry, *[]string)](bedmaking.Config{
	NameFormat: "%sLogEntryTitle",
	Options: []embedders.Option{
		embedders.OnlyDirectEmbedders(true),
		embedders.Arg(false, reflect.TypeFor[*http.Request]()),
		embedders.Arg(false, reflect.TypeFor[Definition]()),
		embedders.Arg(false, reflect.TypeFor[LogEntry]()),
		embedders.Arg(false, reflect.TypeFor[*[]string]()),
	},
})

var registry = &auditLogRegistry{
	filtersCtyp:  make(map[string]map[string][]EntryFilter),
	handlersCtyp: make(map[string]map[string][]EntryHandler),
	filters:      make(map[string][]EntryFilter),
	handlers:     make(map[string][]EntryHandler),
	definitions:  make(map[string]Definition),
	defaultEntry: &Entry{},
	newObjEntry:  make(map[reflect.Type]func(context.Context) DBCreateLogEntry),
}

func (r *auditLogRegistry) NewEntry(ctx context.Context, lvl logger.LogLevel, user users.User, forObject attrs.Definer) DBCreateLogEntry {
	rt := reflect.TypeOf(forObject)
	fn, ok := r.newObjEntry[rt]
	if ok {
		return fn(ctx)
	}

	if r.newEntry != nil {
		return r.newEntry(ctx, lvl, user, forObject)
	}

	return models.Setup(
		ctx, attrs.NewObject[DBCreateLogEntry](ctx, r.defaultEntry))
}

func RegisterFilter(filter EntryFilter) {
	var typ = filter.Type()
	if registry.filters[typ] == nil {
		registry.filters[typ] = make([]EntryFilter, 0)
	}
	registry.filters[typ] = append(registry.filters[typ], filter)
}

func RegisterHandler(handler EntryHandler) {
	var typ = handler.Type()
	if registry.handlers[typ] == nil {
		registry.handlers[typ] = make([]EntryHandler, 0)
	}
	registry.handlers[typ] = append(registry.handlers[typ], handler)
}

func RegisterFilterForObject(filter EntryFilter, contentType contenttypes.ContentType) {
	var typ = filter.Type()
	var pkgPath = contentType.PkgPath()
	var m map[string][]EntryFilter
	if registry.filtersCtyp[typ] == nil {
		m = make(map[string][]EntryFilter)
	} else {
		m = registry.filtersCtyp[typ]
	}

	if m[pkgPath] == nil {
		m[pkgPath] = make([]EntryFilter, 0)
	}

	m[pkgPath] = append(m[pkgPath], filter)
	registry.filtersCtyp[typ] = m
}

func RegisterDefaultEntry(model DBCreateLogEntry) {
	registry.defaultEntry = model
}

func RegisterDefaultEntryFunc(get func(context.Context, logger.LogLevel, users.User, attrs.Definer) DBCreateLogEntry) {
	registry.newEntry = get
}

func RegisterModelEntryFunc(model attrs.Definer, get func(context.Context) DBCreateLogEntry) {
	rt := reflect.TypeOf(model)
	registry.newObjEntry[rt] = get
}

func RegisterHandlerForObject(handler EntryHandler, contentType contenttypes.ContentType) {
	var typ = handler.Type()
	var pkgPath = contentType.PkgPath()
	var m map[string][]EntryHandler
	if registry.handlersCtyp[typ] == nil {
		m = make(map[string][]EntryHandler)
	} else {
		m = registry.handlersCtyp[typ]
	}

	if m[pkgPath] == nil {
		m[pkgPath] = make([]EntryHandler, 0)
	}

	m[pkgPath] = append(m[pkgPath], handler)
	registry.handlersCtyp[typ] = m
}

func RegisterDefinition(typ string, definition Definition) Definition {
	registry.definitions[typ] = definition
	return definition
}

func Define(r *http.Request, l LogEntry) *BoundDefinition {
	var typ = l.Type()
	var def, ok = registry.definitions[typ]
	if !ok {
		def = SimpleDefinition()
	}

	return &BoundDefinition{
		Request:    r,
		Definition: def,
		LogEntry:   l,
	}
}

func DefinitionForType(typ string) Definition {
	return registry.definitions[typ]
}
