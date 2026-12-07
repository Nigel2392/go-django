package translations

import (
	"database/sql/driver"
	"encoding/json"

	"github.com/Nigel2392/go-django/queries/src/drivers/dbtype"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/src/core/trans"
)

type LanguageTag trans.Tag

const maxLanguageTagLength = 255

func (LanguageTag) DBType() dbtype.Type {
	return dbtype.String
}

func (l LanguageTag) Tag() trans.Tag {
	return trans.Tag(l)
}

func (l LanguageTag) String() string {
	return trans.Tag(l).String()
}

func (l LanguageTag) MarshalJSON() ([]byte, error) {
	return json.Marshal(l.String())
}

func (l *LanguageTag) UnmarshalJSON(src []byte) error {
	var tag trans.Tag
	if err := json.Unmarshal(src, &tag); err != nil {
		return err
	}
	*l = LanguageTag(tag)
	return nil
}

func (l LanguageTag) Value() (driver.Value, error) {
	return trans.Tag(l).Value()
}

func (l *LanguageTag) Scan(src any) error {
	var value string
	switch s := src.(type) {
	case nil:
		return nil
	case string:
		value = s
	case []byte:
		value = string(s)
	default:
		return errors.TypeMismatch.Wrapf("%T is not of type string or []byte", src)
	}
	tag, err := trans.ParseTag(value)
	if err != nil {
		return err
	}
	*l = LanguageTag(tag)
	return nil
}
