package engine

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// KeyPrefix starts every API key, so a server can tell keys from OIDC tokens.
const KeyPrefix = "orvex_"

// KeyRoles are the roles an API key may hold. People keep using OIDC.
var KeyRoles = []string{"worker", "publisher", "starter"}

// APIKey describes a key without its secret.
type APIKey struct {
	ID, Name string
	Roles    []string
	Created  time.Time
	LastUsed *time.Time
}

// ErrInvalidKey hides whether a key is unknown, revoked or wrong.
var ErrInvalidKey = errors.New("invalid API key")

// CreateKey returns the key and its secret. The secret is shown only once.
func (e *Engine) CreateKey(ctx context.Context, tenant, name string, roles []string) (APIKey, string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 128 {
		return APIKey{}, "", fmt.Errorf("name required, up to 128 characters")
	}
	if len(roles) == 0 {
		return APIKey{}, "", fmt.Errorf("at least one role required")
	}
	roles = slices.Compact(slices.Sorted(slices.Values(roles)))
	for _, r := range roles {
		if !slices.Contains(KeyRoles, r) {
			return APIKey{}, "", fmt.Errorf("role %q not allowed for API keys, use %s", r, strings.Join(KeyRoles, ", "))
		}
	}
	id, secret := make([]byte, 8), make([]byte, 24)
	if _, err := rand.Read(id); err != nil {
		return APIKey{}, "", err
	}
	if _, err := rand.Read(secret); err != nil {
		return APIKey{}, "", err
	}
	k := APIKey{ID: hex.EncodeToString(id), Name: name, Roles: roles}
	token := KeyPrefix + k.ID + "_" + hex.EncodeToString(secret)
	hash := sha256.Sum256([]byte(token))
	err := pgx.BeginFunc(ctx, e.db, func(tx pgx.Tx) error {
		if err := gate(ctx, tx, tenant, "key"); err != nil {
			return err
		}
		return tx.QueryRow(ctx, "INSERT INTO orvex_keys(tenant,id,name,hash,roles) VALUES($1,$2,$3,$4,$5) RETURNING created",
			tenant, k.ID, k.Name, hash[:], k.Roles).Scan(&k.Created)
	})
	if err != nil {
		return APIKey{}, "", err
	}
	return k, token, nil
}

// Keys lists a tenant's keys, newest first.
func (e *Engine) Keys(ctx context.Context, tenant string) ([]APIKey, error) {
	rows, err := e.db.Query(ctx, "SELECT id,name,roles,created,last_used FROM orvex_keys WHERE tenant=$1 ORDER BY created DESC", tenant)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[APIKey])
}

// RevokeKey deletes a key. Requests with it fail at once.
func (e *Engine) RevokeKey(ctx context.Context, tenant, id string) error {
	tag, err := e.db.Exec(ctx, "DELETE FROM orvex_keys WHERE tenant=$1 AND id=$2", tenant, id)
	if err == nil && tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	return err
}

// KeyIdentity checks a key and returns its tenant, a subject of the form
// key:<id> and its roles.
func (e *Engine) KeyIdentity(ctx context.Context, token string) (tenant, subject string, roles []string, err error) {
	rest, ok := strings.CutPrefix(token, KeyPrefix)
	id, _, ok2 := strings.Cut(rest, "_")
	if !ok || !ok2 || len(id) != 16 {
		return "", "", nil, ErrInvalidKey
	}
	var hash []byte
	err = e.db.QueryRow(ctx, "SELECT tenant,hash,roles FROM orvex_keys WHERE id=$1", id).Scan(&tenant, &hash, &roles)
	sum := sha256.Sum256([]byte(token))
	if err != nil || subtle.ConstantTimeCompare(hash, sum[:]) != 1 {
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return "", "", nil, err
		}
		return "", "", nil, ErrInvalidKey
	}
	// Record use at most once a minute per key.
	e.db.Exec(ctx, "UPDATE orvex_keys SET last_used=now() WHERE id=$1 AND (last_used IS NULL OR last_used<now()-interval '1 minute')", id)
	return tenant, "key:" + id, roles, nil
}
