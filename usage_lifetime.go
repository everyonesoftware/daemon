package main

import (
	"context"
	"database/sql"
	"errors"
	"math"
)

const usageUnitsPerPoint = 1_000_000
const usageLifetimeKey = `user_id,profile_id,connection_id,identity_key,window_id`
const usageLifetimeScope = `user_id=? AND profile_id=? AND connection_id=? AND identity_key=? AND window_id=?`

// Keep the two most recent samples independently of raw-row expiry. The last
// interval can be replaced at the same timestamp without counting it twice.
func migrateUsageLifetime(tx *sql.Tx) error {
	var initialized bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='usage_lifetime_heads')`).Scan(&initialized); err != nil {
		return err
	}
	if initialized {
		return reconcileUsageLifetime(tx)
	}
	_, err := tx.Exec(`CREATE TABLE usage_lifetime_totals (
 user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 profile_id TEXT NOT NULL, connection_id TEXT NOT NULL, identity_key TEXT NOT NULL, window_id TEXT NOT NULL,
 minutes INTEGER NOT NULL, used INTEGER NOT NULL CHECK(used>=0),
 seconds INTEGER NOT NULL CHECK(seconds>0), since INTEGER NOT NULL,
 PRIMARY KEY(` + usageLifetimeKey + `,minutes)) STRICT;
 CREATE TABLE usage_lifetime_heads (
 user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 profile_id TEXT NOT NULL, connection_id TEXT NOT NULL, identity_key TEXT NOT NULL, window_id TEXT NOT NULL,
 at INTEGER NOT NULL, balance REAL NOT NULL, minutes INTEGER NOT NULL, reset_at INTEGER NOT NULL,
 prev_at INTEGER NOT NULL, prev_balance REAL NOT NULL, prev_minutes INTEGER NOT NULL, prev_reset_at INTEGER NOT NULL,
 PRIMARY KEY(` + usageLifetimeKey + `)) STRICT;
 CREATE TEMP TABLE usage_lifetime_backfill AS
 SELECT ` + usageLifetimeKey + `,at,remaining AS balance,minutes,reset_at,
 LAG(at,1,0) OVER scope AS prev_at, LAG(remaining,1,0) OVER scope AS prev_balance,
 LAG(minutes,1,0) OVER scope AS prev_minutes, LAG(reset_at,1,0) OVER scope AS prev_reset_at,
 LEAD(at) OVER scope AS next_at
 FROM usage_observations
 WINDOW scope AS (PARTITION BY ` + usageLifetimeKey + ` ORDER BY at);
 INSERT INTO usage_lifetime_totals
 SELECT ` + usageLifetimeKey + `,minutes,SUM(CAST((prev_balance-balance)*1000000+0.5 AS INTEGER)),SUM(at-prev_at),MIN(prev_at)
 FROM usage_lifetime_backfill
 WHERE prev_at>0 AND minutes>0 AND minutes=prev_minutes AND reset_at=prev_reset_at AND reset_at>at AND balance<=prev_balance
 GROUP BY ` + usageLifetimeKey + `,minutes;
 INSERT INTO usage_lifetime_heads
 SELECT ` + usageLifetimeKey + `,at,balance,minutes,reset_at,prev_at,prev_balance,prev_minutes,prev_reset_at
 FROM usage_lifetime_backfill WHERE next_at IS NULL;
 DROP TABLE usage_lifetime_backfill;
 CREATE TABLE usage_lifetime_dirty (
 user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 profile_id TEXT NOT NULL, connection_id TEXT NOT NULL, identity_key TEXT NOT NULL, window_id TEXT NOT NULL,
 PRIMARY KEY(` + usageLifetimeKey + `)) STRICT, WITHOUT ROWID;
 CREATE TRIGGER usage_lifetime_raw_insert AFTER INSERT ON usage_observations
 WHEN NOT EXISTS(SELECT 1 FROM usage_lifetime_heads
 WHERE user_id=NEW.user_id AND profile_id=NEW.profile_id AND connection_id=NEW.connection_id
 AND identity_key=NEW.identity_key AND window_id=NEW.window_id
 AND (at>NEW.at OR (at=NEW.at AND balance=NEW.remaining AND minutes=NEW.minutes AND reset_at=NEW.reset_at)))
 BEGIN
 INSERT INTO usage_lifetime_dirty VALUES(NEW.user_id,NEW.profile_id,NEW.connection_id,NEW.identity_key,NEW.window_id)
 ON CONFLICT(` + usageLifetimeKey + `) DO NOTHING;
 END;`)
	return err
}

// A downgraded writer does not advance the rollup, so the insert trigger
// queues its scopes. Startup reconciles only those indexed raw suffixes. The
// containing transaction commits the replay and marker removal together.
func reconcileUsageLifetime(tx *sql.Tx) error {
	ctx := context.Background()
	for {
		var userID, profileID, connectionID, identityKey, windowID string
		var headAt sql.NullInt64
		err := tx.QueryRow(`SELECT `+usageLifetimeKey+`,h.at FROM usage_lifetime_dirty
 LEFT JOIN usage_lifetime_heads h USING (`+usageLifetimeKey+`) LIMIT 1`).Scan(
			&userID, &profileID, &connectionID, &identityKey, &windowID, &headAt)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		key := []any{userID, profileID, connectionID, identityKey, windowID}
		// Include the saved head timestamp: the legacy row may be a correction.
		start := int64(math.MinInt64)
		if headAt.Valid {
			start = headAt.Int64
		}
		if err := replayUsageLifetime(ctx, tx, key, start); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM usage_lifetime_dirty WHERE `+usageLifetimeScope, key...); err != nil {
			return err
		}
	}
}

func replayUsageLifetime(ctx context.Context, tx *sql.Tx, key []any, start int64) error {
	const batchSize = 256
	var batch [batchSize]lifetimeSample
	args := append(append([]any{}, key...), start, batchSize)
	for {
		args[len(key)] = start
		rows, err := tx.Query(`SELECT at,remaining,minutes,reset_at FROM usage_observations WHERE `+
			usageLifetimeScope+` AND at>=? ORDER BY at LIMIT ?`, args...)
		if err != nil {
			return err
		}
		n := 0
		for rows.Next() {
			p := &batch[n]
			if err := rows.Scan(&p.at, &p.balance, &p.minutes, &p.reset); err != nil {
				rows.Close()
				return err
			}
			n++
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		for _, p := range batch[:n] {
			if err := recordUsageLifetime(ctx, tx, key, p); err != nil {
				return err
			}
		}
		if n < batchSize || batch[n-1].at == math.MaxInt64 {
			return nil
		}
		start = batch[n-1].at + 1
	}
}

type lifetimeSample struct {
	at, minutes, reset int64
	balance            float64
}

func lifetimeInterval(a, b lifetimeSample) (used, seconds int64) {
	if a.at <= 0 || b.at <= a.at || b.minutes <= 0 || a.minutes != b.minutes ||
		a.reset != b.reset || b.reset <= b.at || b.balance > a.balance {
		return 0, 0
	}
	// Compare raw endpoints; round only the nonnegative interval contribution.
	// Use the same operations as the backfill so a correction can subtract it exactly.
	return int64(float64((a.balance-b.balance)*usageUnitsPerPoint) + 0.5), b.at - a.at
}

func recordUsageLifetime(ctx context.Context, tx *sql.Tx, key []any, p lifetimeSample) error {
	var head, previous lifetimeSample
	err := tx.QueryRowContext(ctx, `SELECT at,balance,minutes,reset_at,prev_at,prev_balance,prev_minutes,prev_reset_at
 FROM usage_lifetime_heads WHERE `+usageLifetimeScope, key...).Scan(
		&head.at, &head.balance, &head.minutes, &head.reset, &previous.at, &previous.balance, &previous.minutes, &previous.reset)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if p.at < head.at || p == head {
		// Rollbacks of the source clock and identical retries do not add coverage.
		return nil
	}
	if p.at == head.at {
		if used, seconds := lifetimeInterval(previous, head); seconds != 0 {
			args := append(append([]any{}, key...), head.minutes)
			if _, err = tx.ExecContext(ctx, `DELETE FROM usage_lifetime_totals WHERE `+usageLifetimeScope+` AND minutes=? AND seconds=?`, append(args, seconds)...); err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, `UPDATE usage_lifetime_totals SET used=used-?,seconds=seconds-? WHERE `+usageLifetimeScope+` AND minutes=?`, append([]any{used, seconds}, args...)...); err != nil {
				return err
			}
		}
	} else {
		previous = head
	}
	if used, seconds := lifetimeInterval(previous, p); seconds != 0 {
		// SQLite promotes overflowing integer arithmetic to REAL. The STRICT
		// integer columns reject that result and the transaction rolls back.
		args := append(append([]any{}, key...), p.minutes, used, seconds, previous.at)
		if _, err = tx.ExecContext(ctx, `INSERT INTO usage_lifetime_totals VALUES(?,?,?,?,?,?,?,?,?)
 ON CONFLICT(`+usageLifetimeKey+`,minutes) DO UPDATE SET used=used+excluded.used, seconds=seconds+excluded.seconds`, args...); err != nil {
			return err
		}
	}
	args := append(append([]any{}, key...), p.at, p.balance, p.minutes, p.reset, previous.at, previous.balance, previous.minutes, previous.reset)
	_, err = tx.ExecContext(ctx, `INSERT INTO usage_lifetime_heads VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)
 ON CONFLICT(`+usageLifetimeKey+`) DO UPDATE SET at=excluded.at,balance=excluded.balance,minutes=excluded.minutes,reset_at=excluded.reset_at,
 prev_at=excluded.prev_at,prev_balance=excluded.prev_balance,prev_minutes=excluded.prev_minutes,prev_reset_at=excluded.prev_reset_at`, args...)
	return err
}

func readUsageLifetime(db *sql.DB, key []any, minutes int64) (*usageLifetimeAverage, error) {
	var used int64
	var avg usageLifetimeAverage
	err := db.QueryRow(`SELECT used,seconds,since FROM usage_lifetime_totals WHERE `+usageLifetimeScope+` AND minutes=?`,
		append(append([]any{}, key...), minutes)...).Scan(&used, &avg.CoveredSeconds, &avg.Since)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	avg.PercentPerDay = float64(used) / usageUnitsPerPoint * 86400 / float64(avg.CoveredSeconds)
	return &avg, nil
}
