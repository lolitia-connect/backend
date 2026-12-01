package user

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/perfect-panel/server/ent"
	"github.com/perfect-panel/server/ent/enttest"
	_ "modernc.org/sqlite"
)

func resetTrafficModelClient(t *testing.T) *ent.Client {
	t.Helper()
	database, err := sql.Open("sqlite", fmt.Sprintf("file:user-reset-%d?mode=memory&cache=shared&_pragma=foreign_keys(1)", time.Now().UnixNano()))
	if err != nil {
		t.Fatal(err)
	}
	client := enttest.NewClient(t, enttest.WithOptions(ent.Driver(entsql.OpenDB(dialect.SQLite, database))))
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func TestResetTrafficModelFiltersAndUpdatesEligibleSubscriptions(t *testing.T) {
	client := resetTrafficModelClient(t)
	ctx := context.Background()
	now := time.Date(2026, time.April, 3, 12, 0, 0, 0, time.UTC)
	start := time.Date(2025, time.January, 31, 12, 0, 0, 0, time.UTC)
	marker := time.Date(2026, time.February, 28, 0, 0, 0, 0, time.UTC)
	firstPlan := client.Subscribe.Create().SetResetCycle(1).SaveX(ctx)
	monthlyPlan := client.Subscribe.Create().SetResetCycle(2).SaveX(ctx)
	yearlyPlan := client.Subscribe.Create().SetResetCycle(3).SaveX(ctx)
	seed := func(planID, userID int64) *ent.UserSubscribe {
		t.Helper()
		return client.UserSubscribe.Create().SetUserID(userID).SetOrderID(userID).SetSubscribeID(planID).
			SetStartTime(start).SetExpireTime(now.AddDate(0, 1, 0)).SetTrafficResetAt(marker).
			SetStatus(2).SetFinishedAt(now.Add(-time.Hour)).SetUpload(17).SetDownload(35).SaveX(ctx)
	}
	first := seed(firstPlan.ID, 31)
	monthly := seed(monthlyPlan.ID, 32)
	yearly := seed(yearlyPlan.ID, 33)
	client.UserSubscribe.UpdateOneID(yearly.ID).SetStartTime(time.Date(2025, time.April, 3, 12, 0, 0, 0, time.UTC)).SaveX(ctx)
	providerManaged := seed(monthlyPlan.ID, 34)
	client.UserSubscribe.UpdateOneID(providerManaged.ID).SetEntitlementSource("apple").SaveX(ctx)
	expired := seed(monthlyPlan.ID, 35)
	client.UserSubscribe.UpdateOneID(expired.ID).SetExpireTime(now.Add(-time.Hour)).SaveX(ctx)

	model := &customUserModel{defaultUserModel: newUserModel(client, nil)}
	empty, err := model.QueryMonthlyResetSubscribeIds(ctx, nil, now)
	if err != nil || len(empty) != 0 {
		t.Fatalf("empty monthly query = %v, %v", empty, err)
	}
	monthlyIDs, err := model.QueryMonthlyResetSubscribeIds(ctx, []int64{monthlyPlan.ID}, now)
	if err != nil || len(monthlyIDs) != 1 || monthlyIDs[0] != monthly.ID {
		t.Fatalf("monthly reset ids = %v, %v", monthlyIDs, err)
	}
	firstIDs, err := model.QueryFirstResetSubscribeIds(ctx, []int64{firstPlan.ID}, now)
	if err != nil || len(firstIDs) != 1 || firstIDs[0] != first.ID {
		t.Fatalf("first reset ids = %v, %v", firstIDs, err)
	}
	yearlyIDs, err := model.QueryYearlyResetSubscribeIds(ctx, []int64{yearlyPlan.ID}, now)
	if err != nil || len(yearlyIDs) != 1 || yearlyIDs[0] != yearly.ID {
		t.Fatalf("yearly reset ids = %v, %v", yearlyIDs, err)
	}

	changed, err := model.ResetSubscribeTrafficByIds(ctx, []int64{monthly.ID, providerManaged.ID, expired.ID}, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(changed) != 1 || changed[0].Id != monthly.ID {
		t.Fatalf("changed subscriptions = %+v, want only %d", changed, monthly.ID)
	}
	updated := client.UserSubscribe.GetX(ctx, monthly.ID)
	if updated.Upload != 0 || updated.Download != 0 || updated.Status != 1 || updated.FinishedAt != nil || updated.TrafficResetAt == nil {
		t.Fatalf("eligible subscription was not reset: %+v", updated)
	}
	wantDay := time.Date(2026, time.April, 3, 0, 0, 0, 0, time.UTC)
	if !updated.TrafficResetAt.Equal(wantDay) {
		t.Fatalf("reset marker = %s, want %s", updated.TrafficResetAt, wantDay)
	}
	for _, item := range []*ent.UserSubscribe{providerManaged, expired} {
		current := client.UserSubscribe.GetX(ctx, item.ID)
		if current.Upload != item.Upload || current.Download != item.Download || current.Status != item.Status {
			t.Fatalf("ineligible subscription %d changed: %+v", item.ID, current)
		}
	}
}

func TestResetCalendarHelpersHandleMonthEndsAndLeapYears(t *testing.T) {
	utc := time.UTC
	cases := []struct {
		name                     string
		monthlyStart, monthlyNow time.Time
		monthlyWant              bool
		yearlyStart, yearlyNow   time.Time
		yearlyWant               bool
	}{
		{
			name:         "month end accepts January 31 in February",
			monthlyStart: time.Date(2025, time.January, 31, 12, 0, 0, 0, utc),
			monthlyNow:   time.Date(2026, time.February, 28, 12, 0, 0, 0, utc),
			monthlyWant:  true,
			yearlyStart:  time.Date(2024, time.February, 29, 12, 0, 0, 0, utc),
			yearlyNow:    time.Date(2025, time.February, 28, 12, 0, 0, 0, utc),
			yearlyWant:   true,
		},
		{
			name:         "ordinary day requires matching day",
			monthlyStart: time.Date(2025, time.January, 30, 12, 0, 0, 0, utc),
			monthlyNow:   time.Date(2026, time.February, 27, 12, 0, 0, 0, utc),
			monthlyWant:  false,
			yearlyStart:  time.Date(2024, time.March, 1, 12, 0, 0, 0, utc),
			yearlyNow:    time.Date(2025, time.February, 28, 12, 0, 0, 0, utc),
			yearlyWant:   false,
		},
		{
			name:         "leap year keeps February 29 anniversary",
			monthlyStart: time.Date(2025, time.March, 1, 12, 0, 0, 0, utc),
			monthlyNow:   time.Date(2026, time.March, 1, 12, 0, 0, 0, utc),
			monthlyWant:  true,
			yearlyStart:  time.Date(2024, time.February, 29, 12, 0, 0, 0, utc),
			yearlyNow:    time.Date(2028, time.February, 29, 12, 0, 0, 0, utc),
			yearlyWant:   true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := matchesMonthlyReset(tc.monthlyStart, tc.monthlyNow); got != tc.monthlyWant {
				t.Fatalf("matchesMonthlyReset() = %v, want %v", got, tc.monthlyWant)
			}
			if got := matchesYearlyReset(tc.yearlyStart, tc.yearlyNow); got != tc.yearlyWant {
				t.Fatalf("matchesYearlyReset() = %v, want %v", got, tc.yearlyWant)
			}
		})
	}
	for _, tc := range []struct {
		name string
		date time.Time
		want bool
	}{
		{"February 28 is month end", time.Date(2025, time.February, 28, 0, 0, 0, 0, utc), true},
		{"February 28 in leap year is not month end", time.Date(2024, time.February, 28, 0, 0, 0, 0, utc), false},
		{"February 29 is month end", time.Date(2024, time.February, 29, 0, 0, 0, 0, utc), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := isLastDayOfMonth(tc.date); got != tc.want {
				t.Fatalf("isLastDayOfMonth() = %v, want %v", got, tc.want)
			}
		})
	}
	for _, tc := range []struct {
		year int
		want bool
	}{{2024, true}, {1900, false}, {2000, true}, {2025, false}} {
		t.Run(fmt.Sprintf("leap year %d", tc.year), func(t *testing.T) {
			if got := isLeapYear(tc.year); got != tc.want {
				t.Fatalf("isLeapYear(%d) = %v, want %v", tc.year, got, tc.want)
			}
		})
	}
}

func TestCalendarResetCatchupAndUpgradeCompatibility(t *testing.T) {
	date := func(value string) time.Time {
		parsed, err := time.Parse("2006-01-02", value)
		if err != nil {
			t.Fatal(err)
		}
		return parsed
	}
	for _, test := range []struct {
		name, start, marker, now, mode string
		want                           bool
	}{
		{"missed first", "2025-01-15", "2026-09-01", "2026-10-03", "first", true},
		{"repeat first", "2025-01-15", "2026-10-03", "2026-10-03", "first", false},
		{"upgrade away from day", "2025-01-15", "", "2026-10-03", "first", false},
		{"upgrade reset day", "2025-01-15", "", "2026-10-01", "first", true},
		{"missed two months", "2025-01-31", "2026-01-31", "2026-04-01", "monthly", true},
		{"month end", "2025-01-31", "", "2026-02-28", "monthly", true},
		{"leap anniversary", "2024-02-29", "2025-02-28", "2026-03-01", "yearly", true},
		{"leap repeat", "2024-02-29", "2026-02-28", "2026-03-01", "yearly", false},
		{"new subscription", "2026-10-03", "2026-09-01", "2026-10-04", "first", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			var marker *time.Time
			if test.marker != "" {
				value := date(test.marker)
				marker = &value
			}
			if got := resetOwed(date(test.start), marker, date(test.now), test.mode); got != test.want {
				t.Fatalf("reset owed = %v, want %v", got, test.want)
			}
		})
	}
}
