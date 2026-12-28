package git

import (
	"errors"
	"regexp"
	"strconv"
	"time"
)

// instant is the text jiff, which the Rust server reads dates with, takes for a timestamp: the
// grammar of https://tc39.es/proposal-temporal/#sec-temporal-iso8601grammar with an offset.
var instant = func() *regexp.Regexp {
	const (
		fraction = `(?:[.,](\d{1,9}))?`
		clock    = `(\d\d)(?::(\d\d)(?::(\d\d)` + fraction + `)?|(\d\d)(?:(\d\d)` + fraction + `)?)?`
		zoneName = `[_.A-Za-z][-+_.0-9A-Za-z]*`
		zone     = `(?:\[!?(?:[-+](?:[01]\d|2[0-5])(?::?[0-5]\d)?|` + zoneName + `(?:/` + zoneName + `)*)\])?`
		note     = `(?:\[[_a-z][-_0-9a-z]*=[0-9A-Za-z]+(?:-[0-9A-Za-z]+)*\])*`
	)
	return regexp.MustCompile(`^(\d{4}|[-+]\d{6})(?:-(\d\d)-(\d\d)|(\d\d)(\d\d))[ Tt]` + clock +
		`(?:[Zz]|([-+])` + clock + `)` + zone + note + `$`)
}()

// The first and the last second a jiff Timestamp can hold.
const (
	firstInstant = -377705023201
	lastInstant  = 253402207200

	lastOffset = 25*3600 + 59*60 + 59
)

var errNotInstant = errors.New("it is not a date and time with an offset")

// unixMilli is the instant at names, in milliseconds since 1970, rounded towards it.
func unixMilli(at string) (int64, error) {
	m := instant.FindStringSubmatch(at)
	if m == nil || m[1] == "-000000" {
		return 0, errNotInstant
	}
	year, month, day := number(m[1]), number(m[2]+m[4]), number(m[3]+m[5])
	local, ok := readClock(m[6:13], 23)
	// A leap second counts as the one before it.
	local.second = min(local.second, 59)
	offset, offsetOK := readClock(m[14:21], 25)
	date := time.Date(year, time.Month(month), day, local.hour, local.minute, local.second, 0, time.UTC)
	if !ok || !offsetOK || offset.second > 59 || int(date.Month()) != month || date.Day() != day {
		return 0, errNotInstant
	}
	ahead := int64(offset.hour*3600 + offset.minute*60 + offset.second)
	if offset.nanos >= 500_000_000 {
		ahead++
	}
	if ahead > lastOffset {
		return 0, errNotInstant
	}
	if m[13] == "-" {
		ahead = -ahead
	}
	seconds := date.Unix() - ahead
	if seconds < firstInstant || seconds > lastInstant {
		return 0, errNotInstant
	}
	milli := seconds*1000 + int64(local.nanos/1_000_000)
	if milli < 0 && local.nanos%1_000_000 != 0 {
		milli++
	}
	return milli, nil
}

type clock struct{ hour, minute, second, nanos int }

func readClock(groups []string, lastHour int) (clock, bool) {
	fraction := (groups[3] + groups[6] + "000000000")[:9]
	read := clock{number(groups[0]), number(groups[1] + groups[4]), number(groups[2] + groups[5]), number(fraction)}
	return read, read.hour <= lastHour && read.minute <= 59 && read.second <= 60
}

// number reads digits that [instant] matched; no digits are zero.
func number(digits string) int {
	n, _ := strconv.Atoi(digits)
	return n
}
