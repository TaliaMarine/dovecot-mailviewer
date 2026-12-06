package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"net/netip"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/store/db"
)

// AuditEvent is one row of the audit log (14). Never put secrets, passwords or message content in Details.
type AuditEvent struct {
	Actor   *int64 // user id, nil when unknown (a failed sign-in)
	Kind    string // user | admin | token | system
	Action  string // e.g. login.success
	Object  string
	Result  string // ok | denied | failed
	Details map[string]any
}

// RequestInfo is what the audit trail needs to know about the request an action came from.
type RequestInfo struct {
	IP        *netip.Addr
	RequestID string
}

type reqInfoKey struct{}

// WithRequestInfo stores request details in a context, and InfoFromContext reads them back.
func WithRequestInfo(ctx context.Context, ri RequestInfo) context.Context {
	return context.WithValue(ctx, reqInfoKey{}, ri)
}

func infoFrom(ctx context.Context) RequestInfo {
	ri, _ := ctx.Value(reqInfoKey{}).(RequestInfo)
	return ri
}

func (s *Service) requestInfo(r *http.Request) RequestInfo {
	ri := RequestInfo{RequestID: s.opt.RequestID(r.Context())}
	if a, err := netip.ParseAddr(s.opt.ClientIP(r)); err == nil {
		ri.IP = &a
	}
	return ri
}

func (s *Service) audit(ctx context.Context, r *http.Request, e AuditEvent) {
	var ri RequestInfo
	if r != nil {
		ri = s.requestInfo(r)
	}
	s.write(ctx, ri, e)
}

// Audit records an event for the request in ctx. It is for code that runs behind the API middleware and has no
// *http.Request of its own. Never put secrets, passwords or message content in the event.
func (s *Service) Audit(ctx context.Context, e AuditEvent) { s.write(ctx, infoFrom(ctx), e) }

func (s *Service) write(ctx context.Context, ri RequestInfo, e AuditEvent) {
	if e.Result == "" {
		e.Result = "ok"
	}
	var details []byte
	if len(e.Details) > 0 {
		details, _ = json.Marshal(e.Details)
	}
	// A failed audit write must not break the action, but it must be loud: a silent audit gap is a security finding.
	err := s.q.InsertAudit(context.WithoutCancel(ctx), db.InsertAuditParams{
		ActorUserID: e.Actor, ActorKind: e.Kind, TargetUserID: e.Actor, Action: e.Action,
		Object: nullable(e.Object), Result: e.Result, Details: details, Ip: ri.IP, RequestID: nullable(ri.RequestID),
	})
	if err != nil {
		s.log.ErrorContext(ctx, "AUDIT WRITE FAILED", "action", e.Action, "result", e.Result, "error", err)
	}
}
