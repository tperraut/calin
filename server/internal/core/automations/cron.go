package automations

import (
	"calin/internal/core"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

type field struct {
	values    []int
	star, any bool
	every     int
}

func (f field) has(n int) bool { return slices.Contains(f.values, n) }
func (f field) explicit() bool { return !f.any && f.every == 0 }
func (f field) single() bool   { return f.explicit() && len(f.values) == 1 }

type Cron struct {
	source                            string
	minute, hour, day, month, weekday field
}

type spec struct {
	name     string
	min, max int
	names    []string
}

var specs = []spec{
	{"minute", 0, 59, nil}, {"hour", 0, 23, nil}, {"day-of-month", 1, 31, nil},
	{"month", 1, 12, strings.Fields("jan feb mar apr may jun jul aug sep oct nov dec")},
	{"day-of-week", 0, 7, strings.Fields("sun mon tue wed thu fri sat")},
}
var aliases = map[string]string{"@hourly": "0 * * * *", "@daily": "0 0 * * *", "@weekly": "0 0 * * 0", "@monthly": "0 0 1 * *"}

func Parse(expr string) (Cron, error) {
	words := strings.Fields(expr)
	if len(words) == 0 {
		return Cron{}, errors.New("the expression is empty")
	}
	if len(words) == 1 && strings.HasPrefix(words[0], "@") {
		expanded, ok := aliases[core.LowerASCII(words[0])]
		if !ok {
			return Cron{}, fmt.Errorf("unknown alias `%s`; the supported aliases are @hourly, @daily, @weekly and @monthly", words[0])
		}
		words = strings.Fields(expanded)
	}
	if len(words) != 5 {
		return Cron{}, fmt.Errorf("expected five fields (minute, hour, day of month, month, day of week), found %d", len(words))
	}
	c := Cron{source: strings.Join(words, " ")}
	for i, f := range []*field{&c.minute, &c.hour, &c.day, &c.month, &c.weekday} {
		parsed, err := specs[i].parse(words[i])
		if err != nil {
			return Cron{}, fmt.Errorf("the %s field: %w", specs[i].name, err)
		}
		*f = parsed
	}
	if c.day.star || c.weekday.star {
		for _, m := range c.month.values {
			if time.Date(2000, time.Month(m+1), 0, 0, 0, 0, 0, time.UTC).Day() >= c.day.values[0] {
				return c, nil
			}
		}
		return Cron{}, errors.New("it never fires: no month has that day")
	}
	return c, nil
}

func number(s string) (int, error) {
	n, err := strconv.ParseUint(strings.TrimPrefix(s, "+"), 10, 32)
	return int(n), err
}

func (s spec) parse(src string) (field, error) {
	f := field{star: strings.HasPrefix(src, "*"), any: src == "*"}
	var allowed [60]bool
	for item := range strings.SplitSeq(src, ",") {
		if item == "" {
			return field{}, fmt.Errorf("`%s` has an empty item", src)
		}
		base, step, stepped := strings.Cut(item, "/")
		by := 1
		if stepped {
			n, err := number(step)
			if err != nil {
				return field{}, fmt.Errorf("the step of `%s` is not a number", item)
			}
			if most := s.max - s.min + 1; n == 0 || n > most {
				return field{}, fmt.Errorf("the step of `%s` must be between 1 and %d", item, most)
			}
			by = n
			if item == src && base == "*" {
				f.every = n
			}
		}
		start, end, err := s.span(base, stepped)
		if err != nil {
			return field{}, err
		}
		for i := start; i <= end; i += by {
			allowed[i] = true
		}
	}
	if s.max == 7 && allowed[7] {
		allowed[0], allowed[7] = true, false
	}
	for i, yes := range allowed {
		if yes {
			f.values = append(f.values, i)
		}
	}
	return f, nil
}

func (s spec) span(base string, stepped bool) (int, int, error) {
	if base == "*" {
		return s.min, s.max, nil
	}
	left, right, span := strings.Cut(base, "-")
	from, err := s.value(left)
	if err != nil {
		return 0, 0, err
	}
	to := from
	if span {
		to, err = s.value(right)
		if err == nil && from > to {
			err = fmt.Errorf("the range `%s` runs backwards", base)
		}
	} else if stepped {
		to = s.max
	}
	return from, to, err
}

func (s spec) value(word string) (int, error) {
	if i := slices.Index(s.names, core.LowerASCII(word)); i >= 0 {
		return i + s.min, nil
	}
	n, err := number(word)
	if err != nil {
		if len(s.names) > 0 {
			return 0, fmt.Errorf("`%s` is neither a number nor a name like `%s`", word, s.names[0])
		}
		return 0, fmt.Errorf("`%s` is not a number", word)
	}
	if n < s.min || n > s.max {
		return 0, fmt.Errorf("%d is out of range %d-%d", n, s.min, s.max)
	}
	return n, nil
}

func (c Cron) matches(date time.Time) bool {
	if !c.month.has(int(date.Month())) {
		return false
	}
	day, weekday := c.day.has(date.Day()), c.weekday.has(int(date.Weekday()))
	if c.day.star || c.weekday.star {
		return day && weekday
	}
	return day || weekday
}

// time.Date can choose either side of a transition. Try each offset in chronological
// order and keep the first instant within its own zone interval.
func instant(local time.Time, z *time.Location) (int64, bool) {
	for at := local.Add(-24 * time.Hour).In(z); !at.After(local.Add(24 * time.Hour)); {
		_, offset := at.Zone()
		candidate := local.Add(-time.Duration(offset) * time.Second)
		start, end := at.ZoneBounds()
		if (start.IsZero() || !candidate.Before(start)) && (end.IsZero() || candidate.Before(end)) {
			return candidate.UnixMilli(), core.ValidTimestamp(candidate.UnixMilli())
		}
		if end.IsZero() || !end.After(at) {
			break
		}
		at = end
	}
	return 0, false
}

func (c Cron) NextAfter(after int64, z *time.Location) (int64, bool) {
	if !core.ValidTimestamp(after) {
		return 0, false
	}
	date := core.LocalDate(z, after)
	for range 8 * 366 {
		if c.matches(date) {
			for _, h := range c.hour.values {
				for _, m := range c.minute.values {
					local := date.Add(time.Duration(h*60+m) * time.Minute)
					if ms, ok := instant(local, z); ok && ms > after {
						return ms, true
					}
				}
			}
		}
		date = date.AddDate(0, 0, 1)
	}
	return 0, false
}
func (c Cron) NextTimes(after int64, z *time.Location, count int) []int64 {
	times := make([]int64, 0, count)
	for range count {
		at, ok := c.NextAfter(after, z)
		if !ok {
			break
		}
		times = append(times, at)
		after = at
	}
	return times
}
