package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

// Activity is one thing an agent worker did while it held a job: a model
// call, a tool call, a file or memory access, a subagent or a note.
// Workers report an activity when it starts and again when it ends, under
// the same ID. Parent nests it under another activity of the same attempt,
// which is how a subagent's own calls appear beneath it.
type Activity struct {
	ID, Parent, Kind, Name, Status string
	Started                        time.Time
	Finished                       *time.Time `json:",omitempty"`
	InputTokens, OutputTokens      int64      `json:",omitempty"`
	// CostMicros is the cost in millionths of the account currency.
	CostMicros int64 `json:",omitempty"`
	// Attributes hold small metadata such as model, path, mode or key.
	Attributes map[string]any `json:",omitempty"`
	Error      string         `json:",omitempty"`
	// Input and Output are stored only with ORVEX_CAPTURE_AGENT_CONTENT=1.
	Input  any `json:",omitempty"`
	Output any `json:",omitempty"`
	// Set by the engine when read back.
	Step     string `json:",omitempty"`
	Revision int64  `json:",omitempty"`
	Seq      int64  `json:",omitempty"`
}

var (
	activityKinds  = map[string]bool{"model": true, "tool": true, "file": true, "memory": true, "subagent": true, "note": true}
	activityStatus = map[string]bool{"running": true, "ok": true, "error": true}
)

const (
	maxActivityBatch   = 100
	maxActivitiesInJob = 2000
	maxActivityText    = 200
	maxActivityError   = 1024
	maxAttributeBytes  = 16 << 10
	maxContentBytes    = 64 << 10
)

func (a *Activity) validate() error {
	if a.ID == "" || len(a.ID) > maxActivityText || a.Parent == a.ID || len(a.Parent) > maxActivityText {
		return fmt.Errorf("activity id (1–%d bytes) required and must differ from its parent", maxActivityText)
	}
	if !activityKinds[a.Kind] {
		return fmt.Errorf("%s: kind must be model, tool, file, memory, subagent or note", a.ID)
	}
	if !activityStatus[a.Status] {
		return fmt.Errorf("%s: status must be running, ok or error", a.ID)
	}
	if a.Name == "" || len(a.Name) > maxActivityText || !utf8.ValidString(a.Name) {
		return fmt.Errorf("%s: name (1–%d bytes) required", a.ID, maxActivityText)
	}
	if a.Started.IsZero() || a.Finished != nil && a.Finished.Before(a.Started) {
		return fmt.Errorf("%s: started required, and finished cannot precede it", a.ID)
	}
	if a.Status == "running" && a.Finished != nil || a.Status != "running" && a.Finished == nil {
		return fmt.Errorf("%s: a running activity has no finish time and a finished one needs it", a.ID)
	}
	if a.InputTokens < 0 || a.OutputTokens < 0 || a.CostMicros < 0 {
		return fmt.Errorf("%s: usage cannot be negative", a.ID)
	}
	if len(a.Error) > maxActivityError {
		a.Error = a.Error[:maxActivityError]
	}
	return nil
}

// ReportActivity records agent activities for the job the lease holds. It
// does not renew the lease. A lost or expired lease is rejected like a
// heartbeat, so a superseded attempt cannot write into the current one.
func (e *Engine) ReportActivity(ctx context.Context, t, id string, c Command, acts []Activity) (int, error) {
	if c.Step == "" || c.Lease == "" {
		return 0, fmt.Errorf("step, revision and lease required")
	}
	if len(acts) == 0 || len(acts) > maxActivityBatch {
		return 0, fmt.Errorf("send 1 to %d activities", maxActivityBatch)
	}
	rows, err := activityRows(acts)
	if err != nil {
		return 0, err
	}
	err = pgx.BeginFunc(ctx, e.db, func(tx pgx.Tx) error {
		if err := gate(ctx, tx, t, "activity"); err != nil {
			return err
		}
		if err := leaseHeld(ctx, tx, t, id, c); err != nil {
			return err
		}
		// Serialize writers of one attempt so the count and parents hold.
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,2))", fmt.Sprintf("%s/%s/%s/%d", t, id, c.Step, c.Revision)); err != nil {
			return err
		}
		var count int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM orvex_activities WHERE tenant=$1 AND id=$2 AND step=$3 AND revision=$4", t, id, c.Step, c.Revision).Scan(&count); err != nil {
			return err
		}
		for _, r := range rows {
			if r.Parent != "" {
				// A parent must already exist, so parents never form a cycle.
				var known bool
				if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM orvex_activities WHERE tenant=$1 AND id=$2 AND step=$3 AND revision=$4 AND activity=$5)", t, id, c.Step, c.Revision, r.Parent).Scan(&known); err != nil {
					return err
				}
				if !known {
					return fmt.Errorf("%s: unknown parent %q, report the parent first", r.ID, r.Parent)
				}
			}
			// Identity, parent, kind and start are fixed by the first report.
			tag, err := tx.Exec(ctx, upsertActivity,
				t, id, c.Step, c.Revision, r.ID, r.Parent, r.Kind, r.Name, r.Status, r.Started, r.Finished,
				r.InputTokens, r.OutputTokens, r.CostMicros, r.attributes, r.Error, r.content)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				return fmt.Errorf("%w: %s already finished or changed its parent or kind", ErrConflict, r.ID)
			}
			count++
		}
		// Updates were counted too; recount only if that crossed the limit.
		if count > maxActivitiesInJob {
			if err := tx.QueryRow(ctx, "SELECT count(*) FROM orvex_activities WHERE tenant=$1 AND id=$2 AND step=$3 AND revision=$4", t, id, c.Step, c.Revision).Scan(&count); err != nil {
				return err
			}
			if count > maxActivitiesInJob {
				return fmt.Errorf("%w: at most %d activities per job attempt", ErrLimit, maxActivitiesInJob)
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	// The activities are kept either way: they show what overspent.
	if err := e.enforceBudget(ctx, t, id, c); err != nil {
		return len(rows), err
	}
	return len(rows), nil
}

// Activities returns the activities of an instance changed after seq, in
// the order they were written. Pass 0 for all of them.
func (e *Engine) Activities(ctx context.Context, t, id string, after int64) ([]Activity, error) {
	if _, err := e.Get(ctx, t, id); err != nil {
		return nil, err
	}
	rows, err := e.db.Query(ctx, `SELECT step,revision,activity,parent,kind,name,status,started,finished,
 input_tokens,output_tokens,cost_micros,attributes,error,content,seq
 FROM orvex_activities WHERE tenant=$1 AND id=$2 AND seq>$3 ORDER BY seq LIMIT 5000`, t, id, after)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Activity, error) {
		var a Activity
		var attrs, content []byte
		err := r.Scan(&a.Step, &a.Revision, &a.ID, &a.Parent, &a.Kind, &a.Name, &a.Status, &a.Started, &a.Finished,
			&a.InputTokens, &a.OutputTokens, &a.CostMicros, &attrs, &a.Error, &content, &a.Seq)
		if err != nil {
			return a, err
		}
		return a, a.decode(attrs, content)
	})
}

// leaseHeld checks that c names the current, unexpired lease of a job and
// keeps the job from completing until tx ends.
func leaseHeld(ctx context.Context, tx pgx.Tx, t, id string, c Command) error {
	var held bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM orvex_waits WHERE tenant=$1 AND id=$2 AND step=$3 AND revision=$4
 AND status='job' AND lease=$5 AND expires>clock_timestamp() FOR SHARE)`, t, id, c.Step, c.Revision, c.Lease).Scan(&held); err != nil {
		return err
	}
	if !held {
		return ErrConflict
	}
	return nil
}

// Identity, parent, kind and start are fixed by the first report, and a
// finished activity never changes.
const upsertActivity = `INSERT INTO orvex_activities(tenant,id,step,revision,activity,parent,kind,name,status,started,finished,
 input_tokens,output_tokens,cost_micros,attributes,error,content)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)
 ON CONFLICT (tenant,id,step,revision,activity) DO UPDATE SET name=EXCLUDED.name,status=EXCLUDED.status,finished=EXCLUDED.finished,
 input_tokens=EXCLUDED.input_tokens,output_tokens=EXCLUDED.output_tokens,cost_micros=EXCLUDED.cost_micros,
 attributes=orvex_activities.attributes||EXCLUDED.attributes,error=EXCLUDED.error,content=coalesce(EXCLUDED.content,orvex_activities.content),
 seq=nextval('orvex_activity_seq')
 WHERE orvex_activities.status='running' AND orvex_activities.parent=EXCLUDED.parent AND orvex_activities.kind=EXCLUDED.kind`

type activityRow struct {
	Activity
	attributes, content []byte
}

// activityRows checks activities and encodes what the database stores.
func activityRows(acts []Activity) ([]activityRow, error) {
	capture := os.Getenv("ORVEX_CAPTURE_AGENT_CONTENT") == "1"
	rows := make([]activityRow, len(acts))
	for n, a := range acts {
		if err := a.validate(); err != nil {
			return nil, err
		}
		r := activityRow{Activity: a, attributes: []byte("{}")}
		if len(a.Attributes) > 0 {
			raw, err := json.Marshal(a.Attributes)
			if err != nil || len(raw) > maxAttributeBytes {
				return nil, fmt.Errorf("%s: attributes must be JSON up to %d bytes", a.ID, maxAttributeBytes)
			}
			r.attributes = raw
		}
		if capture && (a.Input != nil || a.Output != nil) {
			raw, err := json.Marshal(map[string]any{"Input": a.Input, "Output": a.Output})
			if err != nil || len(raw) > maxContentBytes {
				return nil, fmt.Errorf("%s: input and output must be JSON up to %d bytes", a.ID, maxContentBytes)
			}
			r.content = raw
		}
		rows[n] = r
	}
	return rows, nil
}

// ImportActivities records what an agent did in a job attempt from its
// trace. Traces arrive in batches, often after the job ended and with
// children before their parents, so it needs no lease: only an attempt
// that was really claimed. Activities already finished stay as they are.
func (e *Engine) ImportActivities(ctx context.Context, t, id, step string, revision int64, acts []Activity) error {
	rows, err := activityRows(acts)
	if err != nil {
		return err
	}
	var lease string
	ids := []string{}
	err = pgx.BeginFunc(ctx, e.db, func(tx pgx.Tx) error {
		if err := gate(ctx, tx, t, "activity"); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,2))", fmt.Sprintf("%s/%s/%s/%d", t, id, step, revision)); err != nil {
			return err
		}
		var claimed bool
		var count int
		err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM orvex_lease_audit WHERE tenant=$1 AND id=$2 AND revision=$4 AND action='claim')
 AND EXISTS(SELECT 1 FROM orvex_history h CROSS JOIN LATERAL jsonb_array_elements(CASE jsonb_typeof(h.snapshot->'Waits') WHEN 'array' THEN h.snapshot->'Waits' ELSE '[]' END) w
  WHERE h.tenant=$1 AND h.id=$2 AND h.revision=$4 AND w->>'Step'=$3 AND w->>'Status'='job'),
 (SELECT count(*) FROM orvex_activities WHERE tenant=$1 AND id=$2 AND step=$3 AND revision=$4),
 coalesce((SELECT lease FROM orvex_waits WHERE tenant=$1 AND id=$2 AND step=$3 AND revision=$4 AND status='job' AND expires>clock_timestamp()),'')`,
			t, id, step, revision).Scan(&claimed, &count, &lease)
		if err != nil {
			return err
		}
		if !claimed {
			return fmt.Errorf("%w: no worker claimed %s of %s at revision %d", ErrConflict, step, id, revision)
		}
		if count+len(rows) > maxActivitiesInJob {
			return fmt.Errorf("%w: at most %d activities per job attempt", ErrLimit, maxActivitiesInJob)
		}
		for _, r := range rows {
			if _, err := tx.Exec(ctx, upsertActivity, t, id, step, revision, r.ID, r.Parent, r.Kind, r.Name, r.Status, r.Started, r.Finished,
				r.InputTokens, r.OutputTokens, r.CostMicros, r.attributes, r.Error, r.content); err != nil {
				return err
			}
			ids = append(ids, r.ID)
		}
		// They came from a trace: exporting them would send it twice.
		_, err = tx.Exec(ctx, "UPDATE orvex_activities SET exported=true WHERE tenant=$1 AND id=$2 AND step=$3 AND revision=$4 AND activity=ANY($5)", t, id, step, revision, ids)
		return err
	})
	if err != nil || lease == "" {
		return err
	}
	// The job still runs: its budget holds for traced agents too.
	if err := e.enforceBudget(ctx, t, id, Command{Step: step, Revision: revision, Lease: lease}); err != nil && !errors.Is(err, ErrConflict) {
		return err
	}
	return nil
}

// Traced is a finished activity with the instance it belongs to.
type Traced struct {
	Tenant, ID, BusinessKey, Process string
	Version                          int64
	Activity
}

// ExportActivities hands finished activities that were not exported yet to
// send, and marks them once it succeeds. Several engines may export at
// once; each activity goes to one of them. It reports how many were sent.
func (e *Engine) ExportActivities(ctx context.Context, limit int, send func([]Traced) error) (int, error) {
	n := 0
	err := pgx.BeginFunc(ctx, e.db, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT a.tenant,a.id,i.business_key,i.process,i.version,a.step,a.revision,a.activity,a.parent,a.kind,a.name,a.status,a.started,a.finished,
 a.input_tokens,a.output_tokens,a.cost_micros,a.attributes,a.error,a.content,a.seq
 FROM orvex_activities a JOIN orvex_instances i USING(tenant,id)
 WHERE NOT a.exported AND a.status<>'running' ORDER BY a.seq LIMIT $1 FOR UPDATE OF a SKIP LOCKED`, limit)
		if err != nil {
			return err
		}
		batch, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Traced, error) {
			var a Traced
			var attrs, content []byte
			err := r.Scan(&a.Tenant, &a.ID, &a.BusinessKey, &a.Process, &a.Version, &a.Step, &a.Revision, &a.Activity.ID, &a.Parent, &a.Kind, &a.Name, &a.Status, &a.Started, &a.Finished,
				&a.InputTokens, &a.OutputTokens, &a.CostMicros, &attrs, &a.Error, &content, &a.Seq)
			if err != nil {
				return a, err
			}
			return a, a.decode(attrs, content)
		})
		if err != nil || len(batch) == 0 {
			return err
		}
		if err := send(batch); err != nil {
			return err
		}
		seqs := make([]int64, len(batch))
		for k, a := range batch {
			seqs[k] = a.Seq
		}
		n = len(batch)
		_, err = tx.Exec(ctx, "UPDATE orvex_activities SET exported=true WHERE NOT exported AND seq=ANY($1)", seqs)
		return err
	})
	return n, err
}

// SkipOldActivities marks what finished before since as exported, so that
// turning export on does not send the whole history.
func (e *Engine) SkipOldActivities(ctx context.Context, since time.Time) error {
	_, err := e.db.Exec(ctx, "UPDATE orvex_activities SET exported=true WHERE NOT exported AND status<>'running' AND finished<$1", since)
	return err
}

func (a *Activity) decode(attrs, content []byte) error {
	if err := json.Unmarshal(attrs, &a.Attributes); err != nil {
		return err
	}
	if len(a.Attributes) == 0 {
		a.Attributes = nil
	}
	if content != nil {
		var c struct{ Input, Output any }
		if err := json.Unmarshal(content, &c); err != nil {
			return err
		}
		a.Input, a.Output = c.Input, c.Output
	}
	return nil
}
