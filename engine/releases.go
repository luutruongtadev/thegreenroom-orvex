package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

type Release struct {
	Environment                 string
	Version, Previous, Revision int64
	Actor, Reason               string
	Rollback                    bool
	At                          time.Time
}
type ReleaseRequest struct {
	Process                   string
	Version, ExpectedRevision int64
	Reason                    string
	Rollback                  bool
}
type ReleaseStart struct {
	Process, BusinessKey string
	Variables            map[string]any
}

var predecessor = map[string]string{"dev": "", "staging": "dev", "production": "staging"}

func (e *Engine) Releases(ctx context.Context, t, process string) ([]Release, error) {
	// Include each current head even when one environment has a long history.
	rows, err := e.db.Query(ctx, `SELECT environment,version,previous,revision,actor,reason,rollback,recorded_at
 FROM (SELECT *,row_number() OVER(PARTITION BY environment ORDER BY revision DESC) n
 FROM orvex_releases WHERE tenant=$1 AND process=$2) r WHERE n<=50 ORDER BY revision DESC`, t, process)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Release])
}

func (e *Engine) Publish(ctx context.Context, t, env string, r ReleaseRequest) (Release, error) {
	var out Release
	from, valid := predecessor[env]
	if !valid || strings.TrimSpace(r.Reason) == "" || len(r.Reason) > 512 || r.Process == "" || r.ExpectedRevision < 0 {
		return out, fmt.Errorf("expected environment, process, current revision and reason (1–512 bytes)")
	}
	err := pgx.BeginFunc(ctx, e.db, func(tx pgx.Tx) error {
		if err := gate(ctx, tx, t, "release"); err != nil {
			return err
		}
		// Lock across all three heads, including first publication with no row yet.
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,1))", t+"/"+r.Process); err != nil {
			return err
		}
		head := func(name string) (Release, error) {
			var h Release
			err := tx.QueryRow(ctx, "SELECT version,previous,revision FROM orvex_releases WHERE tenant=$1 AND process=$2 AND environment=$3 ORDER BY revision DESC LIMIT 1", t, r.Process, name).Scan(&h.Version, &h.Previous, &h.Revision)
			if errors.Is(err, pgx.ErrNoRows) {
				err = nil
			}
			return h, err
		}
		h, err := head(env)
		if err != nil {
			return err
		}
		if h.Revision != r.ExpectedRevision {
			return ErrConflict
		}
		if r.Rollback {
			if h.Previous == 0 || r.Version != h.Previous {
				return ErrConflict
			}
		} else if from != "" {
			parent, err := head(from)
			if err != nil {
				return err
			}
			if parent.Version != r.Version {
				return ErrConflict
			}
		}
		if r.Version <= 0 || r.Version == h.Version {
			return ErrConflict
		}
		var d Definition
		if err = tx.QueryRow(ctx, "SELECT definition FROM orvex_definitions WHERE tenant=$1 AND process=$2 AND version=$3", t, r.Process, r.Version).Scan(&d); err != nil {
			return err
		}
		if _, err = e.Validate(t, d); err != nil {
			return err
		}
		if env == "production" && !r.Rollback && os.Getenv("ORVEX_REQUIRE_VERIFY") == "1" {
			if err := requireVerification(ctx, tx, t, r.Process, d, h.Version); err != nil {
				return err
			}
		}
		actor, _ := Caller(ctx)
		out = Release{Environment: env, Version: r.Version, Previous: h.Version, Actor: actor, Reason: strings.TrimSpace(r.Reason), Rollback: r.Rollback}
		err = tx.QueryRow(ctx, `INSERT INTO orvex_releases(tenant,process,environment,version,previous,actor,reason,rollback)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8) RETURNING revision,recorded_at`, t, r.Process, env, r.Version, h.Version, actor, out.Reason, r.Rollback).Scan(&out.Revision, &out.At)
		if err != nil || env != "production" {
			return err
		}
		return e.reschedule(ctx, tx, t, r.Process)
	})
	return out, err
}

// Resolve once at request time. A concurrent promotion cannot change the
// selected definition during Start or move an existing instance.
func (e *Engine) StartReleased(ctx context.Context, t, env string, r ReleaseStart) (Instance, error) {
	var v int64
	err := e.db.QueryRow(ctx, "SELECT version FROM orvex_releases WHERE tenant=$1 AND process=$2 AND environment=$3 ORDER BY revision DESC LIMIT 1", t, r.Process, env).Scan(&v)
	if err != nil {
		return Instance{}, err
	}
	return e.Start(ctx, t, StartRequest{Deployment: Deployment{Process: r.Process, Version: v}, BusinessKey: r.BusinessKey, Variables: r.Variables})
}

func (e *Engine) Ready(ctx context.Context) error {
	var ok bool
	err := e.db.QueryRow(ctx, `SELECT to_regclass('orvex_instances') IS NOT NULL AND to_regclass('orvex_waits') IS NOT NULL AND to_regclass('orvex_releases') IS NOT NULL AND NOT pg_is_in_recovery() AND current_setting('transaction_read_only')='off'`).Scan(&ok)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("database unavailable for writes")
	}
	return nil
}

// requireVerification blocks a production release that no second person has
// approved in Verify. The approved run must compare the exact candidate
// (After) against the definition production runs now (Before). A run against
// any other baseline says nothing about this change. The first production
// release has no baseline, so only the candidate is matched. Rollbacks are
// exempt: they restore a version that already shipped.
func requireVerification(ctx context.Context, tx pgx.Tx, t, process string, candidate Definition, current int64) error {
	var baseline *string
	// What agents may do is part of the release. When the action rules
	// differ from production's, the approved run must have tested them.
	rules, err := candidate.actionRules()
	if err != nil {
		return err
	}
	rulesChanged := rules != "{}"
	if current != 0 {
		var d Definition
		if err := tx.QueryRow(ctx, "SELECT definition FROM orvex_definitions WHERE tenant=$1 AND process=$2 AND version=$3", t, process, current).Scan(&d); err != nil {
			return err
		}
		baseline = &d.Source
		before, err := d.actionRules()
		if err != nil {
			return err
		}
		rulesChanged = before != rules
	}
	var ok bool
	err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM orvex_verify_runs r JOIN orvex_verify_reviews v USING(tenant,id)
 WHERE r.tenant=$1 AND v.approved AND (r.report->>'Violations')::int=0
 AND r.request->'After'->>'Format'=$2 AND r.request->'After'->>'Source'=$3
 AND ($4::text IS NULL OR r.request->'Before'->>'Source'=$4)
 AND (NOT $5::boolean OR jsonb_array_length(coalesce(r.report->'Actions','[]'::jsonb))>0))`,
		t, candidate.Format, candidate.Source, baseline, rulesChanged).Scan(&ok)
	if err != nil {
		return err
	}
	if !ok {
		if rulesChanged {
			return fmt.Errorf("%w: production needs an approved Verify run comparing this version with the one now in production, with action cases because its action rules changed", ErrConflict)
		}
		return fmt.Errorf("%w: production needs an approved Verify run comparing this version with the one now in production", ErrConflict)
	}
	return nil
}
