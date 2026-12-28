package automations

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

func (c Cron) Describe() string {
	daily := c.day.any && c.month.any && c.weekday.any
	m, h := c.minute, c.hour
	if daily && h.any {
		switch {
		case m.any:
			return "Every minute"
		case m.every != 0:
			return fmt.Sprintf("Every %d minutes", m.every)
		case m.single():
			if m.values[0] == 0 {
				return "Every hour"
			}
			return fmt.Sprintf("Every hour at minute %d", m.values[0])
		}
	}
	if daily && m.single() && m.values[0] == 0 && h.every != 0 {
		return fmt.Sprintf("Every %d hours", h.every)
	}
	fallback := "Cron: " + c.source
	if !m.single() || !h.explicit() || len(h.values) > 4 {
		return fallback
	}
	var times []string
	for _, hour := range h.values {
		times = append(times, fmt.Sprintf("%02d:%02d", hour, m.values[0]))
	}
	when := list(times)
	switch {
	case daily:
		return "Every day at " + when
	case c.day.any && c.month.any && c.weekday.explicit():
		if slices.Equal(c.weekday.values, []int{1, 2, 3, 4, 5}) {
			return "Every weekday at " + when
		}
		var names []string
		for _, day := range c.weekday.values {
			names = append(names, time.Weekday(day).String()+"s")
		}
		return "At " + when + " on " + list(names)
	case c.day.single() && c.month.any && c.weekday.any:
		return "On the " + ordinal(c.day.values[0]) + " of every month at " + when
	case c.day.single() && c.month.single() && c.weekday.any:
		return fmt.Sprintf("Every year on %s %d at %s", time.Month(c.month.values[0]), c.day.values[0], when)
	}
	return fallback
}
func list(items []string) string {
	last := len(items) - 1
	if last == 0 {
		return items[0]
	}
	return strings.Join(items[:last], ", ") + " and " + items[last]
}
func ordinal(day int) string {
	suffix := map[int]string{1: "st", 2: "nd", 3: "rd"}[day%10]
	if suffix == "" || day >= 11 && day <= 13 {
		suffix = "th"
	}
	return fmt.Sprint(day, suffix)
}
