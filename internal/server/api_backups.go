package server

import (
	"context"
	"net"
	"net/http"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"

	"github.com/dumhouse/clavis/internal/authz"
	"github.com/dumhouse/clavis/internal/backup"
	"github.com/dumhouse/clavis/internal/service"
	"github.com/dumhouse/clavis/internal/store"
)

const restorePortablePath = "/api/v1/backups/restore"
const maxPortableRequestBytes = backup.MaxPortableSize*4/3 + 4096

type portableBackupInput struct {
	Body struct {
		Org         string `json:"org,omitempty"`
		Project     string `json:"project,omitempty"`
		RecoveryKey string `json:"recovery_key"`
	}
}

type portableBackupOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Archive []byte `json:"archive"`
	}
}

type portableRestoreInput struct {
	Body struct {
		Archive     []byte `json:"archive"`
		RecoveryKey string `json:"recovery_key"`
		Confirm     bool   `json:"confirm,omitempty"`
		Org         string `json:"org,omitempty"`
		Project     string `json:"project,omitempty"`
	}
}

type portableRestoreOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Projects []service.PortableRestoreTarget `json:"projects"`
		Failed   bool                            `json:"failed,omitempty"`
	}
}

type backupOrgsKey struct{}

func secureBackupTransport(req *http.Request) bool {
	proxiedHTTPS, _ := req.Context().Value(trustedHTTPSProxyKey{}).(bool)
	if req.TLS != nil || proxiedHTTPS {
		return true
	}
	host, _, err := net.SplitHostPort(req.Host)
	if err != nil {
		host = strings.Trim(req.Host, "[]")
	}
	peer, _, err := net.SplitHostPort(req.RemoteAddr)
	if err != nil {
		peer = req.RemoteAddr
	}
	return (host == "localhost" || net.ParseIP(host).IsLoopback()) && net.ParseIP(peer).IsLoopback()
}

func (s *Server) backupScope(ctx huma.Context, next func(huma.Context)) {
	req, _ := humachi.Unwrap(ctx)
	principal, ok := principalFrom(req.Context())
	actor, _ := actorFrom(req.Context())
	if !ok || actor.Kind != authz.SubjectUser {
		_ = huma.WriteErr(s.api, ctx, http.StatusForbidden, "A user login is required for portable backups.")
		return
	}
	// TLS may terminate at a reverse proxy. Its public URL must be configured
	// correctly and the backend listener must be private.
	if !secureBackupTransport(req) {
		_ = huma.WriteErr(s.api, ctx, http.StatusForbidden, "Configure HTTPS before transferring backup recovery keys.")
		return
	}
	select {
	case s.portableBackupBusy <- struct{}{}:
		defer func() { <-s.portableBackupBusy }()
	default:
		_ = huma.WriteErr(s.api, ctx, http.StatusConflict, "Another portable backup or restore is running.")
		return
	}
	memberships, err := s.svc.ListOrgs(req.Context(), principal.User.ID)
	if err != nil {
		_ = huma.WriteErr(s.api, ctx, http.StatusInternalServerError, "Could not read backup scope.")
		return
	}
	var orgs []store.Org
	for _, membership := range memberships {
		if orgAllowsRequest(req, service.ParseOrgSettings(membership.Org.Settings)) {
			orgs = append(orgs, membership.Org)
		}
	}
	next(huma.WithValue(ctx, backupOrgsKey{}, orgs))
}

func (s *Server) registerBackupRoutes() error {
	s.portableBackupBusy = make(chan struct{}, 1)
	const createPath = "/api/v1/backups/portable"
	for _, path := range []string{createPath, restorePortablePath} {
		if err := s.registry.DeclareAuthenticated(http.MethodPost, path, "portable backup permissions are checked per destination environment"); err != nil {
			return err
		}
	}
	huma.Register(s.api, huma.Operation{
		OperationID: "create-portable-backup", Method: http.MethodPost, Path: createPath,
		Summary: "Create an encrypted portable backup", Tags: []string{"backups"}, Middlewares: huma.Middlewares{s.backupScope},
	}, func(ctx context.Context, in *portableBackupInput) (*portableBackupOutput, error) {
		actor, _ := actorFrom(ctx)
		orgs, _ := ctx.Value(backupOrgsKey{}).([]store.Org)
		if in.Body.Project != "" && in.Body.Org == "" {
			return nil, huma.Error422UnprocessableEntity("Select an organization for a project backup.")
		}
		if in.Body.Org != "" {
			var selected []store.Org
			for _, org := range orgs {
				if org.Slug == in.Body.Org {
					selected = append(selected, org)
				}
			}
			orgs = selected
		}
		key := strings.TrimSpace(in.Body.RecoveryKey)
		if err := backup.ValidateRecoveryKey(key); err != nil {
			return nil, huma.Error422UnprocessableEntity(err.Error())
		}
		projects, err := s.svc.BackupProjects(ctx, actor, orgs, in.Body.Project, metaFrom(ctx))
		if err != nil {
			return nil, s.apiError(ctx, err)
		}
		out := &portableBackupOutput{CacheControl: "no-store"}
		out.Body.Archive, err = backup.SealPortable(key, projects)
		if err != nil {
			return nil, huma.Error422UnprocessableEntity(err.Error())
		}
		return out, nil
	})
	huma.Register(s.api, huma.Operation{
		OperationID: "restore-portable-backup", Method: http.MethodPost, Path: restorePortablePath,
		Summary: "Preview or restore an encrypted portable backup", Tags: []string{"backups"},
		Middlewares: huma.Middlewares{s.backupScope}, MaxBodyBytes: maxPortableRequestBytes,
	}, func(ctx context.Context, in *portableRestoreInput) (*portableRestoreOutput, error) {
		actor, _ := actorFrom(ctx)
		orgs, _ := ctx.Value(backupOrgsKey{}).([]store.Org)
		allowed := make(map[string]bool, len(orgs))
		for _, org := range orgs {
			allowed[org.Slug] = true
		}
		projects, err := backup.OpenPortable(strings.TrimSpace(in.Body.RecoveryKey), in.Body.Archive)
		if err != nil || len(projects) == 0 {
			return nil, huma.Error422UnprocessableEntity("The archive is empty, invalid, or the recovery key is incorrect.")
		}
		if (in.Body.Org == "") != (in.Body.Project == "") {
			return nil, huma.Error422UnprocessableEntity("Select both organization and project to restore only one project.")
		}
		if in.Body.Project != "" {
			var selected []backup.PortableProject
			for _, project := range projects {
				if project.Org == in.Body.Org && project.Project == in.Body.Project {
					selected = append(selected, project)
				}
			}
			if len(selected) == 0 {
				return nil, huma.Error422UnprocessableEntity("That project is not in this archive.")
			}
			projects = selected
		}
		out := &portableRestoreOutput{CacheControl: "no-store"}
		out.Body.Projects, err = s.svc.RestorePortable(ctx, actor, allowed, projects, in.Body.Confirm, metaFrom(ctx))
		if err != nil {
			if out.Body.Projects == nil {
				return nil, s.apiError(ctx, err)
			}
			out.Body.Failed = true
			s.logger.Warn("portable restore stopped", "error", err, "request_id", requestID(ctx))
		}
		return out, nil
	})
	return nil
}
