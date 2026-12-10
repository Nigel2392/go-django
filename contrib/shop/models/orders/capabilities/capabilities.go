package capabilities

import (
	"context"
	"reflect"

	"github.com/Nigel2392/go-django/internal/strich"
	"github.com/Nigel2392/go-django/src/utils/djangoapps"
)

const APPVAR_SUPPLIER_CAPABILITIES_CHECKER = "APPVAR_SUPPLIER_CAPABILITIES_CHECKER"

type Capability string

type CapabilityBackend interface {
	Is(Capability, ...Capability) bool
	IsAny(Capability, ...Capability) bool
	StringOf(context.Context, Capability) string
	Needles(...Capability) []strich.Needle[Capability]
	Recompile([]strich.Needle[Capability]) Capability
	Decompile(Capability) []strich.Needle[Capability]
}

func (c Capability) HasCapability(needle Capability) bool {
	return CapabilityChecker().Is(c, needle)
}

type SupplierCapability interface {
	Capability() Capability
	Type() reflect.Type
}

func CapabilityChecker() CapabilityBackend {
	backend, ok := djangoapps.CONFIG.GetOK[CapabilityBackend](
		APPVAR_SUPPLIER_CAPABILITIES_CHECKER,
	)

	if !ok {
		backend = &strich.Checker[Capability]{
			Delimiter: ':',
			Display: strich.CheckerDisplay[Capability]{
				Delimiter: " | ",
				LabelFunc: func(ctx context.Context, c Capability) (string, bool) {
					cap, ok := capabilitiesRegistry.capabilitiesMap[c]
					if !ok {
						return "", false
					}

					return cap.Type().Name(), true
				},
			},
		}
	}

	return backend
}
