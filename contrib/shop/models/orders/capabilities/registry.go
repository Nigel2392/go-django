package capabilities

import (
	"context"
	"fmt"
	"reflect"

	"github.com/Nigel2392/go-django/internal/strich"
)

type SupplierCapabilityImpl[T any] struct {
	InternalName string
}

func (s SupplierCapabilityImpl[T]) Capability() Capability {
	return Capability(s.InternalName)
}

func (s SupplierCapabilityImpl[T]) Type() reflect.Type {
	return reflect.TypeFor[T]()
}

var capabilitiesRegistry = new(supplierCapabilityRegistry{
	capabilities:    make([]SupplierCapability, 0),
	capabilitiesMap: make(map[Capability]SupplierCapability),
})

func RegisterCapability(c SupplierCapability) {
	capabilitiesRegistry.register(c)
}

func CapabilitiesOf(capabilityString Capability) Capabilities {
	return capabilitiesRegistry.capabilitiesOf(capabilityString)
}

func ObjectCapabilities(obj any) Capabilities {
	return capabilitiesRegistry.capabilitiesOfObject(obj)
}

func RegisteredCapabilities() Capabilities {
	capabilities := new(capabilities{
		capabilities: make([]SupplierCapability, 0, len(capabilitiesRegistry.capabilities)),
		contains:     make(map[Capability]struct{}),
	})

	for _, needle := range capabilitiesRegistry.capabilities {
		capabilities.capabilities = append(
			capabilities.capabilities,
			needle,
		)

		capabilities.contains[needle.Capability()] = struct{}{}
	}

	return capabilities

}

type Capabilities interface {
	AsList() []SupplierCapability
	Lookup(Capability) bool
	String() string
	CapabilityString() Capability
}

type capabilities struct {
	orig         Capability
	capabilities []SupplierCapability
	contains     map[Capability]struct{}
}

func (c *capabilities) CapabilityString() Capability {
	return c.orig
}

func (c *capabilities) AsList() []SupplierCapability {
	return c.capabilities
}

func (c *capabilities) Lookup(capability Capability) bool {
	_, ok := c.contains[capability]
	return ok
}

func (c *capabilities) String() string {
	return CapabilityChecker().StringOf(context.Background(), c.orig)
}

type supplierCapabilityRegistry struct {
	capabilities    []SupplierCapability
	capabilitiesMap map[Capability]SupplierCapability
}

func (s *supplierCapabilityRegistry) register(capability SupplierCapability) {
	old, ok := s.capabilitiesMap[capability.Capability()]
	if ok {
		panic(fmt.Errorf(
			"capability %q is already registered for type %s",
			capability.Capability(), old.Type(),
		))
	}

	s.capabilities = append(s.capabilities, capability)
	s.capabilitiesMap[capability.Capability()] = capability
}

func (s *supplierCapabilityRegistry) capabilitiesOfObject(obj any) Capabilities {
	objectType := reflect.TypeOf(obj)
	checker := CapabilityChecker()
	needles := make([]strich.Needle[Capability], 0)
	capabilities := new(capabilities{
		capabilities: make([]SupplierCapability, 0),
		contains:     make(map[Capability]struct{}),
	})

	for _, capability := range s.capabilities {
		if objectType.AssignableTo(capability.Type()) {
			capabilityName := capability.Capability()

			// add to capabilities list
			capabilities.capabilities = append(
				capabilities.capabilities,
				capability,
			)

			// ensure capability lookup works
			capabilities.contains[capabilityName] = struct{}{}

			// ensure we can build the string of capabilities
			needles = append(needles, strich.Needle[Capability]{
				Part: capabilityName,
			})
		}
	}

	capabilities.orig = checker.Recompile(needles)

	return capabilities
}

func (s *supplierCapabilityRegistry) capabilitiesOf(capabilityString Capability) Capabilities {
	checker := CapabilityChecker()
	needles := checker.Decompile(capabilityString)
	capabilities := new(capabilities{
		orig:         capabilityString,
		capabilities: make([]SupplierCapability, 0, len(needles)),
		contains:     make(map[Capability]struct{}),
	})

	for _, needle := range needles {
		capability, ok := s.capabilitiesMap[needle.Part]
		if !ok {
			continue
		}

		capabilities.capabilities = append(
			capabilities.capabilities,
			capability,
		)

		capabilities.contains[capability.Capability()] = struct{}{}
	}

	return capabilities
}
