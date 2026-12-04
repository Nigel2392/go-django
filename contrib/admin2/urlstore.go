package admin2

type RouteURLStore interface {
	StoreURLTypeForConstant(adminConstant, urlRouteName string)
	URLTypeForConstant(adminConstant string) (urlRouteName string, found bool)
}

var _ RouteURLStore = (*URLStore)(nil)

type URLStore struct {
	// map of route name to reverse url arg count
	urlNames map[string]string
}

func (u *URLStore) StoreURLTypeForConstant(adminConstant, urlRouteName string) {
	if u.urlNames == nil {
		u.urlNames = make(map[string]string)
	}
	u.urlNames[adminConstant] = urlRouteName
}

func (u *URLStore) URLTypeForConstant(adminConstant string) (urlRouteName string, found bool) {
	r, ok := u.urlNames[adminConstant]
	if !ok {
		return "", false
	}
	return r, true
}
