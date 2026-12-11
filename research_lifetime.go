package main

import (
	"database/sql"
	"errors"
	"time"
)

func migrateResearchLifetime(tx *sql.Tx) error {
	var initialized bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='research_lifetime_totals')`).Scan(&initialized); err != nil {
		return err
	}
	if initialized {
		return nil
	}
	// A successful request is immutable accounting evidence. Key/configuration
	// changes do not erase tracked requests. The existing settlement transaction
	// updates the counter through the trigger only on the first success.
	const add = `INSERT INTO research_lifetime_totals VALUES(NEW.user_id,1,NEW.started_ns)
 ON CONFLICT(user_id) DO UPDATE SET used=used+1,last_started_ns=MAX(last_started_ns,excluded.last_started_ns);`
	_, err := tx.Exec(`CREATE TABLE research_lifetime_totals (
 user_id TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
 used INTEGER NOT NULL CHECK(used>0), last_started_ns INTEGER NOT NULL) STRICT;
 INSERT INTO research_lifetime_totals SELECT user_id,COUNT(*),MAX(started_ns)
 FROM research_budget_events WHERE state='used' GROUP BY user_id;
 CREATE TRIGGER research_lifetime_insert AFTER INSERT ON research_budget_events WHEN NEW.state='used'
 BEGIN ` + add + ` END;
 CREATE TRIGGER research_lifetime_settle AFTER UPDATE OF state ON research_budget_events WHEN OLD.state='reserved' AND NEW.state='used'
 BEGIN ` + add + ` END;`)
	return err
}

func researchLifetime(tx *sql.Tx, userID string, cap int, since int64, now time.Time) (*usageLifetimeAverage, error) {
	seconds := now.Unix() - since
	if since <= 0 || seconds <= 0 {
		return nil, nil
	}
	var used, last int64
	err := tx.QueryRow(`SELECT used,last_started_ns FROM research_lifetime_totals WHERE user_id=?`, userID).Scan(&used, &last)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if last > now.UnixNano() {
		// A wall-clock rollback makes the ledger's latest event future data.
		return nil, nil
	}
	// Count successful searches over the ledger's lifetime, then express that
	// rate in percentage points/day relative to today's cap for the chart.
	return &usageLifetimeAverage{PercentPerDay: float64(used) / float64(cap) * 100 * 86400 / float64(seconds), Since: since, CoveredSeconds: seconds}, nil
}
