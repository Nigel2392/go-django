package q

import "github.com/Nigel2392/go-django/queries/src/expr"

const (
	O_EQ     = expr.EQ
	O_NE     = expr.NE
	O_GT     = expr.GT
	O_LT     = expr.LT
	O_GTE    = expr.GTE
	O_LTE    = expr.LTE
	O_IN     = expr.IN
	O_ADD    = expr.ADD
	O_SUB    = expr.SUB
	O_MUL    = expr.MUL
	O_DIV    = expr.DIV
	O_MOD    = expr.MOD
	O_BITAND = expr.BITAND
	O_BITOR  = expr.BITOR
	O_BITXOR = expr.BITXOR
	O_BITLSH = expr.BITLSH
	O_BITRSH = expr.BITRSH
	O_BITNOT = expr.BITNOT
)

const (
	OpAnd = expr.OpAnd
	OpOr  = expr.OpOr
)

const (
	TypeJoinLeft  = expr.TypeJoinLeft
	TypeJoinRight = expr.TypeJoinRight
	TypeJoinInner = expr.TypeJoinInner
	TypeJoinFull  = expr.TypeJoinFull
	TypeJoinCross = expr.TypeJoinCross
)

const (
	CastTypeUnknown = expr.CastTypeUnknown
	CastTypeString  = expr.CastTypeString
	CastTypeText    = expr.CastTypeText
	CastTypeInt     = expr.CastTypeInt
	CastTypeFloat   = expr.CastTypeFloat
	CastTypeBool    = expr.CastTypeBool
	CastTypeDate    = expr.CastTypeDate
	CastTypeTime    = expr.CastTypeTime
	CastTypeBytes   = expr.CastTypeBytes
	CastTypeDecimal = expr.CastTypeDecimal
	CastTypeJSON    = expr.CastTypeJSON
	CastTypeUUID    = expr.CastTypeUUID
	CastTypeNull    = expr.CastTypeNull
	CastTypeArray   = expr.CastTypeArray
)

const (
	EXACT       = expr.LOOKUP_EXACT
	NOT         = expr.LOOKUP_NOT
	GT          = expr.LOOKUP_GT
	LT          = expr.LOOKUP_LT
	GTE         = expr.LOOKUP_GTE
	LTE         = expr.LOOKUP_LTE
	BITAND      = expr.LOOKUP_BITAND
	BITOR       = expr.LOOKUP_BITOR
	BITXOR      = expr.LOOKUP_BITXOR
	BITLSH      = expr.LOOKUP_BITLSH
	BITRSH      = expr.LOOKUP_BITRSH
	BITNOT      = expr.LOOKUP_BITNOT
	IEXACT      = expr.LOOKUP_IEXACT
	CONTAINS    = expr.LOOKUP_CONTAINS
	ICONTANS    = expr.LOOKUP_ICONTANS
	STARTSWITH  = expr.LOOKUP_STARTSWITH
	ISTARTSWITH = expr.LOOKUP_ISTARTSWITH
	IENDSWITH   = expr.LOOKUP_IENDSWITH
	ENDSWITH    = expr.LOOKUP_ENDSWITH
	IN          = expr.LOOKUP_IN
	ISNULL      = expr.LOOKUP_ISNULL
	RANGE       = expr.LOOKUP_RANGE
)

const SELF_TABLE = expr.SELF_TABLE
