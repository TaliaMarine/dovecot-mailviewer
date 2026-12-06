package auth

import (
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"
)

// MetaPublic marks an operation as callable without a session. Everything else requires one: an operation
// added without thinking about access is protected, not open.
const MetaPublic = "public"

// Middleware authenticates every API operation that is not marked public, checks CSRF on state-changing ones,
// and puts the session in the request context for FromContext.
func (s *Service) Middleware() func(ctx huma.Context, next func(huma.Context)) {
	return func(ctx huma.Context, next func(huma.Context)) {
		if public, _ := ctx.Operation().Metadata[MetaPublic].(bool); public {
			next(ctx)
			return
		}
		r, w := humago.Unwrap(ctx)
		w.Header().Set("Cache-Control", "no-store") // authenticated responses are never cached
		sess, err := s.Authenticate(r)
		if err != nil {
			problem(w, http.StatusUnauthorized, "unauthenticated", "Sign in to continue.")
			return
		}
		if err := s.CheckCSRF(r, sess); err != nil {
			s.audit(r.Context(), r, AuditEvent{Actor: &sess.User.ID, Kind: kindOf(sess.User.Role), Action: "csrf.rejected", Result: "denied", Object: r.Method + " " + r.URL.Path})
			problem(w, http.StatusForbidden, "csrf", "The request was not accepted. Reload the page and try again.")
			return
		}
		next(huma.WithContext(ctx, WithRequestInfo(WithSession(ctx.Context(), sess), s.requestInfo(r))))
	}
}
