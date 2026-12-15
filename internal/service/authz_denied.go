package service

import (
	"context"
	"errors"

	"github.com/dumhouse/clavis/internal/audit"
	"github.com/dumhouse/clavis/internal/authz"
	"github.com/dumhouse/clavis/internal/store"
)

// AuthzDenial describes one rejected authorization decision to be recorded in
// the org's audit chain. It mirrors authz.Denial plus the request metadata.
type AuthzDenial struct {
	Actor       authz.Actor
	OrgIDOrSlug string // resolved org id when known, otherwise the raw URL slug
	ProjectID   string // resolved project id when known
	Method      string
	Path        string
	Permission  authz.Permission
	Reason      string
}

// RecordAuthzDenied writes an authz.denied event so that authorization
// failures — the probes an operator most needs to see — become part of the
// verifiable chain, like agent.command_denied already does. Denials that
// cannot be attributed to a subject and an existing org (unauthenticated
// traffic, unknown org slugs) are skipped: they belong to no chain.
// Recording is best-effort and never fails the request.
func (s *Service) RecordAuthzDenied(ctx context.Context, d AuthzDenial, meta AuditMeta) {
	if d.Actor.ID == "" || d.OrgIDOrSlug == "" {
		return
	}
	org, err := s.Store.GetOrgByID(ctx, d.OrgIDOrSlug)
	if errors.Is(err, store.ErrNotFound) {
		org, err = s.Store.GetOrgBySlug(ctx, d.OrgIDOrSlug)
	}
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			s.Logger.Error("resolve org for authz.denied failed", "org", d.OrgIDOrSlug, "error", err)
		}
		return
	}
	resource := audit.Resource{Type: "route", Name: string(d.Permission), ProjectID: d.ProjectID}
	details := audit.Details{Path: d.Path, Reason: d.Reason, RequestID: meta.RequestID}
	if err := s.record(ctx, toAuditActor(d.Actor), org.ID, "authz.denied", resource, details, meta); err != nil {
		s.Logger.Error("audit authz.denied failed", "org_id", org.ID, "actor_id", d.Actor.ID, "error", err)
	}
}
