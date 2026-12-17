package engine

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
)

var ErrLocked = errors.New("tenant or account locked")
var ErrLimit = errors.New("tenant resource limit reached")
var tenantID = regexp.MustCompile("^[a-zA-Z0-9_-]{1,64}$")

type Tenant struct {
	ID, Name               string
	Locked                 bool
	MaxActive, MaxVersions int
}
type Summary struct {
	Tenant
	Active, Versions, Human, Jobs, Incidents, Completed int
}
type Member struct {
	Subject  string
	Roles    []string
	Disabled bool
	// Groups replaces the token groups claim when not nil.
	Groups []string
}

func (e *Engine) SaveTenant(ctx context.Context, t Tenant, create bool) (Tenant, error) {
	t.Name = strings.TrimSpace(t.Name)
	if !tenantID.MatchString(t.ID) || t.Name == "" || len(t.Name) > 160 || t.MaxActive < 0 || t.MaxVersions < 0 {
		return t, fmt.Errorf("invalid tenant ID, name or limits")
	}
	sql := "UPDATE orvex_tenants SET name=$2,locked=$3,max_active=$4,max_versions=$5 WHERE id=$1"
	if create {
		sql = "INSERT INTO orvex_tenants(id,name,locked,max_active,max_versions) VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING"
	}
	result, err := e.db.Exec(ctx, sql, t.ID, t.Name, t.Locked, t.MaxActive, t.MaxVersions)
	if err == nil && result.RowsAffected() == 0 {
		return t, ErrConflict
	}
	return t, err
}

func (e *Engine) Tenants(ctx context.Context, only string) ([]Summary, error) {
	rows, err := e.db.Query(ctx, `SELECT t.id,t.name,t.locked,t.max_active,t.max_versions,
 count(*) FILTER(WHERE i.status NOT IN ('completed','cancelled')),
 (SELECT count(*) FROM orvex_definitions d WHERE d.tenant=t.id),
 count(*) FILTER(WHERE i.status='human'), count(*) FILTER(WHERE i.status IN ('job','retry')),
 count(*) FILTER(WHERE i.status='incident'),count(*) FILTER(WHERE i.status='completed')
 FROM orvex_tenants t LEFT JOIN orvex_instances i ON i.tenant=t.id
 WHERE $1='' OR t.id=$1 GROUP BY t.id ORDER BY t.id!='demo',t.id`, only)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Summary])
}

func (e *Engine) Members(ctx context.Context, t string) ([]Member, error) {
	rows, err := e.db.Query(ctx, "SELECT subject,roles,disabled,groups FROM orvex_members WHERE tenant=$1 ORDER BY subject", t)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Member])
}
func (e *Engine) SaveMember(ctx context.Context, t string, m Member) (Member, error) {
	if strings.TrimSpace(m.Subject) == "" || len(m.Subject) > 512 {
		return m, fmt.Errorf("invalid subject")
	}
	if m.Roles == nil {
		m.Roles = []string{}
	}
	for _, r := range m.Roles {
		if !slices.Contains([]string{"admin", "operator", "approver", "starter", "worker", "publisher", "designer", "verify-reviewer"}, r) {
			return m, fmt.Errorf("unknown role %q", r)
		}
	}
	for i, g := range m.Groups {
		if g == "" || len(g) > 256 || g != strings.TrimSpace(g) || strings.ContainsAny(g, ",=") || slices.Contains(m.Groups[:i], g) {
			return m, fmt.Errorf("invalid or duplicate group %q", g)
		}
	}
	_, err := e.db.Exec(ctx, `INSERT INTO orvex_members(tenant,subject,roles,disabled,groups) VALUES($1,$2,$3,$4,$5)
 ON CONFLICT(tenant,subject) DO UPDATE SET roles=excluded.roles,disabled=excluded.disabled,groups=excluded.groups`, t, m.Subject, m.Roles, m.Disabled, m.Groups)
	return m, err
}

// An explicit database assignment replaces token roles, including an empty set.
func (e *Engine) Roles(ctx context.Context, t, subject string, claims []string) ([]string, error) {
	roles, _, err := e.Access(ctx, t, subject, claims, nil)
	return roles, err
}

// Access resolves roles and candidate groups. A member record replaces the
// token roles; its groups replace the token groups unless they are NULL.
func (e *Engine) Access(ctx context.Context, t, subject string, roleClaims, groupClaims []string) ([]string, []string, error) {
	var blocked bool
	var roles, groups []string
	err := e.db.QueryRow(ctx, `SELECT t.locked OR coalesce(m.disabled,false),m.roles,m.groups FROM orvex_tenants t
 LEFT JOIN orvex_members m ON t.id=m.tenant AND m.subject=$2 WHERE t.id=$1`, t, subject).Scan(&blocked, &roles, &groups)
	if err != nil {
		return nil, nil, err
	}
	if blocked {
		return nil, nil, ErrLocked
	}
	if roles == nil {
		roles = roleClaims
	}
	if groups == nil {
		groups = groupClaims
	}
	return roles, groups, nil
}

// Serialize deployments and quota-limited starts per tenant. Other transitions
// take a shared lock so a tenant lock waits for in-flight writes to finish.
func gate(ctx context.Context, tx pgx.Tx, t, action string) error {
	var locked bool
	var active, versions int
	query := "SELECT locked,max_active,max_versions FROM orvex_tenants WHERE id=$1"
	lock := " FOR SHARE"
	if action == "deploy" {
		lock = " FOR UPDATE"
	}
	if err := tx.QueryRow(ctx, query+lock, t).Scan(&locked, &active, &versions); err != nil {
		return err
	}
	if locked {
		return ErrLocked
	}
	var full bool
	var err error
	if action == "start" && active > 0 {
		// Serialize counts without upgrading the shared tenant lock.
		if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", t); err != nil {
			return err
		}
		err = tx.QueryRow(ctx, "SELECT count(*) >= $2 FROM orvex_instances WHERE tenant=$1 AND status NOT IN ('completed','cancelled')", t, active).Scan(&full)
	} else if action == "deploy" && versions > 0 {
		err = tx.QueryRow(ctx, "SELECT count(*) >= $2 FROM orvex_definitions WHERE tenant=$1", t, versions).Scan(&full)
	}
	if full {
		return ErrLimit
	}
	return err
}

func (e *Engine) SeedDemo(ctx context.Context) error {
	_, err := e.db.Exec(ctx, "INSERT INTO orvex_tenants(id,name) VALUES('demo','Demo workspace') ON CONFLICT DO NOTHING")
	if err != nil {
		return err
	}
	for _, name := range []string{"Expenses", "Leave"} {
		d := Definition{Format: ".yaml", Source: fmt.Sprintf(`apiVersion: orvex/v1
kind: Workflow
metadata: {id: %s}
spec:
  start: Manager
  steps:
    Manager: {type: human, next: Done}
    Done: {type: end}
`, name)}
		if approval := e.policies["demo"].Approval; approval != "" && approval != "Manager" {
			continue
		}
		err = pgx.BeginFunc(ctx, e.db, func(tx pgx.Tx) error {
			if err := gate(ctx, tx, "demo", "deploy"); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, `INSERT INTO orvex_definitions(tenant,process,definition)
 SELECT 'demo',$1,$2 WHERE NOT EXISTS(SELECT 1 FROM orvex_definitions WHERE tenant='demo' AND process=$1)`, name, d)
			return err
		})
		if errors.Is(err, ErrLocked) {
			return nil
		}
		if err != nil && !errors.Is(err, ErrLimit) {
			return err
		}
		versions, err := e.Versions(ctx, "demo", name)
		if err != nil {
			return err
		}
		if len(versions) == 0 {
			continue
		}
		original := versions[len(versions)-1]
		stored, err := e.Definition(ctx, "demo", original.Version)
		if err != nil {
			return err
		}
		if stored.Source != d.Source {
			continue
		}
		_, err = e.Start(ctx, "demo", StartRequest{Deployment: original, BusinessKey: "sample-" + name})
		if err != nil && !errors.Is(err, ErrConflict) && !errors.Is(err, ErrLimit) {
			return err
		}
	}
	return nil
}
