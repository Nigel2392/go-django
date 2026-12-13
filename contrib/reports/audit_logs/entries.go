package auditlogs

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/Nigel2392/go-django/contrib/auth/users"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/queries/src/models"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/attrs/fattrs"
	"github.com/Nigel2392/go-django/src/core/contenttypes"
	"github.com/Nigel2392/go-django/src/core/logger"
)

var (
	_ queries.ActsBeforeSave = (*Entry)(nil)
)

type LogEntry interface {
	attrs.Definer

	ID() uuid.UUID
	Type() string
	Level() logger.LogLevel
	Timestamp() time.Time
	User() users.User
	ObjectID() interface{}
	ContentType() contenttypes.ContentType
	Data() map[string]interface{}
}

type SettableLogEntry interface {
	LogEntry

	SetType(string)
	SetLevel(logger.LogLevel)
	SetTimestamp(time.Time)
	SetUser(users.User)
	SetObjectID(interface{})
	SetContentType(*contenttypes.BaseContentType[any])
	SetData(map[string]interface{})
}

type DBCreateLogEntry interface {
	SettableLogEntry
	Create(context.Context) error
}

type Entry struct {
	models.Model
	Id    drivers.UUID                         `db:"id" json:"id"`
	Typ   drivers.String                       `db:"type" json:"type"`
	Time  drivers.Timestamp                    `db:"timestamp" json:"timestamp"`
	Usr   users.User                           `db:"user" json:"user"`
	ObjID drivers.JSON[any]                    `db:"object_id" json:"object_id"`
	CType *contenttypes.BaseContentType[any]   `db:"content_type" json:"content_type"`
	Src   drivers.JSON[map[string]interface{}] `db:"data" json:"data"`
	Lvl   logger.LogLevel                      `db:"level" json:"level"`
}

func (l *Entry) OrderBy() []string {
	return []string{"-Timestamp"}
}

func (l *Entry) BeforeSave(ctx context.Context) error {
	if l.Id.IsZero() {
		l.Id = drivers.UUID(uuid.New())
	}

	if l.Time.IsZero() {
		l.Time = drivers.CurrentTimestamp()
	}

	if l.Typ == "" {
		return fmt.Errorf("log entry type cannot be empty")
	}

	return nil
}

func (l *Entry) String() string {
	var (
		id      = l.ID()
		typ     = l.Type()
		objId   = l.ObjectID()
		cTyp    = l.ContentType()
		srcData = l.Data()
	)

	switch {
	case objId != nil && srcData != nil:
		return fmt.Sprintf(
			"<LogEntry(%q): %s> %s(%v) %v",
			typ, id, cTyp.TypeName(), objId, srcData,
		)
	case objId != nil:
		return fmt.Sprintf(
			"<LogEntry(%q): %s> %s(%v)",
			typ, id, cTyp.TypeName(), objId,
		)
	case srcData != nil:
		return fmt.Sprintf(
			"<LogEntry(%q): %s> %s %v",
			typ, id, cTyp.TypeName(), srcData,
		)
	}

	return fmt.Sprintf(
		"<LogEntry(%q): %s> %s",
		typ, id, cTyp.TypeName(),
	)
}

func (l *Entry) ID() uuid.UUID {
	return uuid.UUID(l.Id)
}

func (l *Entry) Type() string {
	return string(l.Typ)
}

func (l *Entry) Level() logger.LogLevel {
	return l.Lvl
}

func (l *Entry) Timestamp() time.Time {
	return time.Time(l.Time)
}

func (l *Entry) User() users.User {
	return l.Usr
}

func (l *Entry) ObjectID() interface{} {
	return l.ObjID.Data
}

func (l *Entry) ContentType() contenttypes.ContentType {
	return l.CType
}

func (l *Entry) Data() map[string]interface{} {
	return l.Src.Data
}

func (l *Entry) SetType(typ string) {
	l.Typ = drivers.String(typ)
}

func (l *Entry) SetLevel(lvl logger.LogLevel) {
	l.Lvl = lvl
}

func (l *Entry) SetTimestamp(t time.Time) {
	l.Time = drivers.Timestamp(t)
}

func (l *Entry) SetUser(u users.User) {
	l.Usr = u
}

func (l *Entry) SetObjectID(id interface{}) {
	l.ObjID.Data = id
	l.ObjID.Null = id == nil
}

func (l *Entry) SetContentType(ctype *contenttypes.BaseContentType[any]) {
	l.CType = ctype
}

func (l *Entry) SetData(data map[string]interface{}) {
	l.Src.Data = data
	l.Src.Null = data == nil
}

func (l *Entry) Fields(obj attrs.Definer) []attrs.Field {
	return []attrs.Field{
		fattrs.Field(obj, "ID", &l.Id, func() fattrs.PtrFieldConfig[attrs.Definer, drivers.UUID] {
			return fattrs.PtrFieldConfig[attrs.Definer, drivers.UUID]{
				// NameOverride: "ID",
				Primary: true,
				Column:  "id",
				Null:    false,
			}
		}),
		fattrs.Field(obj, "Type", &l.Typ, func() fattrs.PtrFieldConfig[attrs.Definer, drivers.String] {
			return fattrs.PtrFieldConfig[attrs.Definer, drivers.String]{
				// NameOverride: "Type",
				Column:    "type",
				MaxLength: 255,
				Null:      false,
			}
		}),
		fattrs.Field(obj, "Level", &l.Lvl, func() fattrs.PtrFieldConfig[attrs.Definer, logger.LogLevel] {
			return fattrs.PtrFieldConfig[attrs.Definer, logger.LogLevel]{
				// NameOverride: "Level",
				Column: "level",
				Null:   false,
			}
		}),
		fattrs.Field(obj, "Timestamp", &l.Time, func() fattrs.PtrFieldConfig[attrs.Definer, drivers.Timestamp] {
			return fattrs.PtrFieldConfig[attrs.Definer, drivers.Timestamp]{
				// NameOverride: "Timestamp",
				Column: "timestamp",
				Null:   false,
			}
		}),
		fattrs.Field(obj, "User", &l.Usr, func() fattrs.PtrFieldConfig[attrs.Definer, users.User] {
			return fattrs.PtrFieldConfig[attrs.Definer, users.User]{
				// NameOverride: "User",
				Column: "user_id",
				Null:   true,
				RelForeignKey: attrs.RelatedDeferred(
					attrs.RelManyToOne,
					users.MODEL_KEY,
					"", nil,
				),
			}
		}),
		fattrs.Field(obj, "ObjectID", &l.ObjID, func() fattrs.PtrFieldConfig[attrs.Definer, drivers.JSON[any]] {
			return fattrs.PtrFieldConfig[attrs.Definer, drivers.JSON[any]]{
				// NameOverride: "ObjectID",
				Column: "object_id",
				Null:   true,
			}
		}),
		fattrs.Field(obj, "ContentType", &l.CType, func() fattrs.PtrFieldConfig[attrs.Definer, *contenttypes.BaseContentType[any]] {
			return fattrs.PtrFieldConfig[attrs.Definer, *contenttypes.BaseContentType[any]]{
				// NameOverride: "ContentType",
				Column: "content_type",
				Null:   true,
			}
		}),
		fattrs.Field(obj, "Data", &l.Src, func() fattrs.PtrFieldConfig[attrs.Definer, drivers.JSON[map[string]interface{}]] {
			return fattrs.PtrFieldConfig[attrs.Definer, drivers.JSON[map[string]interface{}]]{
				// NameOverride: "Data",
				Column: "data",
				Null:   true,
			}
		}),
	}
}

func (l *Entry) FieldDefs(ctx context.Context) attrs.Definitions {
	return l.Model.Define(ctx, l, l.Fields)
}
