package engine

import (
	"context"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/ir"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/verify"
)

// Policy is supplied by the host, never by a workflow author.
type Policy struct {
	Approval string
	Workers  []string
}

// OpenWithPolicies copies the host configuration before accepting requests.
func OpenWithPolicies(ctx context.Context, url string, policies map[string]Policy) (*Engine, error) {
	e, err := Open(ctx, url)
	if err != nil {
		return nil, err
	}
	e.policies = map[string]Policy{}
	for t, p := range policies {
		p.Workers = slices.Clone(p.Workers)
		e.policies[t] = p
	}
	return e, nil
}

// Propagate reachability without approval in topological order. Treat every
// branch as feasible so an untested guard cannot conceal a bypass.
func (p Policy) check(program verify.Program) error {
	for _, part := range program.All() {
		for _, n := range part.Plan().Steps {
			if n.Kind == "serviceTask" && p.Workers != nil && !slices.Contains(p.Workers, n.Worker) {
				return fmt.Errorf("%s: worker %q forbidden by host policy", n.ID, n.Worker)
			}
		}
	}
	nodes := program.Plan().Steps
	unapproved := map[string]bool{nodes[0].ID: true}
	for _, n := range nodes {
		if p.Approval == "" || !unapproved[n.ID] {
			continue
		}
		// A subscription can fire before its owner completes the approval.
		if n.ID == nodes[0].ID {
			for _, event := range program.Events(program.Process()) {
				unapproved[event.ID] = true
			}
		}
		if scope := program.Opens(n.ID); scope != "" {
			for _, event := range program.Events(scope) {
				unapproved[event.ID] = true
			}
		}
		if n.Boundary != "" {
			unapproved[n.Boundary] = true
		}
		if n.Kind == "userTask" && n.ID == p.Approval {
			continue
		}
		// A called process could do anything a job can.
		if n.Kind == "serviceTask" || n.Kind == "callActivity" || n.Kind == "throwSignal" || n.Kind == "endEvent" {
			return fmt.Errorf("%s: every path must first visit human step %q", n.ID, p.Approval)
		}
		for _, id := range n.Next {
			unapproved[id] = true
		}
	}
	return nil
}

func (e *Engine) Versions(ctx context.Context, tenant, process string) ([]Deployment, error) {
	rows, err := e.db.Query(ctx, "SELECT process,version FROM orvex_definitions WHERE tenant=$1 AND process=$2 ORDER BY version DESC", tenant, process)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Deployment])
}
func (e *Engine) Definition(ctx context.Context, tenant string, version int64) (Definition, error) {
	var d Definition
	err := e.db.QueryRow(ctx, "SELECT definition FROM orvex_definitions WHERE tenant=$1 AND version=$2", tenant, version).Scan(&d)
	return d, err
}

type actorKey struct{}
type groupsKey struct{}
type supervisorKey struct{}
type membership struct {
	names []string
	all   bool
}

// WithGroups sets the caller's candidate groups. all matches every group and
// is meant only for local development.
func WithGroups(ctx context.Context, groups []string, all bool) context.Context {
	return context.WithValue(ctx, groupsKey{}, membership{groups, all})
}

// WithSupervisor lets the caller release or reassign any user task.
func WithSupervisor(ctx context.Context) context.Context {
	return context.WithValue(ctx, supervisorKey{}, true)
}

// Caller returns the subject and groups stored in ctx.
func Caller(ctx context.Context) (string, []string) {
	actor, _ := ctx.Value(actorKey{}).(string)
	g, _ := ctx.Value(groupsKey{}).(membership)
	return actor, g.names
}

func WithActor(ctx context.Context, subject string) context.Context {
	return context.WithValue(ctx, actorKey{}, subject)
}

// Validate checks a draft against the same compiler and host policy as Deploy.
// Check compiles d with the rules Deploy applies, without a database or
// tenant policies, and returns the execution plan.
func (d Definition) Check() (*ir.Plan, error) {
	p, err := d.program()
	if err != nil {
		return nil, err
	}
	return p.Plan(), nil
}

func (e *Engine) Validate(tenant string, d Definition) (string, error) {
	p, err := d.program()
	if err != nil {
		return "", err
	}
	if e != nil {
		if err = e.policies[tenant].check(p); err != nil {
			return "", err
		}
	}
	return p.Plan().Process, nil
}
