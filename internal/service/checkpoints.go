package service

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/dumhouse/clavis/internal/audit"
	"github.com/dumhouse/clavis/internal/authz"
	"github.com/dumhouse/clavis/internal/store"
)

// AuditVerifyResult reports chain and checkpoint integrity.
type AuditVerifyResult struct {
	ChainValid  bool
	Checkpoints int
	LastSeq     int64
	PublicKey   string
	Problem     string
}

// CreateAuditCheckpoint signs the current head of an org's audit chain.
func (s *Service) CreateAuditCheckpoint(ctx context.Context, actor authz.Actor, orgSlug string, meta AuditMeta) (*audit.Checkpoint, error) {
	if len(s.SigningKey) != ed25519.PrivateKeySize {
		return nil, fmt.Errorf("service: audit signing key is not configured")
	}
	org, err := s.Store.GetOrgBySlug(ctx, orgSlug)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if err := s.Authorize(actor, authz.SettingsManage, authz.Scope{OrgID: org.ID}); err != nil {
		return nil, err
	}
	last, err := s.Store.LastAuditEvent(ctx, org.ID)
	if err != nil {
		return nil, err
	}
	if last == nil {
		return nil, fmt.Errorf("%w: there are no audit events to checkpoint yet", ErrValidation)
	}
	checkpoint, err := s.signAuditHead(ctx, last, uuid.NewString())
	if err != nil {
		return nil, err
	}
	if err := s.record(ctx, toAuditActor(actor), org.ID, "audit.checkpoint",
		audit.Resource{Type: "org", ID: org.ID, Name: org.Slug},
		audit.Details{Version: int(last.Seq)}, meta); err != nil {
		s.Logger.Error("audit checkpoint event failed", "org_id", org.ID, "error", err)
	}
	return checkpoint, nil
}

// CheckpointAuditChains signs new audit heads without appending an audit event.
func (s *Service) CheckpointAuditChains(ctx context.Context, retain func(*audit.Checkpoint) error) {
	orgs, err := s.Store.ListAllOrgs(ctx)
	if err != nil {
		s.Logger.Error("list organizations for audit checkpoints", "error", err)
		return
	}
	for _, org := range orgs {
		if ctx.Err() != nil {
			return
		}
		if err := s.checkpointAuditChain(ctx, org.ID, retain); err != nil {
			s.Logger.Error("create scheduled audit checkpoint", "org_id", org.ID, "error", err)
		}
	}
}

func (s *Service) checkpointAuditChain(ctx context.Context, orgID string, retain func(*audit.Checkpoint) error) error {
	last, err := s.Store.LastAuditCheckpoint(ctx, orgID)
	if err != nil {
		return err
	}
	head, err := s.Store.LastAuditEvent(ctx, orgID)
	if err != nil {
		return err
	}
	if head == nil {
		if last != nil {
			return fmt.Errorf("audit chain is missing despite an existing checkpoint")
		}
		return nil
	}
	var seq int64
	var hash string
	if last != nil {
		if len(s.SigningKey) != ed25519.PrivateKeySize || !bytes.Equal(last.PublicKey, s.SigningKey.Public().(ed25519.PublicKey)) {
			return fmt.Errorf("latest audit checkpoint has an untrusted key")
		}
		if err := audit.VerifyCheckpoint(last); err != nil {
			return err
		}
		seq, hash = last.Seq, last.EventHash
		anchor, err := s.Store.ListAuditEvents(ctx, orgID, seq-1, 1)
		if err != nil {
			return err
		}
		if len(anchor) != 1 || anchor[0].Seq != seq || anchor[0].Hash != hash {
			return fmt.Errorf("audit chain does not match the latest checkpoint")
		}
		if last.Seq > head.Seq || (last.Seq == head.Seq && last.EventHash != head.Hash) {
			return fmt.Errorf("audit head does not match the latest checkpoint")
		}
		if retain != nil {
			if err := retain(last); err != nil {
				return err
			}
		}
		if last.Seq == head.Seq {
			return nil
		}
	}
	for seq < head.Seq {
		events, err := s.Store.ListAuditEvents(ctx, orgID, seq, int(min(1000, head.Seq-seq)))
		if err != nil {
			return err
		}
		if len(events) == 0 {
			return fmt.Errorf("audit chain ended before the selected head")
		}
		if err := audit.VerifyAfter(seq, hash, events); err != nil {
			return err
		}
		seq, hash = events[len(events)-1].Seq, events[len(events)-1].Hash
	}
	if seq != head.Seq || hash != head.Hash {
		return fmt.Errorf("audit chain changed while creating checkpoint")
	}
	// Replicas signing the same head use the same ID.
	id := uuid.NewSHA1(uuid.NameSpaceOID, []byte(fmt.Sprintf("clavis/checkpoint/%s/%d/%s", orgID, head.Seq, head.Hash)))
	if _, err := s.signAuditHead(ctx, head, id.String()); err != nil || retain == nil {
		return err
	}
	// Read the stored signature in case another replica inserted it first.
	stored, err := s.Store.LastAuditCheckpoint(ctx, orgID)
	if err != nil || stored == nil {
		return err
	}
	return retain(stored)
}

func (s *Service) signAuditHead(ctx context.Context, head *audit.Event, id string) (*audit.Checkpoint, error) {
	checkpoint := &audit.Checkpoint{
		ID: id, OrgID: head.OrgID, Seq: head.Seq, EventHash: head.Hash, CreatedAt: s.Now().UTC(),
	}
	if err := audit.SignCheckpoint(s.SigningKey, checkpoint); err != nil {
		return nil, err
	}
	if err := s.Store.CreateAuditCheckpoint(ctx, checkpoint); err != nil {
		return nil, err
	}
	return checkpoint, nil
}

// ListAuditCheckpoints returns signed checkpoints for an org.
func (s *Service) ListAuditCheckpoints(ctx context.Context, actor authz.Actor, orgSlug string) ([]audit.Checkpoint, error) {
	org, err := s.auditOrg(ctx, actor, orgSlug)
	if err != nil {
		return nil, err
	}
	return s.Store.ListAuditCheckpoints(ctx, org.ID)
}

// VerifyAudit recomputes the hash chain and validates every signed checkpoint.
func (s *Service) VerifyAudit(ctx context.Context, actor authz.Actor, orgSlug string) (*AuditVerifyResult, error) {
	org, err := s.auditOrg(ctx, actor, orgSlug)
	if err != nil {
		return nil, err
	}
	checkpoints, err := s.Store.ListAuditCheckpoints(ctx, org.ID)
	if err != nil {
		return nil, err
	}
	events, err := s.Store.ListAuditEvents(ctx, org.ID, 0, 0)
	if err != nil {
		return nil, err
	}
	result := &AuditVerifyResult{Checkpoints: len(checkpoints)}
	if len(events) > 0 {
		result.LastSeq = events[len(events)-1].Seq
	}
	if len(s.SigningKey) == ed25519.PrivateKeySize {
		if pub, ok := s.SigningKey.Public().(ed25519.PublicKey); ok {
			result.PublicKey = base64.StdEncoding.EncodeToString(pub)
		}
	}
	if err := audit.Verify(events); err != nil {
		result.ChainValid = false
		result.Problem = err.Error()
		return result, nil
	}
	hashes := make(map[int64]string, len(events))
	for _, event := range events {
		hashes[event.Seq] = event.Hash
	}
	for i := range checkpoints {
		checkpoint := &checkpoints[i]
		if len(s.SigningKey) != ed25519.PrivateKeySize || !bytes.Equal(checkpoint.PublicKey, s.SigningKey.Public().(ed25519.PublicKey)) {
			result.ChainValid = false
			result.Problem = fmt.Sprintf("checkpoint #%d has an untrusted signing key", checkpoint.Seq)
			return result, nil
		}
		if err := audit.VerifyCheckpoint(checkpoint); err != nil {
			result.ChainValid = false
			result.Problem = fmt.Sprintf("checkpoint #%d: %v", checkpoint.Seq, err)
			return result, nil
		}
		if hash, ok := hashes[checkpoint.Seq]; !ok || strings.TrimSpace(hash) != checkpoint.EventHash {
			result.ChainValid = false
			result.Problem = fmt.Sprintf("checkpoint #%d does not match the chain", checkpoint.Seq)
			return result, nil
		}
	}
	result.ChainValid = true
	return result, nil
}

func (s *Service) auditOrg(ctx context.Context, actor authz.Actor, orgSlug string) (*store.Org, error) {
	org, err := s.Store.GetOrgBySlug(ctx, orgSlug)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if err := s.Authorize(actor, authz.AuditRead, authz.Scope{OrgID: org.ID}); err != nil {
		return nil, err
	}
	return org, nil
}
