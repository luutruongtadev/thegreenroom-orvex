package main

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/gin-gonic/gin"
	"github.com/luutruongtadev/thegreenroom-orvex/engine"
)

type identity struct {
	Subject string   `json:"sub"`
	Tenant  string   `json:"tenant"`
	Roles   []string `json:"roles"`
	Groups  []string `json:"groups"`
}

type authenticate func(context.Context, string) (identity, error)

func authentication(ctx context.Context) (authenticate, error) {
	issuer, audience := os.Getenv("ORVEX_ISSUER"), os.Getenv("ORVEX_AUDIENCE")
	if issuer == "" && audience == "" && os.Getenv("ORVEX_DEV") == "1" {
		return nil, nil
	}
	if !strings.HasPrefix(issuer, "https://") || audience == "" {
		return nil, fmt.Errorf("set HTTPS ORVEX_ISSUER and ORVEX_AUDIENCE, or explicitly enable ORVEX_DEV=1 for local testing")
	}
	discovery, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	provider, err := oidc.NewProvider(discovery, issuer)
	if err != nil {
		return nil, err
	}
	return verifier(provider.Verifier(&oidc.Config{ClientID: audience})), nil
}

func verifier(v *oidc.IDTokenVerifier) authenticate {
	return func(ctx context.Context, raw string) (identity, error) {
		var user identity
		token, err := v.Verify(ctx, raw)
		if err != nil {
			return user, err
		}
		err = token.Claims(&user)
		return user, err
	}
}

// apiKey turns an Orvex API key into an identity bound to its tenant.
func apiKey(ctx context.Context, e *engine.Engine, raw string) (identity, bool, error) {
	if e == nil || !strings.HasPrefix(raw, engine.KeyPrefix) {
		return identity{}, false, nil
	}
	tenant, subject, roles, err := e.KeyIdentity(ctx, raw)
	return identity{Subject: subject, Tenant: tenant, Roles: roles}, true, err
}

func identify(auth authenticate, e *engine.Engine) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		if auth == nil {
			// Development mode belongs to every candidate group.
			c.Request = c.Request.WithContext(engine.WithGroups(engine.WithActor(c.Request.Context(), "dev"), nil, true))
			c.Set("platform", true)
			return
		}
		raw, ok := strings.CutPrefix(c.GetHeader("Authorization"), "Bearer ")
		if !ok {
			c.AbortWithStatusJSON(401, gin.H{"error": "bearer token required"})
			return
		}
		u, key, err := apiKey(c.Request.Context(), e, raw)
		if !key {
			u, err = auth(c.Request.Context(), raw)
		}
		if err != nil || u.Subject == "" {
			c.AbortWithStatusJSON(401, gin.H{"error": "invalid token"})
			return
		}
		c.Set("identity", u)
		// Keys never act as platform admins.
		c.Set("platform", !key && slices.Contains(strings.Split(os.Getenv("ORVEX_PLATFORM_ADMINS"), ","), u.Subject))
		c.Request = c.Request.WithContext(engine.WithActor(c.Request.Context(), u.Subject))
	}
}
func access(e *engine.Engine) gin.HandlerFunc {
	return func(c *gin.Context) {
		u, _ := c.Get("identity")
		user, _ := u.(identity)
		if c.GetBool("platform") {
			user.Roles = []string{"admin"}
		} else if user.Tenant != c.Param("tenant") {
			deny(c)
			return
		}
		roles, groups, err := e.Access(c.Request.Context(), c.Param("tenant"), user.Subject, user.Roles, user.Groups)
		if err != nil {
			deny(c)
			return
		}
		c.Set("roles", roles)
		if _, ok := c.Get("identity"); ok {
			c.Request = c.Request.WithContext(engine.WithGroups(c.Request.Context(), groups, false))
		}
	}
}
func deny(c *gin.Context) { c.AbortWithStatusJSON(403, gin.H{"error": "forbidden"}) }
func allowed(c *gin.Context, role string) bool {
	v, ok := c.Get("roles")
	if !ok {
		return false
	}
	roles := v.([]string)
	return slices.Contains(roles, "admin") || slices.Contains(roles, role)
}
func role(name string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !allowed(c, name) {
			deny(c)
		}
	}
}
