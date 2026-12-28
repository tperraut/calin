package automations

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func paris(t *testing.T) *time.Location {
	t.Helper()
	zone, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatal(err)
	}
	return zone
}

func parse(t *testing.T, expr string) Cron {
	t.Helper()
	c, err := Parse(expr)
	if err != nil {
		t.Fatalf("%q: %v", expr, err)
	}
	return c
}

func next(t *testing.T, expr string, zone *time.Location, after string, want ...string) {
	t.Helper()
	at, err := time.ParseInLocation("2006-01-02T15:04:05", after, zone)
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, ms := range parse(t, expr).NextTimes(at.UnixMilli(), zone, len(want)) {
		got = append(got, time.UnixMilli(ms).In(zone).Format("2006-01-02T15:04:05 -07"))
	}
	if !slices.Equal(got, want) {
		t.Errorf("%s after %s: %v, want %v", expr, after, got, want)
	}
}

func TestATimeInTheSpringGapIsSkippedThatDay(t *testing.T) {
	zone := paris(t)
	next(t, "30 2 * * *", zone, "2026-03-28T12:00:00", "2026-03-30T02:30:00 +02", "2026-03-31T02:30:00 +02", "2026-04-01T02:30:00 +02")
	next(t, "*/30 * * * *", zone, "2026-03-29T01:00:00", "2026-03-29T01:30:00 +01", "2026-03-29T03:00:00 +02", "2026-03-29T03:30:00 +02")
}

func TestATimeInTheAutumnFoldFiresOnce(t *testing.T) {
	zone := paris(t)
	next(t, "30 2 * * *", zone, "2026-10-24T12:00:00", "2026-10-25T02:30:00 +02", "2026-10-26T02:30:00 +01")
	next(t, "*/30 * * * *", zone, "2026-10-25T01:45:00", "2026-10-25T02:00:00 +02", "2026-10-25T02:30:00 +02", "2026-10-25T03:00:00 +01", "2026-10-25T03:30:00 +01")
	second := time.Date(2026, 10, 25, 1, 59, 0, 0, zone).Add(91 * time.Minute)
	at, ok := parse(t, "*/30 * * * *").NextAfter(second.UnixMilli(), zone)
	if !ok || time.UnixMilli(at).In(zone).Format("2006-01-02T15:04:05 -07") != "2026-10-25T03:00:00 +01" {
		t.Fatal(at)
	}
}

func TestInvalidExpressionsSayWhatIsWrong(t *testing.T) {
	for _, expr := range []string{"@daİly", "0 0 * * FRİ"} {
		if _, err := Parse(expr); err == nil {
			t.Errorf("accepted %q", expr)
		}
	}
	for _, row := range [][2]string{
		{"", "the expression is empty"},
		{"   ", "the expression is empty"},
		{"* * * *", "expected five fields"},
		{"* * * * * *", "found 6"},
		{"@yearly", "the supported aliases are @hourly, @daily, @weekly and @monthly"},
		{"@", "unknown alias `@`"},
		{"@daily *", "found 2"},
		{"60 * * * *", "the minute field: 60 is out of range 0-59"},
		{"* 24 * * *", "the hour field: 24 is out of range 0-23"},
		{"* * 0 * *", "the day-of-month field: 0 is out of range 1-31"},
		{"* * 32 * *", "the day-of-month field"},
		{"* * * 13 *", "the month field: 13 is out of range 1-12"},
		{"* * * * 8", "the day-of-week field: 8 is out of range 0-7"},
		{"5-1 * * * *", "the range `5-1` runs backwards"},
		{"*/0 * * * *", "the step of `*/0` must be between 1 and 60"},
		{"*/61 * * * *", "must be between 1 and 60"},
		{"*/x * * * *", "the step of `*/x` is not a number"},
		{"* * */32 * *", "the step of `*/32` must be between 1 and 31"},
		{"* * * */13 *", "the step of `*/13` must be between 1 and 12"},
		{"1,,2 * * * *", "has an empty item"},
		{"1, * * * *", "has an empty item"},
		{"a * * * *", "`a` is not a number"},
		{"-1 * * * *", "is not a number"},
		{"* * * foo *", "neither a number nor a name like `jan`"},
		{"* * * * mon-", "neither a number nor a name like `sun`"},
		{"* * * * L", "the day-of-week field"},
		{"* * ? * *", "the day-of-month field"},
		{"0 0 30 2 *", "it never fires"},
		{"0 0 31 4,6,9,11 *", "it never fires"},
	} {
		if _, err := Parse(row[0]); err == nil || !strings.Contains(err.Error(), row[1]) {
			t.Errorf("%q: %v", row[0], err)
		}
	}
	parse(t, "0 0 29 2 *")
	parse(t, "0 0 30 2 mon")
}
func TestFieldsTakeValuesRangesListsStepsAndNames(t *testing.T) {
	for _, row := range [][3]string{
		{"* * * * *", "2026-11-28T10:08:00", "2026-11-28T10:09:00"},
		{"*/15 * * * *", "2026-11-28T10:15:00", "2026-11-28T10:30:00"},
		{"5/20 * * * *", "2026-11-28T10:25:00", "2026-11-28T10:45:00"},
		{"10-20/5 * * * *", "2026-11-28T10:10:00", "2026-11-28T10:15:00"},
		{"*/60 * * * *", "2026-11-28T11:00:00", "2026-11-28T12:00:00"},
		{"0 0 */31 * *", "2026-12-01T00:00:00", "2027-01-01T00:00:00"},
		{"7-7 10 * * *", "2026-11-29T10:07:00", "2026-11-30T10:07:00"},
		{"0,30 9-11 * * *", "2026-11-28T10:30:00", "2026-11-28T11:00:00"},
		{"0 8 * * *", "2026-11-29T08:00:00", "2026-11-30T08:00:00"},
		{"0 8 * * 1-5", "2026-11-30T08:00:00", "2026-12-01T08:00:00"},
		{"0 8 * * MON-fri", "2026-11-30T08:00:00", "2026-12-01T08:00:00"},
		{"0 8 * * 7", "2026-11-29T08:00:00", "2026-12-06T08:00:00"},
		{"0 8 * * 5-7", "2026-11-29T08:00:00", "2026-12-04T08:00:00"},
		{"0 0 1 * *", "2026-12-01T00:00:00", "2027-01-01T00:00:00"},
		{"0 0 1 jan,Jul *", "2027-01-01T00:00:00", "2027-07-01T00:00:00"},
		{"0 12 * 2 *", "2027-02-01T12:00:00", "2027-02-02T12:00:00"},
		{"0 0 29 2 *", "2028-02-29T00:00:00", "2032-02-29T00:00:00"},
		{"59 23 31 * *", "2026-12-31T23:59:00", "2027-01-31T23:59:00"},
		{"0 9 1 * fri", "2026-12-01T09:00:00", "2026-12-04T09:00:00"},
		{"0 9 */2 * mon", "2026-12-07T09:00:00", "2026-12-21T09:00:00"},
		{"0 0 13 * *", "2026-12-13T00:00:00", "2027-01-13T00:00:00"},
	} {
		next(t, row[0], time.UTC, "2026-11-28T10:07:30", row[1]+" +00", row[2]+" +00")
	}
}
func TestExpressionsArePutInWordsForCommonShapes(t *testing.T) {
	for _, row := range [][2]string{
		{"* * * * *", "Every minute"},
		{"*/15 * * * *", "Every 15 minutes"},
		{"0 * * * *", "Every hour"},
		{"20 * * * *", "Every hour at minute 20"},
		{"0 */2 * * *", "Every 2 hours"},
		{"0 8 * * *", "Every day at 08:00"},
		{"0   8  *  *  *", "Every day at 08:00"},
		{"30 9,17 * * *", "Every day at 09:30 and 17:30"},
		{"0 0,4,8,12 * * *", "Every day at 00:00, 04:00, 08:00 and 12:00"},
		{"0 8 * * 1-5", "Every weekday at 08:00"},
		{"0 8 * * mon-fri", "Every weekday at 08:00"},
		{"30 9 * * 1", "At 09:30 on Mondays"},
		{"30 9 * * MON", "At 09:30 on Mondays"},
		{"0 18 * * 1,3,5", "At 18:00 on Mondays, Wednesdays and Fridays"},
		{"0 10 * * 0,6", "At 10:00 on Sundays and Saturdays"},
		{"0 10 * * 7", "At 10:00 on Sundays"},
		{"0 0 1 * *", "On the 1st of every month at 00:00"},
		{"15 6 2 * *", "On the 2nd of every month at 06:15"},
		{"0 6 3 * *", "On the 3rd of every month at 06:00"},
		{"0 6 11 * *", "On the 11th of every month at 06:00"},
		{"0 6 22 * *", "On the 22nd of every month at 06:00"},
		{"0 6 31 * *", "On the 31st of every month at 06:00"},
		{"0 0 1 1 *", "Every year on January 1 at 00:00"},
		{"0 8 * 1-6 *", "Cron: 0 8 * 1-6 *"},
		{"*/5 9-17 * * 1-5", "Cron: */5 9-17 * * 1-5"},
		{"0 8 1 * 1", "Cron: 0 8 1 * 1"},
		{"0 0 1,15 1 *", "Cron: 0 0 1,15 1 *"},
		{"0 0 1 1,7 *", "Cron: 0 0 1 1,7 *"},
		{"0 0,4,8,12,16 * * *", "Cron: 0 0,4,8,12,16 * * *"},
		{"5,10 8 * * *", "Cron: 5,10 8 * * *"},
		{"0 8 */2 * *", "Cron: 0 8 */2 * *"},
		{"0   8 */2 * *", "Cron: 0 8 */2 * *"},
		{"*/7 * * * 1", "Cron: */7 * * * 1"},
	} {
		if got := parse(t, row[0]).Describe(); got != row[1] {
			t.Errorf("%s: %s", row[0], got)
		}
	}
}
func TestTheNextTimeIsStrictlyAfterAndInLocalTime(t *testing.T) {
	z := time.FixedZone("Tokyo", 9*3600)
	next(t, "0 8 * * *", z, "2026-11-28T08:00:00", "2026-11-29T08:00:00 +09")
	next(t, "0 8 * * *", z, "2026-11-28T07:59:59.999", "2026-11-28T08:00:00 +09")
	at, ok := parse(t, "0 8 * * *").NextAfter(time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC).UnixMilli(), z)
	if !ok || time.UnixMilli(at).UTC().Format(time.RFC3339) != "2026-11-28T23:00:00Z" {
		t.Error(at)
	}
}
func TestAnExpressionThatOnlyFiresYearsApartIsFound(t *testing.T) {
	next(t, "0 0 */29 2 mon", time.UTC, "2026-01-01T00:00:00", "2027-02-01T00:00:00 +00")
	next(t, "0 0 29 2 *", time.UTC, "2028-03-01T00:00:00", "2032-02-29T00:00:00 +00")
}
func TestAliasesBehaveLikeTheirExpressions(t *testing.T) {
	zone := paris(t)
	for _, r := range [][3]string{
		{"@hourly", "0 * * * *", "Every hour"}, {"@daily", "0 0 * * *", "Every day at 00:00"}, {"@weekly", "0 0 * * 0", "At 00:00 on Sundays"}, {"@monthly", "0 0 1 * *", "On the 1st of every month at 00:00"},
	} {
		a, e := parse(t, r[0]), parse(t, r[1])
		at := time.Date(2026, 3, 1, 12, 30, 0, 0, zone).UnixMilli()
		if a.Describe() != r[2] || a.Describe() != e.Describe() || !slices.Equal(a.NextTimes(at, zone, 40), e.NextTimes(at, zone, 40)) {
			t.Error(r)
		}
	}
	parse(t, "  @Daily ")
}
