package shop

import (
	"flag"

	"github.com/Nigel2392/go-django/contrib/shop/models/categories"
	"github.com/Nigel2392/go-django/src/core/command"
)

var commandFixTree command.Command = &command.Cmd[any]{
	ID:   "fix-category-tree",
	Desc: "Fix the tree structure of pages",
	FlagFunc: func(m command.Manager, stored *any, f *flag.FlagSet) error {
		return nil
	},
	Execute: func(m command.Manager, stored any, args []string) error {

		// Fix the tree structure of the pages
		if err := categories.CategoryQueryset().Base().FixTree(); err != nil {
			return err
		}

		m.Log("Tree structure fixed successfully.")

		return nil
	},
}
