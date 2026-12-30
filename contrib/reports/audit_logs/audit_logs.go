package auditlogs

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/Nigel2392/go-django/contrib/auth/users"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/contenttypes"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/mux/v2/middleware/authentication"

	_ "unsafe"
)

var (
	ErrLogEntryNotFound = errors.New("log entry not found")
	ErrLogsNotReady     = errors.New("audit logs app not ready")

	LogUnknownTypes bool = true
)

type EntryFilter interface {
	Type() string
	EntryFilter(message LogEntry) bool
}

type EntryHandler interface {
	Type() string
	Handle(message DBCreateLogEntry) (DBCreateLogEntry, error)
}

type LogEntryAction interface {
	Icon() string
	Label() string
	URL() string
}

type Definition interface {
	TypeLabel(r *http.Request, typeName string) string
	GetLabel(r *http.Request, logEntry LogEntry) string
	FormatMessage(r *http.Request, logEntry LogEntry) any // string | template.HTML
	GetActions(r *http.Request, logEntry LogEntry) []LogEntryAction
}

func Log(ctx context.Context, entryType string, level logger.LogLevel, forObject attrs.Definer, data map[string]interface{}) (uuid.UUID, error) {

	if !Logs.IsReady() {
		return uuid.Nil, ErrLogsNotReady
	}

	if !LogUnknownTypes {
		if _, ok := registry.definitions[entryType]; !ok {
			err := fmt.Errorf(
				"no definition registered for log entry type %q, cannot log",
				entryType,
			)
			logger.Warn(ctx,

				err)
			return uuid.Nil, err
		}
	}

	var user, _ = authentication.UserFromContext(ctx).(users.User)
	if user != nil && !user.IsAuthenticated() {
		user = nil
	}

	//	var baseEntry = models.Setup(ctx, &Entry{
	//		Typ:  drivers.String(entryType),
	//		Lvl:  level,
	//		Time: drivers.CurrentTimestamp(),
	//		Src:  drivers.JSON[map[string]any]{Data: data},
	//		Usr:  user,
	//	})

	var (
		baseEntry      = registry.NewEntry(ctx, level, user, forObject)
		filtersForTyp  []EntryFilter
		handlersForTyp []EntryHandler
		err            error
		ok             bool
	)

	baseEntry.SetType(entryType)
	baseEntry.SetLevel(level)
	baseEntry.SetTimestamp(time.Now())
	baseEntry.SetUser(user)
	baseEntry.SetData(data)

	if forObject != nil {
		var (
			contentType = contenttypes.NewContentType[interface{}](forObject)
			pkgPath     = contentType.PkgPath()
			filtersMap  = registry.filtersCtyp[entryType]
			handlersMap = registry.handlersCtyp[entryType]
			defs        = attrs.Define(context.Background(), forObject)
			primary     = defs.Primary()
		)

		// baseEntry.Obj = forObject
		baseEntry.SetObjectID(primary.GetValue())
		baseEntry.SetContentType(contentType)

		filtersForTyp, ok = filtersMap[pkgPath]
		if !ok {
			filtersForTyp = make([]EntryFilter, 0)
		}

		handlersForTyp, ok = handlersMap[pkgPath]
		if !ok {
			handlersForTyp = make([]EntryHandler, 0)
		}

	} else {
		filtersForTyp = make([]EntryFilter, 0)
		handlersForTyp = make([]EntryHandler, 0)
	}

	filters, ok := registry.filters[entryType]
	if ok {
		filtersForTyp = append(filtersForTyp, filters...)
	}

	handlers, ok := registry.handlers[entryType]
	if ok {
		handlersForTyp = append(handlersForTyp, handlers...)
	}

	var entry DBCreateLogEntry = baseEntry
	if len(filtersForTyp) == 0 && len(handlersForTyp) == 0 {
		err = fmt.Errorf(
			"no filters or handlers registered for entry type %q",
			entryType,
		)

		logger.Warn(ctx,

			err)
		goto storeLogEntry
	}

	for _, filter := range filtersForTyp {
		if !filter.EntryFilter(entry) {
			logger.Warnf(ctx,

				"filter %q rejected log entry", filter.Type())
			return uuid.Nil, nil
		}
	}

	for _, handler := range handlersForTyp {
		if entry, err = handler.Handle(entry); err != nil {
			return uuid.Nil, err
		}
	}

storeLogEntry:
	logger.Logf(ctx,

		level, "Adding new %q entry to audit log", entryType,
	)

	if err = entry.Create(ctx); err != nil {
		logger.Errorf(ctx,

			"Error saving log entry: %v", err)
		return uuid.Nil, err
	}

	return entry.ID(), err
}
