package treenode

import (
	"github.com/Nigel2392/go-django/contrib/admin"
	"github.com/Nigel2392/go-django/contrib/chooser"

	_ "unsafe"
)

//go:linkname _configureAdminChooser github.com/Nigel2392/go-django/contrib/admin.configureAdminChooser
func _configureAdminChooser(c chooser.Chooser, boundAdmin *admin.Admin, boundModel admin.Model)
