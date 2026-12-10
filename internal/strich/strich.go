package strich

import (
	"context"
	"strconv"
	"strings"

	"github.com/Nigel2392/go-django/src/core/trans"
)

type Check[CHECK ~string] interface {
	Is(haystack CHECK, needle ...CHECK) bool
	IsAny(haystack CHECK, needle ...CHECK) bool
	StringOf(ctx context.Context, haystack CHECK) string
}

type CheckerDisplay[CHECK ~string] struct {
	Delimiter     string
	StringOfCount bool
	NotFoundLabel func(context.Context, CHECK) string
	Labels        map[CHECK]func(context.Context) string
	LabelFunc     func(context.Context, CHECK) (string, bool)
}

type Checker[CHECK ~string] struct {
	// if delimiter is set, it is possible to use multiple flags.
	Delimiter rune
	Known     []Needle[CHECK]
	Display   CheckerDisplay[CHECK]
}

func notFoundLabel[CHECK ~string](ctx context.Context, _ CHECK) string {
	return trans.T(ctx, "Unknown")
}

type chkStringSection struct {
	cnt int
	val string
}

func (s Checker[CHECK]) labelForSection(ctx context.Context, section CHECK) (string, bool) {
	if s.Display.LabelFunc != nil {
		label, ok := s.Display.LabelFunc(ctx, section)
		if ok {
			return label, true
		}
	}

	t, ok := s.Display.Labels[section]
	if !ok {
		if s.Display.NotFoundLabel == nil {
			return notFoundLabel(ctx, section), false
		}

		return s.Display.NotFoundLabel(ctx, section), false
	}

	return t(ctx), true
}

func (s Checker[CHECK]) StringOf(ctx context.Context, haystack CHECK) string {
	if s.Delimiter == 0 {
		t, _ := s.labelForSection(ctx, haystack)
		return t
	}

	t, ok := s.labelForSection(ctx, haystack)
	if ok {
		return t
	}

	var (
		secStart   int
		delims     int
		sb         strings.Builder
		sections   []chkStringSection
		secIndexes = make(map[string]int)
	)

	for idx, char := range haystack {
		if char == s.Delimiter && secStart < len(haystack) {
			delims++

			var section = haystack[secStart:idx]
			var text, _ = s.labelForSection(ctx, section)
			if secIdx, ok := secIndexes[text]; ok {
				sections[secIdx].cnt++
				continue
			}

			secIndexes[text] = delims - 1
			sections = append(sections, chkStringSection{
				cnt: 1,
				val: text,
			})

			secStart = idx + 1
		}
	}

	if delims > 0 && secStart < len(haystack) {
		var section = haystack[secStart:]
		var text, _ = s.labelForSection(ctx, section)
		if idx, ok := secIndexes[text]; ok {
			sections[idx].cnt++
			goto buildString
		}

		sections = append(sections, chkStringSection{
			cnt: 1,
			val: text,
		})
	}

buildString:
	for idx, sec := range sections {

		if idx > 0 {
			sb.WriteString(s.Display.Delimiter)
		}

		sb.WriteString(sec.val)

		if s.Display.StringOfCount && sec.cnt > 1 {
			sb.WriteRune('[')
			sb.WriteString(strconv.Itoa(sec.cnt))
			sb.WriteRune(']')
		}
	}

	if secStart == 0 {
		if s.Display.NotFoundLabel == nil {
			sb.WriteString(notFoundLabel(ctx, haystack))
		} else {
			sb.WriteString(s.Display.NotFoundLabel(ctx, haystack))
		}
	}

	return sb.String()
}

type Needle[CHECK ~string] struct {
	Part  CHECK
	Label func(context.Context) string
}

func (s Checker[CHECK]) labelOfFunc(haystack CHECK) func(context.Context) string {
	return func(ctx context.Context) string {
		l, _ := s.labelForSection(ctx, haystack)
		return l
	}
}

func (s Checker[CHECK]) Needles(haystack ...CHECK) []Needle[CHECK] {
	var needles = make([]Needle[CHECK], 0, len(haystack))
	for _, needle := range haystack {
		if s.Delimiter == 0 {
			needles = append(needles, Needle[CHECK]{
				Part:  needle,
				Label: s.labelOfFunc(needle),
			})
			continue
		}

		parts := strings.Split((string)(needle), string(s.Delimiter))
		for _, part := range parts {
			needles = append(needles, Needle[CHECK]{
				Part:  CHECK(part),
				Label: s.labelOfFunc(needle),
			})
		}
	}
	return needles
}

func (s Checker[CHECK]) Recompile(needles []Needle[CHECK]) CHECK {
	var sb strings.Builder
	for i, needle := range needles {
		if i != 0 && s.Delimiter != 0 {
			sb.WriteRune(s.Delimiter)
		}
		sb.WriteString(string(needle.Part))
	}
	return CHECK(sb.String())
}

func (s Checker[CHECK]) Decompile(haystack CHECK) []Needle[CHECK] {
	if s.Delimiter == 0 {
		return []Needle[CHECK]{{Part: haystack, Label: s.labelOfFunc(haystack)}}
	}

	var split = strings.Split(
		string(haystack),
		string(s.Delimiter),
	)

	var needles = make([]Needle[CHECK], 0, len(split))
	for _, item := range split {
		needles = append(needles, Needle[CHECK]{
			Part:  CHECK(item),
			Label: s.labelOfFunc(CHECK(item)),
		})
	}

	return needles
}

func (s Checker[CHECK]) Is(haystack CHECK, needle ...CHECK) bool {
	f, _ := s.contains(haystack, needle)
	return f == len(needle)
}

func (s Checker[CHECK]) IsAny(haystack CHECK, needle ...CHECK) bool {
	f, _ := s.contains(haystack, needle)
	return f > 0 || len(needle) == 0
}

func (s Checker[CHECK]) contains(haystack CHECK, needle []CHECK) (found, delims int) {

	var needles = make(map[CHECK]struct{})
	for _, n := range needle {
		needles[n] = struct{}{}
	}

	if _, ok := needles[haystack]; ok {
		return 1, 0
	}

	if s.Delimiter == 0 {
		return 0, 0
	}

	var secStart int
	for idx, char := range haystack {
		if char == s.Delimiter && secStart < len(haystack) {
			delims++

			_, ok := needles[haystack[secStart:idx]]
			if ok {
				found++
			}

			secStart = idx + 1
		}
	}

	if delims > 0 && secStart < len(haystack) {
		_, ok := needles[haystack[secStart:]]
		if ok {
			found++
		}
	}

	return found, delims
}
