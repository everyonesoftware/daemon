package main

import (
	"context"
	"encoding/json"
	"math"
	"testing"
	"time"
)

// Decode the public wire contract rather than reaching into the accumulator.
func assertLifetimeUsage(t *testing.T, history usageHistory, since, seconds int64, rate float64) {
	t.Helper()
	raw, err := json.Marshal(history)
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Average *struct {
			Since   int64   `json:"since"`
			Seconds int64   `json:"covered_seconds"`
			Rate    float64 `json:"percent_per_day"`
		} `json:"lifetime_average"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	if seconds == 0 && result.Average == nil {
		return
	}
	if v := result.Average; seconds == 0 || v == nil || v.Since != since || v.Seconds != seconds || math.Abs(v.Rate-rate) > 1e-8 {
		t.Fatalf("lifetime average = %+v, want since=%d seconds=%d rate=%g", v, since, seconds, rate)
	}
}

func TestUsageLifetimeAcrossGapsAndPruning(t *testing.T) {
	f, s, rpc := newUsageFixture(t)
	const base int64 = 1900000000
	now := time.Unix(base, 0)
	s.now = func() time.Time { return now }
	codexHistoryConnect(t, f, rpc)
	entry, err := s.session(f.user, f.id)
	if err != nil {
		t.Fatal(err)
	}
	record := func(at, reset, minutes int64, used float64) {
		t.Helper()
		now = time.Unix(at, 0)
		entry.view.Snapshot = &usageSnapshot{FetchedAt: at, Windows: []usageWindow{{ID: "lifetime-test", Label: "Test", UsedPercent: used, WindowMinutes: minutes, ResetAt: reset}}}
		if err := s.recordHistory(context.Background(), entry); err != nil {
			t.Fatal(err)
		}
	}
	check := func(rangeID string, since, seconds int64, rate float64) {
		t.Helper()
		history, err := s.history(entry, rangeID, "lifetime-test")
		if err != nil {
			t.Fatal(err)
		}
		assertLifetimeUsage(t, history, since, seconds, rate)
	}
	const reset = base + 7200
	record(base, reset, 300, 10)
	check("24h", 0, 0, 0)
	record(base+3600, reset, 300, 20)
	check("24h", base, 3600, 240)
	record(base+3600, reset, 300, 20) // Retry does not count again.
	check("week", base, 3600, 240)
	record(base+3600, reset, 300, 18) // Correction replaces the pending interval.
	check("period", base, 3600, 192)
	record(base+5400, reset, 300, 18) // Idle time contributes to the denominator.
	check("24h", base, 5400, 128)
	record(base+6000, reset, 300, 12) // Replenishment is not consumption.
	check("24h", base, 5400, 128)
	record(base+7300, reset, 300, 24) // A stale reset identifier cannot bridge a passed reset.
	check("week", base, 5400, 128)
	record(base+7400, reset+8000, 300, 1)
	check("week", base, 5400, 128)
	record(base+7500, reset+8000, 600, 2) // Window redefinition.
	check("week", 0, 0, 0)

	late := base + 91*86400
	record(late, late+3600, 300, 2)
	if err := migrateUsageHistory(f.accounts.db); err != nil {
		t.Fatal(err)
	}
	check("period", base, 5400, 128)
	record(late+360, late+3600, 300, 3)
	check("24h", base, 5760, 135)
	oldIdentity := entry.identityKey
	entry.identityKey = "other@example.test"
	record(late+400, late+3600, 300, 2)
	check("24h", 0, 0, 0)
	entry.identityKey = oldIdentity
	check("24h", base, 5760, 135)
}

func TestUsageLifetimeBackfillsExistingObservationsOnce(t *testing.T) {
	f, s, rpc := newUsageFixture(t)
	const base int64 = 1900000000
	s.now = func() time.Time { return time.Unix(base+3600, 0) }
	codexHistoryConnect(t, f, rpc)
	entry, err := s.session(f.user, f.id)
	if err != nil {
		t.Fatal(err)
	}
	db := f.accounts.db
	if _, err := db.Exec(`DROP TRIGGER usage_lifetime_raw_insert; DROP TABLE usage_lifetime_dirty; DROP TABLE usage_lifetime_totals; DROP TABLE usage_lifetime_heads`); err != nil {
		t.Fatal(err)
	}
	for i, remaining := range []int{90, 80} {
		_, err := db.Exec(`INSERT INTO usage_observations VALUES(?,?,?,?,?,?,?,?,?,?)`, f.user.ID, f.id,
			entry.record.ConnectionID, entry.identityKey, "migrated", "Migrated", 300, base+int64(i)*3600, remaining, base+7200)
		if err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if err := migrateUsageHistory(db); err != nil {
			t.Fatal(err)
		}
		h, err := s.history(entry, "week", "migrated")
		if err != nil {
			t.Fatal(err)
		}
		assertLifetimeUsage(t, h, base, 3600, 240)
	}
}

func TestUsageLifetimeSubMicroPointRiseAddsNoCoverage(t *testing.T) {
	for _, mode := range []string{"live", "backfill"} {
		t.Run(mode, func(t *testing.T) {
			f, s, rpc := newUsageFixture(t)
			const base int64 = 1900000000
			s.now = func() time.Time { return time.Unix(base+60, 0) }
			codexHistoryConnect(t, f, rpc)
			entry, err := s.session(f.user, f.id)
			if err != nil {
				t.Fatal(err)
			}
			db := f.accounts.db
			if mode == "backfill" {
				if _, err := db.Exec(`DROP TRIGGER usage_lifetime_raw_insert; DROP TABLE usage_lifetime_dirty; DROP TABLE usage_lifetime_totals; DROP TABLE usage_lifetime_heads`); err != nil {
					t.Fatal(err)
				}
			}
			for i, remaining := range []float64{90, 90.0000001} {
				at := base + int64(i)*60
				if mode == "backfill" {
					_, err = db.Exec(`INSERT INTO usage_observations VALUES(?,?,?,?,?,?,?,?,?,?)`, f.user.ID, f.id,
						entry.record.ConnectionID, entry.identityKey, "fractional", "Fractional", 300, at, remaining, base+7200)
				} else {
					entry.view.Snapshot = &usageSnapshot{FetchedAt: at, Windows: []usageWindow{{
						ID: "fractional", Label: "Fractional", UsedPercent: 100 - remaining, WindowMinutes: 300, ResetAt: base + 7200,
					}}}
					err = s.recordHistory(context.Background(), entry)
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			if mode == "backfill" {
				if err := migrateUsageHistory(db); err != nil {
					t.Fatal(err)
				}
			}
			h, err := s.history(entry, "24h", "fractional")
			if err != nil {
				t.Fatal(err)
			}
			assertLifetimeUsage(t, h, 0, 0, 0)
		})
	}
}

func TestUsageLifetimeRecoversLegacyWritesOnReupgrade(t *testing.T) {
	f, s, rpc := newUsageFixture(t)
	const base int64 = 1900000000
	const reset = base + 7200
	now := time.Unix(base, 0)
	s.now = func() time.Time { return now }
	codexHistoryConnect(t, f, rpc)
	entry, err := s.session(f.user, f.id)
	if err != nil {
		t.Fatal(err)
	}
	db := f.accounts.db
	record := func(at int64, balance float64) {
		t.Helper()
		now = time.Unix(at, 0)
		entry.view.Snapshot = &usageSnapshot{FetchedAt: at, Windows: []usageWindow{{
			ID: "existing", Label: "Existing", UsedPercent: 100 - balance, WindowMinutes: 300, ResetAt: reset,
		}}}
		if err := s.recordHistory(context.Background(), entry); err != nil {
			t.Fatal(err)
		}
	}
	check := func(window string, since, seconds int64, rate float64) {
		t.Helper()
		h, err := s.history(entry, "24h", window)
		if err != nil {
			t.Fatal(err)
		}
		assertLifetimeUsage(t, h, since, seconds, rate)
	}
	checkDirty := func(want int) {
		t.Helper()
		var n int
		if err := db.QueryRow(`SELECT COUNT(*) FROM usage_lifetime_dirty`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != want {
			t.Fatalf("dirty scopes = %d, want %d", n, want)
		}
	}
	record(base, 90)
	record(base+60, 80)
	check("existing", base, 60, 10*86400/60)
	checkDirty(0)

	// Execute the downgraded recorder's raw-only INSERT OR REPLACE and prune.
	legacy, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer legacy.Rollback()
	writeLegacy := func(window string, at int64, balance float64) {
		t.Helper()
		if _, err := legacy.Exec(`INSERT OR REPLACE INTO usage_observations(user_id,profile_id,connection_id,identity_key,window_id,label,minutes,at,remaining,reset_at) VALUES(?,?,?,?,?,?,?,?,?,?)`,
			f.user.ID, f.id, entry.record.ConnectionID, entry.identityKey, window, window, 300, at, balance, reset); err != nil {
			t.Fatal(err)
		}
	}
	writeLegacy("existing", base+60, 78)  // Correct the saved head, whose predecessor will be pruned.
	writeLegacy("existing", base+120, 85) // Replenishment starts a new segment.
	writeLegacy("existing", base+600, 70)
	for at := base + 300; at < base+600; at++ {
		writeLegacy("new", at, 95)
	}
	writeLegacy("new", base+600, 90)
	if _, err := legacy.Exec(`DELETE FROM usage_observations WHERE at<?`, base+60); err != nil {
		t.Fatal(err)
	}
	if err := legacy.Commit(); err != nil {
		t.Fatal(err)
	}
	checkDirty(2)
	now = time.Unix(base+600, 0)
	for range 2 {
		if err := migrateUsageHistory(db); err != nil {
			t.Fatal(err)
		}
		check("existing", base, 540, 27*86400.0/540)
		check("new", base+300, 300, 5*86400/300)
		checkDirty(0)
	}

	// The recovered head and predecessor support a subsequent live correction.
	record(base+600, 72)
	check("existing", base, 540, 25*86400.0/540)
	checkDirty(0)
}

func TestResearchLifetimeUsesAllSuccessfulTrackedSearches(t *testing.T) {
	a, _, _, _, user, now := setupResearchHistory(t)
	tracked := time.Date(2026, 10, 25, 0, 0, 0, 0, time.UTC)
	historyEvent(t, a, user, "older-success", "2026-10-31T23:59:59Z", "used")
	if _, err := a.db.Exec(`DROP TRIGGER research_lifetime_insert; DROP TRIGGER research_lifetime_settle; DROP TABLE research_lifetime_totals`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := migrateResearchBudget(a.db); err != nil {
			t.Fatal(err)
		}
	}
	historyEvent(t, a, user, "pending-success", "2026-11-14T11:00:00Z", "reserved")
	historyEvent(t, a, user, "still-pending", "2026-11-14T11:10:00Z", "reserved")
	for range 2 {
		if err := a.settleResearchRequest(user, "pending-success", 200); err != nil {
			t.Fatal(err)
		}
	}
	for _, selected := range []string{"24h", "week", "period"} {
		history, err := a.researchHistory(user, selected, now)
		if err != nil {
			t.Fatal(err)
		}
		seconds := now.Unix() - tracked.Unix()
		assertLifetimeUsage(t, history, tracked.Unix(), seconds, 20*86400/float64(seconds))
	}
}

func TestUsageLifetimeOverflowRollsBackObservation(t *testing.T) {
	f, s, rpc := newUsageFixture(t)
	const base int64 = 1900000000
	now := time.Unix(base, 0)
	s.now = func() time.Time { return now }
	codexHistoryConnect(t, f, rpc)
	entry, err := s.session(f.user, f.id)
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Minute)
	entry.view.Snapshot = &usageSnapshot{FetchedAt: now.Unix(), Windows: []usageWindow{{
		ID: "codex:primary", Label: "Overflow test", UsedPercent: 33, WindowMinutes: 300, ResetAt: 2000000000,
	}}}
	if err := s.recordHistory(context.Background(), entry); err != nil {
		t.Fatal(err)
	}
	db := f.accounts.db
	const maxUsage int64 = 1<<63 - 1
	if _, err := db.Exec(`UPDATE usage_lifetime_totals SET used=?`, maxUsage); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Minute)
	entry.view.Snapshot.FetchedAt = now.Unix()
	entry.view.Snapshot.Windows[0].UsedPercent++
	if err := s.recordHistory(context.Background(), entry); err != errUsageHistoryUnavailable {
		t.Fatalf("overflow write = %v, want history unavailable", err)
	}
	var latest, used, seconds int64
	if err := db.QueryRow(`SELECT MAX(at) FROM usage_observations`).Scan(&latest); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT used,seconds FROM usage_lifetime_totals`).Scan(&used, &seconds); err != nil {
		t.Fatal(err)
	}
	if latest != base+60 || used != maxUsage || seconds != 60 {
		t.Fatalf("overflow partially committed: at=%d used=%d seconds=%d", latest, used, seconds)
	}
}
