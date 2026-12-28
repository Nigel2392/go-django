package twofactor

import (
	"context"
	"time"

	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/queries/src/migrator"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/attrs/fattrs"
)

var (
	_ attrs.Definer          = (*TOTPDevice)(nil)
	_ migrator.IndexDefiner  = (*TOTPDevice)(nil)
	_ queries.ActsBeforeSave = (*TOTPDevice)(nil)
)

// TOTPDevice stores an encrypted TOTP authenticator secret and hashed recovery codes
// keyed by an opaque UserKey so it stays completely decoupled from any specific auth model.
type TOTPDevice struct {
	ID            int64
	UserKey       string
	Secret        string
	Confirmed     bool
	LastUsedStep  int64
	RecoveryCodes drivers.JSON[[]string]
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

var totpDeviceSchema = &fattrs.Schema[*TOTPDevice]{
	TableName: "twofactor_totp_devices",
	Make: func(s *fattrs.Setup[*TOTPDevice], m *TOTPDevice) {
		s.Field(&m.ID, fattrs.Config[*TOTPDevice, int64]{
			Primary:  true,
			ReadOnly: true,
			Column:   "id",
		})
		s.Field(&m.UserKey, fattrs.Config[*TOTPDevice, string]{
			Null:      false,
			Blank:     false,
			MaxLength: 255,
			Column:    "user_key",
		})
		s.Field(&m.Secret, fattrs.Config[*TOTPDevice, string]{
			Null:      false,
			Blank:     false,
			MaxLength: 512,
			Column:    "secret",
		})
		s.Field(&m.Confirmed, fattrs.Config[*TOTPDevice, bool]{
			Null:   false,
			Column: "confirmed",
		})
		s.Field(&m.LastUsedStep, fattrs.Config[*TOTPDevice, int64]{
			Null:   false,
			Column: "last_used_step",
		})
		s.Field(&m.RecoveryCodes, fattrs.Config[*TOTPDevice, drivers.JSON[[]string]]{
			Null:   true,
			Blank:  true,
			Column: "recovery_codes",
		})
		s.Field(&m.CreatedAt, fattrs.Config[*TOTPDevice, time.Time]{
			Null:     false,
			ReadOnly: true,
			Column:   "created_at",
		})
		s.Field(&m.UpdatedAt, fattrs.Config[*TOTPDevice, time.Time]{
			Null:     false,
			ReadOnly: true,
			Column:   "updated_at",
		})
	},
}

func (d *TOTPDevice) BeforeSave(_ context.Context) error {
	var now = time.Now().UTC()
	if d.CreatedAt.IsZero() {
		d.CreatedAt = now
	}
	d.UpdatedAt = now
	return nil
}

func (d *TOTPDevice) FieldDefs(ctx context.Context) attrs.Definitions {
	return totpDeviceSchema.Bind(ctx, d)
}

func (d *TOTPDevice) DatabaseIndexes(_ attrs.Definer) []migrator.Index {
	return []migrator.Index{
		{
			Identifier: "twofactor_totp_user_key_uidx",
			Fields:     []string{"UserKey"},
			Unique:     true,
		},
	}
}

// DeviceForUser returns the TOTPDevice for userKey, or (nil, nil) if none exists.
func DeviceForUser(ctx context.Context, userKey string) (*TOTPDevice, error) {
	var row, err = queries.GetQuerySet(&TOTPDevice{}).
		WithContext(ctx).
		Filter("UserKey", userKey).
		Get()
	if err != nil {
		if errors.Is(err, errors.NoRows) {
			return nil, nil
		}
		return nil, err
	}
	return row.Object, nil
}
