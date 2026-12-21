package q

import "github.com/Nigel2392/go-django/queries/src/expr"

var (
	CastString  = expr.CastString
	CastText    = expr.CastText
	CastInt     = expr.CastInt
	CastFloat   = expr.CastFloat
	CastBool    = expr.CastBool
	CastDate    = expr.CastDate
	CastTime    = expr.CastTime
	CastBytes   = expr.CastBytes
	CastDecimal = expr.CastDecimal
	CastJSON    = expr.CastJSON
	CastUUID    = expr.CastUUID
	CastNull    = expr.CastNull
	CastArray   = expr.CastArray
)

var (
	ErrCastTypeNotImplemented   = expr.ErrCastTypeNotImplemented
	ErrCastTypeNoColumnProvided = expr.ErrCastTypeNoColumnProvided
	ErrLookupNotFound           = expr.ErrLookupNotFound
	ErrTransformNotFound        = expr.ErrTransformNotFound
	ErrLookupArgsInvalid        = expr.ErrLookupArgsInvalid
)

var PARSER = expr.PARSER
