package trans

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/biter777/countries"
)

const maxTagLength = 255

// Tag represents a locale combining an optional ISO 639 language code (e.g. "nl")
// and an optional ISO 3166-1 country code (e.g. countries.BE).
//
// Examples:
//   - Tag{Language: "nl", Country: countries.BE} -> "nl-BE"
//   - Tag{Country: countries.BE}                 -> "BE"
//   - Tag{Language: "nl"}                        -> "nl"
type Tag struct {
	Language string
	Country  countries.CountryCode
}

func FromCountry(c countries.CountryCode) Tag {
	return Tag{Country: c}
}

func NewTag(lang string, country countries.CountryCode) Tag {
	return Tag{
		Language: strings.ToLower(strings.TrimSpace(lang)),
		Country:  country,
	}
}

func (t Tag) WithCountry(c countries.CountryCode) Tag {
	t.Country = c
	return t
}

func (t Tag) WithLanguage(lang string) Tag {
	t.Language = strings.ToLower(strings.TrimSpace(lang))
	return t
}

func AllCountryTags() []Tag {
	all := countries.All()
	tags := make([]Tag, 0, len(all))
	for _, c := range all {
		if c.IsValid() {
			tags = append(tags, Tag{Country: c})
		}
	}
	return tags
}

func isASCIIAlpha(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')) {
			return false
		}
	}
	return true
}

func ParseTag(raw string) (Tag, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return Und, fmt.Errorf("invalid locale %q", raw)
	}

	normalized := strings.ReplaceAll(s, "_", "-")
	parts := strings.Split(normalized, "-")
	for _, p := range parts {
		if p == "" || !isASCIIAlpha(p) {
			return Und, fmt.Errorf("invalid locale %q", raw)
		}
	}

	switch len(parts) {
	case 1:
		p := parts[0]
		if strings.EqualFold(p, "und") {
			return Und, nil
		}
		if (len(p) == 2 || len(p) == 3) && p == strings.ToUpper(p) {
			if c := countries.ByName(p); c.IsValid() {
				return Tag{Country: c}, nil
			}
			return Und, fmt.Errorf("invalid locale %q: unknown country code", raw)
		}
		if len(p) >= 2 && len(p) <= 3 {
			return Tag{Language: strings.ToLower(p)}, nil
		}
		return Und, fmt.Errorf("invalid locale %q", raw)

	case 2:
		lang := strings.ToLower(parts[0])
		if lang == "und" {
			lang = ""
		} else if len(lang) < 2 || len(lang) > 3 {
			return Und, fmt.Errorf("invalid locale %q", raw)
		}

		reg := strings.ToUpper(parts[1])
		if len(reg) < 2 || len(reg) > 3 {
			return Und, fmt.Errorf("invalid locale %q", raw)
		}
		c := countries.ByName(reg)
		if !c.IsValid() {
			return Und, fmt.Errorf("invalid locale %q: unknown country %q", raw, parts[1])
		}
		return Tag{Language: lang, Country: c}, nil

	case 3:
		// Support <lang>-<script>-<region> (e.g. zh-Hant-TW) by extracting language and country.
		lang := strings.ToLower(parts[0])
		if lang == "und" {
			lang = ""
		} else if len(lang) < 2 || len(lang) > 3 {
			return Und, fmt.Errorf("invalid locale %q", raw)
		}
		reg := strings.ToUpper(parts[2])
		c := countries.ByName(reg)
		if len(reg) < 2 || len(reg) > 3 || !c.IsValid() {
			return Und, fmt.Errorf("invalid locale %q: unknown country %q", raw, parts[2])
		}
		return Tag{Language: lang, Country: c}, nil

	default:
		return Und, fmt.Errorf("invalid locale %q", raw)
	}
}

func MustParseTag(s string) Tag {
	t, err := ParseTag(s)
	if err != nil {
		panic(err)
	}
	return t
}

func (t Tag) DBType() string {
	return "STRING"
}

func (t Tag) IsZero() bool {
	return t.Language == "" && !t.Country.IsValid()
}

func (t Tag) String() string {
	hasLang := t.Language != ""
	hasCountry := t.Country.IsValid()
	switch {
	case hasLang && hasCountry:
		return t.Language + "-" + t.Country.Alpha2()
	case hasCountry:
		return t.Country.Alpha2()
	case hasLang:
		return t.Language
	default:
		return "und"
	}
}

func (t Tag) Checks() []string {
	s := t.String()
	checks := []string{s}
	if t.Language != "" && t.Language != s {
		checks = append(checks, t.Language)
	}
	if t.Country.IsValid() {
		a2 := t.Country.Alpha2()
		if a2 != "" && a2 != s {
			checks = append(checks, a2)
		}
		lower := strings.ToLower(a2)
		if lower != "" && lower != s && lower != t.Language {
			checks = append(checks, lower)
		}
	}
	return checks
}

func (t Tag) MarshalJSON() ([]byte, error) {
	return json.Marshal(t.String())
}

func (t *Tag) UnmarshalJSON(src []byte) error {
	var s string
	if err := json.Unmarshal(src, &s); err != nil {
		return err
	}
	parsed, err := ParseTag(s)
	if err != nil {
		return err
	}
	*t = parsed
	return nil
}

func (t Tag) Value() (driver.Value, error) {
	s := t.String()
	if len(s) > maxTagLength {
		return nil, fmt.Errorf("locale tag %q exceeds %d characters", s, maxTagLength)
	}
	return s, nil
}

func (t *Tag) Scan(src any) error {
	var value string
	switch s := src.(type) {
	case nil:
		return nil
	case string:
		value = s
	case []byte:
		value = string(s)
	default:
		return fmt.Errorf("%T is not of type string or []byte", src)
	}
	parsed, err := ParseTag(value)
	if err != nil {
		return err
	}
	*t = parsed
	return nil
}

func ParseAcceptLanguage(header string) ([]Tag, error) {
	header = strings.TrimSpace(header)
	if header == "" {
		return nil, nil
	}

	type weighted struct {
		tag Tag
		q   float64
	}

	var entries []weighted
	for _, part := range strings.Split(header, ",") {
		part = strings.TrimSpace(part)
		if part == "" || part == "*" {
			continue
		}
		segs := strings.Split(part, ";")
		rawTag := strings.TrimSpace(segs[0])
		if rawTag == "*" {
			continue
		}

		q := 1.0
		for _, param := range segs[1:] {
			param = strings.TrimSpace(param)
			if strings.HasPrefix(param, "q=") || strings.HasPrefix(param, "Q=") {
				v, err := strconv.ParseFloat(strings.TrimSpace(param[2:]), 64)
				if err != nil || v < 0 || v > 1 {
					return nil, fmt.Errorf("invalid quality value in Accept-Language %q", part)
				}
				q = v
			}
		}
		if q == 0 {
			continue
		}

		tag, err := ParseTag(rawTag)
		if err != nil {
			continue
		}
		entries = append(entries, weighted{tag: tag, q: q})
	}

	slices.SortStableFunc(entries, func(a, b weighted) int {
		if a.q > b.q {
			return -1
		}
		if a.q < b.q {
			return 1
		}
		return 0
	})

	out := make([]Tag, len(entries))
	for i, e := range entries {
		out[i] = e.tag
	}
	return out, nil
}

type TagMatcher struct {
	supported []Tag
}

func NewMatcher(supported []Tag) *TagMatcher {
	return &TagMatcher{supported: slices.Clone(supported)}
}

// Supported returns the canonical configured tag at index, or Und if out of range.
func (m *TagMatcher) Supported(index int) Tag {
	if index < 0 || index >= len(m.supported) {
		return Und
	}
	return m.supported[index]
}

func (m *TagMatcher) Match(preferred ...Tag) (Tag, int, bool) {
	if len(m.supported) == 0 {
		return Und, -1, false
	}

	// Pass 1: exact match
	for _, pref := range preferred {
		if pref.IsZero() {
			continue
		}
		for i, sup := range m.supported {
			if pref == sup {
				return sup, i, true
			}
		}
	}

	// Pass 2: same country (including case-insensitive country-only match, e.g. /be/ -> BE).
	// When a country-only supported tag (e.g. BE) matches a language+country request
	// (e.g. fr-BE or nl-BE), preserve the request's language on the returned tag so UI
	// translations use fr/nl while Supported(idx) still returns the single canonical BE locale.
	for _, pref := range preferred {
		if pref.IsZero() {
			continue
		}
		for i, sup := range m.supported {
			if pref.Country.IsValid() && sup.Country == pref.Country {
				if sup.Language == "" && pref.Language != "" {
					return Tag{Language: pref.Language, Country: sup.Country}, i, true
				}
				return sup, i, true
			}
			if sup.Language == "" && sup.Country.IsValid() &&
				strings.EqualFold(pref.String(), sup.Country.Alpha2()) {
				return sup, i, true
			}
		}
	}

	// Pass 3: same language
	for _, pref := range preferred {
		if pref.Language == "" {
			continue
		}
		for i, sup := range m.supported {
			if sup.Language == pref.Language {
				return sup, i, true
			}
		}
	}

	return m.supported[0], 0, false
}

func (m *TagMatcher) MatchStrings(preferred ...string) (Tag, int, bool) {
	var tags []Tag
	for _, s := range preferred {
		parsed, err := ParseAcceptLanguage(s)
		if err == nil {
			tags = append(tags, parsed...)
		}
	}
	return m.Match(tags...)
}
