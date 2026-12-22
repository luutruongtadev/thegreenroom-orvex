package engine

import (
	"context"
	"encoding/xml"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Token is a read projection. Active waits are keyed by node in the acyclic runtime.
type Token struct{ ID, NodeID, Status string }

func (i Instance) Tokens() []Token {
	if i.Status == "completed" || i.Status == "cancelled" {
		return []Token{}
	}
	if len(i.Waits) == 0 {
		return []Token{{i.ID + "/0", i.Step, i.Status}}
	}
	out := []Token{}
	for _, w := range i.Waits {
		// Repeated side paths share their node: "Note#2" is on Note.
		out = append(out, Token{i.ID + "/" + w.Step, base(w.Step), w.Status})
	}
	return out
}

type ProcessStats struct {
	Process                                 string
	Version                                 int64
	Active, Incidents, Completed, Cancelled int
}

func (e *Engine) Processes(ctx context.Context, t string) ([]ProcessStats, error) {
	rows, err := e.db.Query(ctx, `SELECT d.process,d.version,
 count(*) FILTER(WHERE i.status NOT IN ('completed','cancelled')),
 count(*) FILTER(WHERE i.status='incident'),
 count(*) FILTER(WHERE i.status='completed'),
 count(*) FILTER(WHERE i.status='cancelled')
 FROM orvex_definitions d LEFT JOIN orvex_instances i USING(tenant,process,version)
 WHERE d.tenant=$1 GROUP BY d.process,d.version ORDER BY d.process,d.version DESC`, t)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[ProcessStats])
}

type NodeStats struct {
	NodeID            string
	Active, Incidents int
}
type Point struct {
	X float64 `xml:"x,attr"`
	Y float64 `xml:"y,attr"`
}
type Shape struct {
	ID     string `xml:"bpmnElement,attr"`
	Bounds struct {
		X      float64 `xml:"x,attr"`
		Y      float64 `xml:"y,attr"`
		Width  float64 `xml:"width,attr"`
		Height float64 `xml:"height,attr"`
	} `xml:"Bounds"`
}
type Edge struct {
	ID     string  `xml:"bpmnElement,attr"`
	Points []Point `xml:"waypoint"`
}
type Layout struct {
	Shapes []Shape `xml:"BPMNDiagram>BPMNPlane>BPMNShape"`
	Edges  []Edge  `xml:"BPMNDiagram>BPMNPlane>BPMNEdge"`
	Flows  []struct {
		ID     string `xml:"id,attr"`
		Source string `xml:"sourceRef,attr"`
		Target string `xml:"targetRef,attr"`
	} `xml:"process>sequenceFlow"`
}
type Graph struct {
	Nodes  []Node
	Layout *Layout
}

func (d Definition) graph() (Graph, error) {
	p, err := d.program()
	if err != nil {
		return Graph{}, err
	}
	var graph Graph
	for _, p := range p.All() {
		for _, s := range p.Plan().Steps {
			task := ""
			if s.Event() {
				task = s.AttachedTo
				for _, sc := range p.Plan().Scopes {
					if sc.ID == task {
						if task = ""; sc.Task {
							task = sc.Entry
						}
					}
				}
				if p.Step(task) == nil {
					task = ""
				}
			}
			kind := s.Kind
			if s.Signal {
				kind = map[string]string{"message": "signal", "boundaryMessage": "boundarySignal"}[kind]
				if kind == "" {
					kind = s.Kind
				}
			}
			graph.Nodes = append(graph.Nodes, Node{s.ID, s.Name, kind, s.Next, task})
		}
	}
	// Pass only geometry and connectivity to the viewer, never raw executable source.
	if strings.HasPrefix(strings.TrimSpace(d.Source), "<") {
		var layout Layout
		if xml.Unmarshal([]byte(d.Source), &layout) == nil && len(layout.Shapes) > 0 {
			graph.Layout = &layout
		}
	}
	return graph, nil
}

type Overview struct {
	Graph
	Counts []NodeStats
}

func (e *Engine) Overview(ctx context.Context, t string, v int64) (Overview, error) {
	d, err := e.Definition(ctx, t, v)
	if err != nil {
		return Overview{}, err
	}
	graph, err := d.graph()
	if err != nil {
		return Overview{}, err
	}
	rows, err := e.db.Query(ctx, `SELECT split_part(w.step,'#',1),count(*),count(*) FILTER(WHERE w.status='incident')
 FROM orvex_waits w JOIN orvex_instances i USING(tenant,id) WHERE i.tenant=$1 AND i.version=$2 GROUP BY 1`, t, v)
	if err != nil {
		return Overview{}, err
	}
	counts, err := pgx.CollectRows(rows, pgx.RowToStructByPos[NodeStats])
	return Overview{graph, counts}, err
}

type Run struct {
	ID, BusinessKey, Status string
	Revision                int64
	Started, Updated        time.Time
	Tokens                  []Token
}
type Page struct {
	Total int
	Items []Run
}

func (e *Engine) Runs(ctx context.Context, t string, v int64, node, status, search string, offset int) (Page, error) {
	rows, err := e.db.Query(ctx, `SELECT count(*) OVER(),i.id,i.business_key,i.status,i.revision,i.snapshot,h.recorded_at,last.recorded_at
 FROM orvex_instances i
 JOIN orvex_history h ON h.tenant=i.tenant AND h.id=i.id AND h.revision=1
 JOIN orvex_history last ON last.tenant=i.tenant AND last.id=i.id AND last.revision=i.revision
 WHERE i.tenant=$1 AND i.version=$2
 AND (($3='' AND ($4='' OR i.status=$4)) OR EXISTS (SELECT 1 FROM orvex_waits w WHERE w.tenant=i.tenant AND w.id=i.id AND ($3='' OR split_part(w.step,'#',1)=$3) AND ($4='' OR $4='active' OR w.status=$4)))
 AND ($5='' OR strpos(lower(i.business_key),lower($5))>0 OR strpos(i.id,$5)>0)
 ORDER BY last.recorded_at DESC,i.id LIMIT 25 OFFSET $6`, t, v, node, status, search, offset)
	if err != nil {
		return Page{}, err
	}
	var page Page
	page.Items, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (Run, error) {
		var raw []byte
		var i Instance
		var r Run
		err := row.Scan(&page.Total, &i.ID, &r.BusinessKey, &i.Status, &r.Revision, &raw, &r.Started, &r.Updated)
		if err != nil {
			return r, err
		}
		i, err = decodeInstance(raw)
		r.ID, r.Status, r.Tokens = i.ID, i.Status, i.Tokens()
		return r, err
	})
	return page, err
}

type Daily struct {
	Day                string
	Started, Completed int
}

func (e *Engine) Trend(ctx context.Context, t string) ([]Daily, error) {
	rows, err := e.db.Query(ctx, `WITH days AS (
 SELECT (now() AT TIME ZONE 'UTC')::date - n AS day FROM generate_series(0,6) n
 )
 SELECT to_char(day,'YYYY-MM-DD'),count(*) FILTER(WHERE revision=1),
 count(*) FILTER(WHERE snapshot->>'Status'='completed')
 FROM days LEFT JOIN orvex_history ON tenant=$1 AND recorded_at>=day::timestamp AT TIME ZONE 'UTC'
 AND recorded_at<(day+1)::timestamp AT TIME ZONE 'UTC'
 GROUP BY day ORDER BY day`, t)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Daily])
}
