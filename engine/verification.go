package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/aieval"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/verify"
)

type VerificationInput struct {
	Name, Baseline string
	Request        verify.Request
}
type VerificationSummary struct {
	ID, Name, Actor, Baseline string
	Created                   time.Time
	Violations, Changed       int
	Coverage                  json.RawMessage
	Reviewer, Reason          string
	Reviewed                  *time.Time
	Approved                  *bool
}
type Verification struct {
	VerificationSummary
	Request, Report json.RawMessage
}
type VerificationReview struct {
	Approved *bool
	Reason   string
}

func (e *Engine) SaveVerification(ctx context.Context, t, _ string, in VerificationInput) (string, error) {
	actor, _ := Caller(ctx)
	in.Name = strings.TrimSpace(in.Name)
	if actor == "" || in.Name == "" || len(in.Name) > 150 {
		return "", fmt.Errorf("actor and suite name (max 150 bytes) required")
	}
	if in.Baseline != "" {
		var raw []byte
		err := e.db.QueryRow(ctx, `SELECT request->'After' FROM orvex_verify_runs JOIN orvex_verify_reviews USING(tenant,id)
 WHERE tenant=$1 AND id=$2 AND name=$3 AND approved`, t, in.Baseline, in.Name).Scan(&raw)
		if err != nil {
			return "", err
		}
		in.Request.Before = verify.Source{}
		if err = json.Unmarshal(raw, &in.Request.Before); err != nil {
			return "", err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	report, err := verify.Compare(ctx, in.Request)
	if err != nil {
		return "", err
	}
	if err := aieval.Complete(ctx, &in.Request, &report, nil); err != nil {
		return "", err
	}
	id := uuid.NewString()
	_, err = e.db.Exec(ctx, `INSERT INTO orvex_verify_runs(tenant,id,name,actor,baseline,request,report)
 VALUES($1,$2,$3,$4,nullif($5,''),$6,$7)`, t, id, in.Name, actor, in.Baseline, in.Request, report)
	return id, err
}

const verificationFields = `id,name,actor,coalesce(baseline,''),created,(report->>'Violations')::int,(report->>'Changed')::int,
report->'Coverage',coalesce(reviewer,''),coalesce(reason,''),reviewed,approved`
const verificationFrom = ` FROM orvex_verify_runs LEFT JOIN orvex_verify_reviews USING(tenant,id) WHERE tenant=$1`

func (v *VerificationSummary) fields() []any {
	return []any{&v.ID, &v.Name, &v.Actor, &v.Baseline, &v.Created, &v.Violations, &v.Changed, &v.Coverage, &v.Reviewer, &v.Reason, &v.Reviewed, &v.Approved}
}
func (e *Engine) VerificationHistory(ctx context.Context, t, name string) ([]VerificationSummary, error) {
	rows, err := e.db.Query(ctx, "SELECT "+verificationFields+verificationFrom+" AND ($2='' OR name=$2) ORDER BY created DESC,id LIMIT 50", t, name)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (VerificationSummary, error) {
		var v VerificationSummary
		err := row.Scan(v.fields()...)
		return v, err
	})
}
func (e *Engine) Verification(ctx context.Context, t, id string) (Verification, error) {
	var v Verification
	err := e.db.QueryRow(ctx, "SELECT "+verificationFields+",request,report"+verificationFrom+" AND id=$2", t, id).Scan(append(v.fields(), &v.Request, &v.Report)...)
	return v, err
}
func (e *Engine) ReviewVerification(ctx context.Context, t, id string, in VerificationReview) (string, error) {
	actor, _ := Caller(ctx)
	if actor == "" || in.Approved == nil || strings.TrimSpace(in.Reason) == "" || len(in.Reason) > 4096 {
		return "", fmt.Errorf("reviewer, decision and reason required")
	}
	tag, err := e.db.Exec(ctx, `INSERT INTO orvex_verify_reviews(tenant,id,reviewer,approved,reason)
 SELECT tenant,id,$3,$4,$5 FROM orvex_verify_runs WHERE tenant=$1 AND id=$2 AND actor<>$3 AND
 (NOT $4::boolean OR (report->>'Violations')::int=0) ON CONFLICT DO NOTHING`, t, id, actor, *in.Approved, in.Reason)
	if err != nil {
		return "", err
	}
	if tag.RowsAffected() != 1 {
		return "", fmt.Errorf("%w: need a different reviewer, pending run and zero violations for approval", ErrConflict)
	}
	return id, nil
}
