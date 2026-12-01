package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/dumhouse/clavis/internal/audit"
	"github.com/dumhouse/clavis/internal/authz"
	"github.com/dumhouse/clavis/internal/backup"
	"github.com/dumhouse/clavis/internal/store"
)

// Bulk restore and export operate on whole environments, so path-specific
// grants cannot authorize these operations.
func portableActor(actor authz.Actor) authz.Actor {
	bindings := make([]authz.Binding, 0, len(actor.Bindings))
	for _, binding := range actor.Bindings {
		switch binding.Scope.Path {
		case "", "**", "/**":
			bindings = append(bindings, binding)
		}
	}
	actor.Bindings = bindings
	return actor
}

var ErrPortableTooLarge = fmt.Errorf("%w: portable archive is too large; back up one project at a time", ErrValidation)

// BackupProjects captures only directly stored values the caller can reveal.
func (s *Service) BackupProjects(ctx context.Context, actor authz.Actor, orgs []store.Org, projectSlug string, meta AuditMeta) ([]backup.PortableProject, error) {
	actor = portableActor(actor)
	var archived []backup.PortableProject
	var size int
	for _, org := range orgs {
		var projects []store.Project
		if projectSlug != "" {
			project, err := s.Store.GetProjectBySlug(ctx, org.ID, projectSlug)
			if err != nil {
				if errors.Is(err, store.ErrNotFound) {
					return nil, ErrNotFound
				}
				return nil, err
			}
			projects = []store.Project{*project}
		} else {
			var err error
			projects, err = s.Store.ListProjects(ctx, org.ID)
			if err != nil {
				return nil, err
			}
		}
		for _, project := range projects {
			entry, err := s.archiveProject(ctx, actor, &org, &project, &size, meta)
			if err != nil {
				return nil, err
			}
			if len(entry.Environments) > 0 {
				archived = append(archived, entry)
			}
		}
	}
	if len(archived) == 0 {
		return nil, ErrForbidden
	}
	return archived, nil
}

func (s *Service) archiveProject(ctx context.Context, actor authz.Actor, org *store.Org, project *store.Project, size *int, meta AuditMeta) (backup.PortableProject, error) {
	result := backup.PortableProject{Org: org.Slug, Project: project.Slug}
	envs, err := s.Store.ListEnvironments(ctx, project.ID)
	if err != nil {
		return result, err
	}
	for i := range envs {
		env := &envs[i]
		if s.authorizeSecretAccess(actor, org, project, env, authz.SecretsReadValues) != nil ||
			s.authorizeSecretAccess(actor, org, project, env, authz.SecretsReadNames) != nil {
			continue
		}
		items, err := s.Store.ListItems(ctx, env.ID)
		if err != nil {
			return result, err
		}
		folders, err := s.Store.ListFolders(ctx, env.ID)
		if err != nil {
			return result, err
		}
		paths := make(map[string]string, len(folders))
		for _, folder := range folders {
			paths[folder.ID] = folder.Path
		}
		entry := backup.PortableEnvironment{Slug: env.Slug}
		valueKey, indexKey, err := s.ProjectKeys(ctx, org, project)
		if err != nil {
			return result, err
		}
		indexKey.Zero()
		for j := range items {
			item := &items[j]
			if item.ExpiresAt != nil && !item.ExpiresAt.After(s.Now()) {
				continue
			}
			*size += len(item.KeyCiphertext) + len(item.ValueCiphertext) + len(item.CommentCiphertext) + len(item.Tags) + 128
			if *size > backup.MaxPortableSize {
				valueKey.Zero()
				return result, ErrPortableTooLarge
			}
			key, err := s.decryptKey(valueKey, org, project, env, item)
			if err != nil {
				valueKey.Zero()
				return result, err
			}
			row := backup.PortableSecret{Key: key, Kind: item.Kind, Tags: parseTags(item.Tags), ExpiresAt: item.ExpiresAt}
			if item.FolderID != nil {
				row.Folder = paths[*item.FolderID]
				if row.Folder == "" {
					valueKey.Zero()
					return result, fmt.Errorf("cannot back up a secret with an unknown folder")
				}
			}
			for _, field := range []struct {
				name string
				data []byte
				dest *string
			}{{"value", item.ValueCiphertext, &row.Value}, {"comment", item.CommentCiphertext, &row.Comment}} {
				if len(field.data) == 0 {
					continue
				}
				plain, err := decryptField(valueKey, org, project, env, item, field.name, item.Version, field.data)
				if err != nil {
					valueKey.Zero()
					return result, err
				}
				*field.dest = string(plain)
				clear(plain)
			}
			entry.Secrets = append(entry.Secrets, row)
			if item.Kind != "variable" {
				if err := s.recordReveal(ctx, actor, item.ID, "export", item.Version); err != nil {
					valueKey.Zero()
					return result, err
				}
			}
		}
		valueKey.Zero()
		if err := s.record(ctx, toAuditActor(actor), org.ID, "backup.portable_export",
			audit.Resource{Type: "environment", ID: env.ID, ProjectID: project.ID, EnvID: env.ID},
			audit.Details{Count: len(entry.Secrets), Environment: env.Slug, Channel: "export", Reason: "Portable encrypted backup"}, meta); err != nil {
			return result, err
		}
		result.Environments = append(result.Environments, entry)
	}
	return result, nil
}

type PortableRestoreTarget struct {
	Org     string `json:"org"`
	Project string `json:"project"`
	Count   int    `json:"count"`
	Applied bool   `json:"applied"`
}

// RestorePortable preflights every destination before applying a versioned,
// additive restore. Each project is committed atomically.
func (s *Service) RestorePortable(ctx context.Context, actor authz.Actor, allowedOrgs map[string]bool, projects []backup.PortableProject, confirm bool, meta AuditMeta) ([]PortableRestoreTarget, error) {
	actor = portableActor(actor)
	type mutation struct {
		org     *store.Org
		project *store.Project
		etags   map[string]string
		items   []EnvSecretChange
	}
	work := make([]mutation, len(projects))
	results := make([]PortableRestoreTarget, 0, len(projects))
	seen := make(map[[2]string]bool)
	for i, entry := range projects {
		if !allowedOrgs[entry.Org] {
			return nil, ErrForbidden
		}
		pair := [2]string{entry.Org, entry.Project}
		if seen[pair] {
			return nil, fmt.Errorf("%w: duplicate project in archive", ErrValidation)
		}
		seen[pair] = true
		org, err := s.Store.GetOrgBySlug(ctx, entry.Org)
		if err != nil {
			return nil, err
		}
		project, err := s.Store.GetProjectBySlug(ctx, org.ID, entry.Project)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return nil, ErrNotFound
			}
			return nil, err
		}
		work[i].org, work[i].project = org, project
		schema, err := s.schemaEntries(ctx, project.ID)
		if err != nil {
			return nil, err
		}
		work[i].etags = make(map[string]string)
		for _, source := range entry.Environments {
			if len(source.Secrets) == 0 {
				continue
			}
			env, err := s.Store.GetEnvironmentBySlug(ctx, project.ID, source.Slug)
			if err != nil {
				if errors.Is(err, store.ErrNotFound) {
					return nil, ErrNotFound
				}
				return nil, err
			}
			if err := s.authorizeSecretAccess(actor, org, project, env, authz.SecretsWrite); err != nil {
				return nil, err
			}
			if err := s.enforceWritePolicy(ctx, org, env, meta); err != nil {
				return nil, err
			}
			if _, duplicate := work[i].etags[env.Slug]; duplicate {
				return nil, fmt.Errorf("%w: duplicate environment in archive", ErrValidation)
			}
			live, err := s.Store.ListItems(ctx, env.ID)
			if err != nil {
				return nil, err
			}
			work[i].etags[env.Slug] = etagForItems(live)
			keys := make(map[string]bool)
			for _, row := range source.Secrets {
				if row.ExpiresAt != nil && !row.ExpiresAt.After(s.Now()) {
					continue
				}
				in := SecretInput{Key: row.Key, Value: row.Value, Kind: row.Kind, Comment: row.Comment, Folder: row.Folder, Tags: row.Tags, ExpiresAt: row.ExpiresAt}
				if err := validateSecretInput(&in, true); err != nil {
					return nil, fmt.Errorf("%w: invalid secret in archive", ErrValidation)
				}
				if err := validateAgainstSchemaEntries(schema, &in); err != nil {
					return nil, fmt.Errorf("%w: archived secret does not match the destination schema", ErrValidation)
				}
				if keys[in.Key] {
					return nil, fmt.Errorf("%w: duplicate secret in archive", ErrValidation)
				}
				keys[in.Key] = true
				var folderID *string
				if in.Folder != "" {
					folder, err := s.Store.GetFolderByPath(ctx, env.ID, in.Folder)
					if errors.Is(err, store.ErrNotFound) {
						return nil, fmt.Errorf("%w: create the archived folder in the destination environment before restoring", ErrValidation)
					}
					if err != nil {
						return nil, err
					}
					folderID = &folder.ID
				}
				work[i].items = append(work[i].items, EnvSecretChange{Environment: env.Slug, Input: in, archiveFolderID: folderID, fromArchive: true})
			}
		}
		results = append(results, PortableRestoreTarget{Org: entry.Org, Project: entry.Project, Count: len(work[i].items)})
	}
	if confirm {
		for i := range results {
			if len(work[i].items) != 0 {
				if _, err := s.batchProjectSecrets(ctx, actor, work[i].org, work[i].project, work[i].etags, work[i].items, nil, "Restore portable backup", meta); err != nil {
					return results, err
				}
			}
			results[i].Applied = true
		}
	}
	return results, nil
}
