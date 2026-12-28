package store

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"time"

	"calin/internal/core"
	"calin/internal/proto"
)

const (
	dayMS          = 24 * 60 * 60 * 1000
	defaultRangeMS = 30 * dayMS
	// maxRangeMS is the longest range there is, unless it starts at 0 ("all"); a longer one is cut
	// at its start.
	maxRangeMS = 366 * dayMS
	// Up to maxDailyMS a point of the series is a day, up to maxWeeklyMS a week, beyond a month.
	maxDailyMS  = 92 * dayMS
	maxWeeklyMS = 400 * dayMS

	maxSessionRows = 200
	// topGroups is how many groups the chart names; the rest is one "Other".
	topGroups = 6

	noRepo       = "No repo"
	noRole       = "No role"
	unknownModel = "Unknown model"
	// none is the filter value for no repo, no role or no model.
	none     = "~"
	otherKey = "~other"
	// allKey is the one group of a series by day.
	allKey = "all"
)

// UsageFilter says which usage to keep. Values of one list are alternatives, the lists are all
// required. An empty list keeps everything, and "~" stands for none.
type UsageFilter struct {
	Repos, Runners, Models, Roles []string
}

// FilterValues are the values of a comma-separated query parameter.
func FilterValues(list string) []string {
	var values []string
	for value := range strings.SplitSeq(list, ",") {
		if value = strings.TrimSpace(value); value != "" {
			values = append(values, value)
		}
	}
	return values
}

func (f *UsageFilter) keeps(s *spending) bool {
	one := func(wanted []string, value string) bool {
		return len(wanted) == 0 || slices.Contains(wanted, value) || value == "" && slices.Contains(wanted, none)
	}
	return one(f.Repos, s.repo) && one(f.Runners, s.runner) && one(f.Models, s.modelKey()) && one(f.Roles, s.role)
}

// UsageQuery says what to add up.
type UsageQuery struct {
	// From is included and To is not, in Unix milliseconds. From 0 means since the first record.
	From, To int64
	By       proto.UsageBy
	// Zone is where days begin and end.
	Zone   *time.Location
	Filter UsageFilter
}

// ResolveRange is the range a request asks for, after the defaults (the last 30 days up to now)
// and the clamping (at most 366 days, cut at the start; from 0 is "all" and is not cut).
func ResolveRange(from, to *int64, now int64) (start, end int64, err error) {
	// The end is exclusive: by default it is just after now, so what was reported this very
	// millisecond is in "the last 30 days".
	end = now + 1
	if to != nil {
		end = *to
	}
	start = end - defaultRangeMS
	if from != nil {
		start = *from
	}
	switch {
	case start < 0 || end < 0:
		return 0, 0, &core.Error{Kind: core.Invalid, Message: "from and to are Unix milliseconds and cannot be negative"}
	case start == 0 && end > 0:
		return 0, end, nil
	case start >= end:
		return 0, 0, &core.Error{Kind: core.Invalid, Message: "from must be before to"}
	}
	return max(start, end-maxRangeMS), end, nil
}

// spending is one row of usage that added something.
type spending struct {
	ts                       int64
	sessionID, agentID, root string
	runner                   string
	model                    *string
	// role is the lead's, empty for none; repo is the session's primary repo, empty for none.
	role, repo            string
	costUSD               float64
	tokensIn, tokensOut   uint64
	cacheRead, cacheWrite *uint64
}

func (s *spending) modelKey() string {
	if s.model == nil {
		return ""
	}
	return *s.model
}

// key is what a breakdown groups the row under.
func (s *spending) key(by proto.UsageBy) string {
	switch by {
	case proto.UsageByDay:
		return allKey
	case proto.UsageBySession:
		return s.root
	case proto.UsageByRepo:
		return s.repo
	case proto.UsageByRunner:
		return s.runner
	case proto.UsageByModel:
		return s.modelKey()
	case proto.UsageByRole:
		return s.role
	}
	return allKey
}

func totalsOf(rows []*spending) proto.UsageTotals {
	var totals proto.UsageTotals
	roots := make(map[string]bool)
	for _, s := range rows {
		totals.CostUSD += s.costUSD
		totals.TokensIn += s.tokensIn
		totals.TokensOut += s.tokensOut
		roots[s.root] = true
	}
	totals.Sessions = uint32(len(roots))
	return totals
}

type usageGroup struct {
	key  string
	rows []*spending
}

// groupBy splits the rows by key, in the order the keys first appear.
func groupBy(rows []*spending, key func(*spending) string) []usageGroup {
	var groups []usageGroup
	at := make(map[string]int)
	for _, s := range rows {
		k := key(s)
		i, found := at[k]
		if !found {
			i = len(groups)
			at[k] = i
			groups = append(groups, usageGroup{key: k})
		}
		groups[i].rows = append(groups[i].rows, s)
	}
	return groups
}

// byCost puts the most expensive first, then the most tokens.
func byCost(a, b *proto.UsageTotals) int {
	return cmp.Or(cmp.Compare(b.CostUSD, a.CostUSD), cmp.Compare(b.TokensIn+b.TokensOut, a.TokensIn+a.TokensOut))
}

type namedRepo struct{ id, name string }

// usageReader reads usage with the names its labels need.
type usageReader struct {
	db *database
	// primaries holds each session's primary repo.
	primaries map[string]namedRepo
	repoNames map[string]string
}

func newUsageReader(db *database) (*usageReader, error) {
	u := &usageReader{db, make(map[string]namedRepo), make(map[string]string)}
	// Oldest last, so the first primary repo a session had is the one kept.
	err := db.query(`SELECT session_id, repo_id, name FROM session_repos WHERE is_primary = 1 
         ORDER BY attached_seq DESC`, func(r *row) bool {
		u.primaries[r.text(0)] = namedRepo{r.text(1), r.text(2)}
		return true
	})
	for _, repo := range u.primaries {
		u.repoNames[repo.id] = repo.name
	}
	return u, err
}

// label is the text for a group of a breakdown.
func (u *usageReader) label(by proto.UsageBy, key string) (string, error) {
	switch by {
	case proto.UsageBySession:
		title, err := u.title(key)
		if title == nil {
			return key, err
		}
		return *title, err
	case proto.UsageByRepo:
		if name, ok := u.repoNames[key]; ok {
			return name, nil
		}
		return cmp.Or(key, noRepo), nil
	case proto.UsageByModel:
		return cmp.Or(key, unknownModel), nil
	case proto.UsageByRole:
		return cmp.Or(key, noRole), nil
	case proto.UsageByDay, proto.UsageByRunner:
	}
	return key, nil
}

func (u *usageReader) title(sessionID string) (*string, error) {
	return u.db.queryText("SELECT title FROM sessions WHERE id = ?1", text(sessionID))
}

// spent lists the usage of the range that added something.
func (u *usageReader) spent(from, to int64) ([]*spending, error) {
	var rows []*spending
	err := u.db.query(`SELECT u.ts, u.session_id, u.agent_id, s.root_session_id, u.runner, u.model, 
         COALESCE(s.role, ''), COALESCE(u.display_cost, 0.0), u.tokens_in, u.tokens_out, u.cache_read, u.cache_write 
         FROM display_usage u JOIN sessions s ON s.id = u.session_id 
         WHERE u.ts >= ?1 AND u.ts < ?2 ORDER BY u.ts, u.session_id, u.seq`, func(r *row) bool {
		s := &spending{
			ts: r.integer(0), sessionID: r.text(1), agentID: r.text(2), root: r.text(3),
			runner: r.text(4), model: r.optionalText(5), role: r.text(6), costUSD: r.double(7),
			tokensIn: uint64(max(r.integer(8), 0)), tokensOut: uint64(max(r.integer(9), 0)),
			cacheRead: r.optionalUnsigned(10), cacheWrite: r.optionalUnsigned(11),
		}
		if s.costUSD > 0 || s.tokensIn > 0 || s.tokensOut > 0 {
			s.repo = u.primaries[s.sessionID].id
			rows = append(rows, s)
		}
		return true
	}, integer(from), integer(to))
	return rows, err
}

// appliedRange makes "since the first record" concrete.
func (u *usageReader) appliedRange(query *UsageQuery) (from, to int64, err error) {
	if query.From != 0 {
		return query.From, query.To, nil
	}
	from = max(query.To-dayMS, 0)
	_, err = u.db.queryOne("SELECT MIN(ts) FROM usage", func(r *row) {
		if first := r.optionalInteger(0); first != nil {
			from = min(*first, query.To-1)
		}
	})
	return from, query.To, err
}

func readUsage(db *database, query *UsageQuery) (*proto.Usage, error) {
	u, err := newUsageReader(db)
	if err != nil {
		return nil, err
	}
	from, to, err := u.appliedRange(query)
	if err != nil {
		return nil, err
	}
	spent, err := u.spent(from, to)
	if err != nil {
		return nil, err
	}
	report := &proto.Usage{From: from, To: to, By: query.By}
	if report.Options, err = u.options(spent); err != nil {
		return nil, err
	}
	filtered := func(rows []*spending) []*spending {
		return slices.DeleteFunc(rows, func(s *spending) bool { return !query.Filter.keeps(s) })
	}
	spent = filtered(spent)
	report.Totals = totalsOf(spent)

	groups := rankedGroups(spent, query.By)
	days := newCalendar(query.Zone, from, to)
	if query.By == proto.UsageByDay {
		report.Rows = days.rows(spent)
	} else {
		report.Rows = groups[:min(len(groups), maxSessionRows)]
		for i := range report.Rows {
			if report.Rows[i].Label, err = u.label(query.By, report.Rows[i].Key); err != nil {
				return nil, err
			}
		}
	}
	report.Series = days.series(spent, query.By, groups)

	report.Analytics = new(proto.UsageAnalytics)
	// "All" has no period before it to compare with.
	if query.From != 0 {
		before := max(from-(to-from), 0)
		earlier, err := u.spent(before, from)
		if err != nil {
			return nil, err
		}
		earlier = filtered(earlier)
		report.Previous = new(totalsOf(earlier))
		metrics, _, err := analyse(db, earlier, before, from)
		if err != nil {
			return nil, err
		}
		report.Analytics.Previous = &metrics
	}
	report.Analytics.Current, report.Analytics.Tasks, err = analyse(db, spent, from, to)
	return report, err
}

// rankedGroups is one row per key, the most expensive first, labelled with the key.
func rankedGroups(spent []*spending, by proto.UsageBy) []proto.UsageRow {
	groups := groupBy(spent, func(s *spending) string { return s.key(by) })
	rows := make([]proto.UsageRow, len(groups))
	for i, group := range groups {
		rows[i] = proto.UsageRow{Key: group.key, Label: group.key, Totals: totalsOf(group.rows)}
	}
	slices.SortFunc(rows, func(a, b proto.UsageRow) int {
		return cmp.Or(byCost(&a.Totals, &b.Totals), strings.Compare(a.Key, b.Key))
	})
	return rows
}

// options are the values each filter can take in the range, whatever the filters: "none" last, the
// rest by name.
func (u *usageReader) options(spent []*spending) (*proto.UsageOptions, error) {
	var options proto.UsageOptions
	for _, list := range []struct {
		by   proto.UsageBy
		into *[]proto.UsageOption
	}{
		{proto.UsageByRepo, &options.Repos}, {proto.UsageByRunner, &options.Runners},
		{proto.UsageByModel, &options.Models}, {proto.UsageByRole, &options.Roles},
	} {
		keys := make(map[string]bool)
		for _, s := range spent {
			keys[s.key(list.by)] = true
		}
		for _, key := range slices.Sorted(maps.Keys(keys)) {
			label, err := u.label(list.by, key)
			if err != nil {
				return nil, err
			}
			*list.into = append(*list.into, proto.UsageOption{Value: cmp.Or(key, none), Label: label})
		}
		slices.SortStableFunc(*list.into, func(a, b proto.UsageOption) int {
			if (a.Value == none) != (b.Value == none) {
				if a.Value == none {
					return 1
				}
				return -1
			}
			return strings.Compare(strings.ToLower(a.Label), strings.ToLower(b.Label))
		})
	}
	return &options, nil
}

// calendar is a range cut in days, weeks or months.
type calendar struct {
	zone   *time.Location
	bucket proto.UsageBucket
	// starts holds the first day of every bucket of the range, at midnight UTC.
	starts []time.Time
}

func newCalendar(zone *time.Location, from, to int64) *calendar {
	c := &calendar{zone: zone, bucket: proto.UsageBucketMonth}
	if to-from <= maxDailyMS {
		c.bucket = proto.UsageBucketDay
	} else if to-from <= maxWeeklyMS {
		c.bucket = proto.UsageBucketWeek
	}
	last := localDate(zone, to-1)
	for start := c.start(from); !start.After(last); start = c.after(start) {
		c.starts = append(c.starts, start)
	}
	return c
}

// maxTimestampMS is the last moment the Rust server's calendar knows; it reads a later one as 1970.
const maxTimestampMS = 253402207200999

func localDate(zone *time.Location, ts int64) time.Time {
	if ts > maxTimestampMS {
		ts = 0
	}
	year, month, day := time.UnixMilli(ts).In(zone).Date()
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

// start is the first day of the bucket the moment is in.
func (c *calendar) start(ts int64) time.Time {
	day := localDate(c.zone, ts)
	switch c.bucket {
	case proto.UsageBucketWeek:
		return day.AddDate(0, 0, -(int(day.Weekday())+6)%7)
	case proto.UsageBucketMonth:
		return day.AddDate(0, 0, 1-day.Day())
	case proto.UsageBucketDay:
	}
	return day
}

func (c *calendar) after(start time.Time) time.Time {
	switch c.bucket {
	case proto.UsageBucketWeek:
		return start.AddDate(0, 0, 7)
	case proto.UsageBucketMonth:
		return start.AddDate(0, 1, 0)
	case proto.UsageBucketDay:
	}
	return start.AddDate(0, 0, 1)
}

// split sorts the rows into buckets, the empty ones included.
func (c *calendar) split(spent []*spending) (starts []time.Time, rows map[time.Time][]*spending) {
	rows = make(map[time.Time][]*spending, len(c.starts))
	for _, start := range c.starts {
		rows[start] = nil
	}
	for _, s := range spent {
		start := c.start(s.ts)
		rows[start] = append(rows[start], s)
	}
	return slices.SortedFunc(maps.Keys(rows), time.Time.Compare), rows
}

func (c *calendar) rows(spent []*spending) []proto.UsageRow {
	starts, buckets := c.split(spent)
	rows := make([]proto.UsageRow, len(starts))
	for i, start := range starts {
		date := start.Format(time.DateOnly)
		rows[i] = proto.UsageRow{Key: date, Label: date, Totals: totalsOf(buckets[start])}
	}
	return rows
}

// series is the range over time split by the grouping: the biggest groups and the rest as
// "Other". By day there is one group.
func (c *calendar) series(spent []*spending, by proto.UsageBy, groups []proto.UsageRow) *proto.UsageSeries {
	series := &proto.UsageSeries{Bucket: c.bucket}
	if by == proto.UsageByDay {
		series.Keys = []proto.UsageSeriesKey{{Key: allKey, Label: "All"}}
	} else {
		for i := range groups[:min(len(groups), topGroups)] {
			series.Keys = append(series.Keys, proto.UsageSeriesKey{Key: groups[i].Key, Label: groups[i].Label})
		}
		if len(groups) > topGroups {
			series.Keys = append(series.Keys, proto.UsageSeriesKey{Key: otherKey, Label: "Other", Other: true})
		}
	}
	shown := func(s *spending) string {
		key := s.key(by)
		if slices.ContainsFunc(series.Keys, func(named proto.UsageSeriesKey) bool { return named.Key == key }) {
			return key
		}
		return otherKey
	}
	starts, buckets := c.split(spent)
	series.Points = make([]proto.UsagePoint, len(starts))
	for i, start := range starts {
		point := &series.Points[i]
		point.Date = start.Format(time.DateOnly)
		spentOn := make(map[string]proto.UsageTotals)
		for _, group := range groupBy(buckets[start], shown) {
			spentOn[group.key] = totalsOf(group.rows)
		}
		for _, named := range series.Keys {
			if totals, ok := spentOn[named.Key]; ok {
				point.Groups = append(point.Groups, proto.UsageGroup{
					Key: named.Key, CostUSD: totals.CostUSD, TokensIn: totals.TokensIn, TokensOut: totals.TokensOut,
				})
			}
		}
	}
	return series
}

func readSessionUsage(db *database, query *UsageQuery, rootID string) (*proto.UsageSession, error) {
	report := &proto.UsageSession{ID: rootID}
	found, err := db.queryOne("SELECT title FROM sessions WHERE id = ?1 AND root_session_id = id",
		func(r *row) { report.Title = r.text(0) }, text(rootID))
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, core.SessionNotFound(rootID)
	}
	u, err := newUsageReader(db)
	if err != nil {
		return nil, err
	}
	from, to, err := u.appliedRange(query)
	if err != nil {
		return nil, err
	}
	spent, err := u.spent(from, to)
	if err != nil {
		return nil, err
	}
	spent = slices.DeleteFunc(spent, func(s *spending) bool { return s.root != rootID || !query.Filter.keeps(s) })
	report.Totals = totalsOf(spent)

	agentRoles := make(map[string]string)
	err = db.query("SELECT id, role FROM agents WHERE "+inTree, func(r *row) bool {
		agentRoles[r.text(0)] = r.text(1)
		return true
	}, text(rootID))
	if err != nil {
		return nil, err
	}
	for _, inRole := range groupBy(spent, func(s *spending) string { return s.role }) {
		role := proto.UsageRole{Role: inRole.key, Totals: totalsOf(inRole.rows)}
		for _, mine := range groupBy(inRole.rows, func(s *spending) string { return s.agentID }) {
			// Rows are in time order: what the agent was running last.
			last := mine.rows[len(mine.rows)-1]
			title, err := u.title(last.sessionID)
			if err != nil {
				return nil, err
			}
			agent := proto.UsageAgent{
				AgentID: last.agentID, SessionID: last.sessionID, AgentRole: agentRoles[last.agentID],
				Runner: last.runner, Model: last.model, Totals: totalsOf(mine.rows),
			}
			if title != nil {
				agent.SessionTitle = *title
			}
			role.Agents = append(role.Agents, agent)
		}
		slices.SortFunc(role.Agents, func(a, b proto.UsageAgent) int {
			return cmp.Or(byCost(&a.Totals, &b.Totals), strings.Compare(a.AgentID, b.AgentID))
		})
		report.Roles = append(report.Roles, role)
	}
	slices.SortFunc(report.Roles, func(a, b proto.UsageRole) int {
		return cmp.Or(byCost(&a.Totals, &b.Totals), strings.Compare(a.Role, b.Role))
	})
	return report, nil
}
