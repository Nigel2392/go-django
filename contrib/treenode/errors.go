package treenode

import "github.com/Nigel2392/go-django/queries/src/drivers/errors"

var (
	ErrInvalidPathConfig  = errors.ValueError.Wrap("invalid tree path configuration")
	ErrInvalidPathLength  = errors.ValueError.Wrap("invalid path length")
	ErrTooLittleAncestors = errors.ValueError.Wrap("too little ancestors provided")
	ErrTooManyAncestors   = errors.ValueError.Wrap("too many ancestors provided")
	ErrNodeIsRoot         = errors.ValueError.Wrap("node is root")
)
