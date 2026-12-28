package core

import (
	"calin/internal/proto"
	"math"
	"reflect"
	"testing"
)

func windows(used float64) []proto.LimitWindow {
	return []proto.LimitWindow{{Name: "five_hour", Used: used, ResetsAt: new(int64(1000))}}
}
func TestLimitsAreLoggedOnceAMinuteUnlessSomethingMoves(t *testing.T) {
	var b LimitBoard
	for i, r := range []struct {
		at           int64
		used         float64
		refused, log bool
	}{
		{0, .4, false, true}, {1000, .405, false, false}, {2000, .41, false, false}, {3000, .4101, false, true}, {62999, .4101, false, false}, {63000, .4101, false, true}, {64000, .4101, true, true}, {65000, .4101, true, false}, {66000, .4101, false, true},
	} {
		w := append(windows(r.used), proto.LimitWindow{Name: "seven_day", Used: .3})
		w[0].Refused = r.refused
		if b.Report("claude", "s1", "a1", w, r.at) != r.log {
			t.Error(i)
		}
	}
	if !b.Report("claude", "s1", "a1", windows(.4101), 67000) || !b.Report("claude", "s1", "a1", []proto.LimitWindow{{Name: "opus", Used: .4101}}, 68000) {
		t.Fatal("changed windows")
	}
	for _, a := range []AgentRef{{"s1", "a2"}, {"s2", "a1"}, {"s3", "a1"}} {
		if !b.Report("claude", a.SessionID, a.AgentID, windows(0), 69000) {
			t.Fatal(a)
		}
	}
	if b.Report("claude", "s3", "a1", windows(.01), 70000) {
		t.Fatal("exact point")
	}
}
func TestTheNewestReportOfEachRunnerIsKept(t *testing.T) {
	var b LimitBoard
	if len(b.Newest()) != 0 {
		t.Fatal()
	}
	b.Report("mock", "s1", "a1", windows(.1), 10)
	b.Report("claude", "s2", "a2", windows(.2), 20)
	b.Report("mock", "s3", "a3", windows(.15), 30)
	b.Report("mock", "s3", "a3", windows(.151), 40)
	if got := b.Newest(); !reflect.DeepEqual(got, []proto.RunnerLimits{{Runner: "claude", Windows: windows(.2), ReportedAt: 20}, {Runner: "mock", Windows: windows(.151), ReportedAt: 40}}) {
		t.Fatal(got)
	}
}
func TestAgentsNotHeardOfForAnHourAreForgotten(t *testing.T) {
	var b LimitBoard
	b.Report("mock", "s1", "a1", windows(.1), 0)
	b.Report("mock", "s2", "a2", windows(.1), 3600001)
	if len(b.logged) != 1 {
		t.Fatal(b.logged)
	}
}
func TestACliIsAskedWhenNothingNewerThanFiveMinutesIsKnownAndOneQuestionAtATime(t *testing.T) {
	var b LimitBoard
	if !b.BeginQuestion("c", 1000) || b.BeginQuestion("c", 301000) {
		t.Fatal()
	}
	b.EndQuestion("c", 1000)
	if b.BeginQuestion("c", 300999) || !b.BeginQuestion("c", 301000) {
		t.Fatal()
	}
	b.EndQuestion("c", 301000)
	b.Report("c", "s", "a", windows(.1), 3000000)
	if b.BeginQuestion("c", 3299999) || !b.BeginQuestion("c", 3300000) || !b.BeginQuestion("d", 3000000) {
		t.Fatal()
	}
}
func TestAForcedQuestionIgnoresAgeWaitsForARunningOneAndKeepsATenSecondGap(t *testing.T) {
	var b LimitBoard
	b.Report("c", "s", "a", windows(.1), 0)
	if b.BeginQuestion("c", 1000) || b.BeginForcedQuestion("c", 1000) != Started || !b.IsAsking("c") || b.BeginForcedQuestion("c", 1001) != Running || b.BeginQuestion("c", 3000000) {
		t.Fatal()
	}
	b.EndQuestion("c", 2000)
	if b.IsAsking("c") || b.BeginForcedQuestion("c", 11999) != TooSoon || b.BeginForcedQuestion("c", 12000) != Started {
		t.Fatal()
	}
	b.EndQuestion("c", 12000)
	if !b.BeginQuestion("d", 0) {
		t.Fatal()
	}
	b.EndQuestion("d", 0)
	if b.BeginForcedQuestion("d", 0) != Started || b.BeginForcedQuestion("z", 0) != Started {
		t.Fatal()
	}
}
func TestAnAnswerReplacesTheWindowsSoAStaleRefusalIsClearedAndALockedWindowRefuses(t *testing.T) {
	var b LimitBoard
	b.Refuse("c", new("five_hour"), new(int64(5000)), 10)
	b.Refuse("c", nil, nil, 11)
	if b.Refusing("c", 20).Name != "plan" || !b.Answer("c", windows(.3), 100, 120) || b.Refusing("c", 130) != nil || !reflect.DeepEqual(b.Newest()[0].Windows, windows(.3)) || b.Newest()[0].ReportedAt != 120 {
		t.Fatal(b.Newest())
	}
	w := windows(1)
	w[0].Refused = true
	if !b.Answer("c", w, 200, 220) || b.Refusing("c", 230).Name != "five_hour" {
		t.Fatal()
	}
}
func TestAnAnswerOlderThanWhatAnAgentReportedSinceIsDropped(t *testing.T) {
	var b LimitBoard
	b.Refuse("c", new("five_hour"), new(int64(9000)), 150)
	if b.Answer("c", windows(.3), 100, 200) || b.Refusing("c", 210) == nil {
		t.Fatal()
	}
	b.Report("d", "s", "a", windows(.5), 150)
	if b.Answer("d", windows(.1), 100, 200) || b.Newest()[1].Windows[0].Used != .5 || !b.Answer("mock", windows(.1), 100, 200) {
		t.Fatal()
	}
}
func TestASpentWindowRefusesUntilItResetsOrIsLifted(t *testing.T) {
	var b LimitBoard
	if b.Refusing("c", 0) != nil {
		t.Fatal()
	}
	b.Report("c", "s", "a", windows(.9), 10)
	if b.Refusing("c", 20) != nil {
		t.Fatal()
	}
	name := new("five_hour")
	spent := proto.LimitWindow{Name: *name, Used: 1, Refused: true, ResetsAt: new(int64(5000))}
	if !reflect.DeepEqual(b.Refuse("c", name, spent.ResetsAt, 20), []proto.LimitWindow{spent}) || !reflect.DeepEqual(b.Refusing("c", 4999), &spent) || b.Refusing("c", 5000) != nil || b.Refusing("d", 20) != nil {
		t.Fatal(b.Newest())
	}
	if b.Refuse("d", nil, nil, 30)[0].Name != "plan" || b.Refusing("d", math.MaxInt64-1) == nil {
		t.Fatal()
	}
	b.Lift("d")
	if b.Refusing("d", 40) != nil {
		t.Fatal()
	}
	b.Refuse("d", name, new(int64(1)), 60)
	b.Refuse("c", name, nil, 50)
	if b.Refusing("d", 70) == nil || *b.Refusing("c", 60).ResetsAt != 5000 {
		t.Fatal()
	}
}
