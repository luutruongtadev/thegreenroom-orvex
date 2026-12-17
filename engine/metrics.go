package engine

import "context"

type Metrics struct {
	Active, Completed, Incidents, Jobs, Expired, Overdue, Pending int64
}

func (e *Engine) Metrics(ctx context.Context, t string) (Metrics, error) {
	var m Metrics
	err := e.db.QueryRow(ctx, `SELECT
 (SELECT count(*) FROM orvex_instances WHERE tenant=$1 AND status NOT IN ('completed','cancelled')),
 (SELECT count(*) FROM orvex_instances WHERE tenant=$1 AND status='completed'),
 count(*) FILTER(WHERE status='incident'),
 count(*) FILTER(WHERE status='job' AND lease IS NULL),
 count(*) FILTER(WHERE expires<=now()),
 count(*) FILTER(WHERE due<=now() OR deadline<=now()),
 (SELECT count(*) FROM orvex_outbox WHERE tenant=$1 AND delivered IS NULL)
 FROM orvex_waits WHERE tenant=$1`, t).Scan(&m.Active, &m.Completed, &m.Incidents, &m.Jobs, &m.Expired, &m.Overdue, &m.Pending)
	return m, err
}
