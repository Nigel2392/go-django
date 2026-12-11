package bedmaking

import (
	"fmt"
	"reflect"
	"strings"

	"github.com/Nigel2392/versatile/embedders"
)

func embedderNamesFunc(format func(typeName string) []string) func(reflect.Type) []string {
	return func(t reflect.Type) []string {
		var name = t.Name()
		if name == "" {
			return nil
		}

		if strings.ToUpper(string(name[0])) != string(name[0]) {
			return nil
		}

		var parts = strings.SplitN(name, "[", 2)
		if len(parts) > 1 {
			name = parts[0]
		}

		return format(name)
	}
}

type Config struct {
	NameFormat string
	Options    []embedders.Option
}

func Make[FN any](cfg Config) *embedders.MethodRegistry[FN] {
	opts := append(
		[]embedders.Option{embedders.NamesFunc(embedderNamesFunc(func(typeName string) []string {
			return []string{fmt.Sprintf(cfg.NameFormat, typeName)}
		}))},
		cfg.Options...,
	)

	return embedders.Registry[FN](opts...)
}
