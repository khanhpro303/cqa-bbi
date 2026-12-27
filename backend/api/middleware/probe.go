package middleware

import (
	"context"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"

	"github.com/gin-gonic/gin"
)

// The guards of a route are the one place that says who may use it. RouteOpen
// asks them without doing what the route does, so that whoever offers a route
// (the in-app chat) needs no list of permissions of its own.

type probeKey struct{}

// probe is a request that ends at the last guard of its route.
type probe struct {
	role, permissions string
	started           bool
	left              int // guards still to pass
	open              bool
}

func probeOf(c *gin.Context) *probe {
	if c.Request == nil {
		return nil
	}
	p, _ := c.Request.Context().Value(probeKey{}).(*probe)
	return p
}

// guardNames are the middlewares a probe may meet between TenantContext and
// the handler. They are never inlined, so their names hold.
var guardNames = []string{"middleware.RequirePermission.", "middleware.RequireAnyPermission.", "middleware.RequireRole.", "middleware.RateLimit."}

// RouteOpen reports whether the guards of a workspace route let through a
// member with role and permissions. path is the full path of the route, with
// any ID in it; token signs the member in. The handler never runs, and a route
// with a guard this file does not know counts as closed. The handler may still
// refuse for reasons of its own.
func RouteOpen(routes http.Handler, method, path, token, role, permissions string) bool {
	p := &probe{role: role, permissions: permissions}
	req, err := http.NewRequestWithContext(context.WithValue(context.Background(), probeKey{}, p), method, path, http.NoBody)
	if err != nil {
		return false
	}
	req.RemoteAddr = "127.0.0.1:0"
	req.Header.Set("Authorization", "Bearer "+token)
	routes.ServeHTTP(httptest.NewRecorder(), req)
	return p.open
}

// enter starts the count at TenantContext: the member's grants are those of
// the probe, and nothing is read.
func (p *probe) enter(c *gin.Context) {
	names := c.HandlerNames()
	at := -1
	for i, name := range names {
		if strings.Contains(name, "middleware.TenantContext.") {
			at = i
		}
	}
	if at < 0 || at == len(names)-1 {
		c.Abort()
		return
	}
	guards := names[at+1 : len(names)-1]
	for _, name := range guards {
		known := false
		for _, guard := range guardNames {
			known = known || strings.Contains(name, guard)
		}
		if !known {
			c.Abort()
			return
		}
	}
	c.Set("tenant_id", c.Param("tenantId"))
	c.Set("tenant_role", p.role)
	c.Set("tenant_permissions", p.permissions)
	p.started, p.left = true, len(guards)
	if p.left == 0 {
		p.open = true
		c.Abort()
		return
	}
	c.Next()
}

// pass goes on to the next handler; a probe stops after the last guard.
func pass(c *gin.Context) {
	p := probeOf(c)
	if p != nil && p.started {
		if p.left--; p.left <= 0 {
			p.open = true
			c.Abort()
			return
		}
	}
	c.Next()
}

// denied logs a refusal. A probe asks, and nobody was refused.
func denied(c *gin.Context, format string, args ...any) {
	if probeOf(c) == nil {
		log.Printf("[security] "+format, args...)
	}
}
